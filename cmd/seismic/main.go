package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/Michaelhoang8/seismic-event-pipeline/internal/heard"
	"github.com/Michaelhoang8/seismic-event-pipeline/internal/pipeline"
	natsserver "github.com/nats-io/nats-server/v2/server"
)

func main() {
	if err := run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) < 2 {
		return fmt.Errorf("usage: seismic broker|ingest|drain|redrive|experiment|missed|serve [flags]")
	}
	command := os.Args[1]
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	dbPath := flags.String("db", ".runtime/events.sqlite", "SQLite path")
	feed := flags.String("feed", "data/usgs-week.geojson", "committed source feed")
	url := flags.String("broker", "nats://127.0.0.1:4229", "NATS URL")
	port := flags.Int("port", 4229, "loopback TCP port")
	directory := flags.String("store", ".runtime/jetstream", "broker storage directory")
	evidence := flags.String("evidence", "evidence", "experiment output directory")
	capacity := flags.Int("capacity", 10000, "maximum unpublished revisions")
	sequence := flags.Uint64("sequence", 0, "quarantined broker stream sequence")
	expected := flags.String("expected-sha", "", "reviewed original poison SHA-256")
	correction := flags.String("event", "", "reviewed corrected envelope JSON file")
	reason := flags.String("reason", "", "operator review reason")
	if err := flags.Parse(os.Args[2:]); err != nil {
		return err
	}
	if command == "broker" {
		server, err := natsserver.NewServer(&natsserver.Options{Host: "127.0.0.1", Port: *port, JetStream: true, StoreDir: *directory, NoLog: true, NoSigs: true, MaxPayload: 16 * 1024})
		if err != nil {
			return err
		}
		server.Start()
		if !server.ReadyForConnections(5 * time.Second) {
			return fmt.Errorf("broker did not become ready")
		}
		fmt.Printf("NATS JetStream ready at %s, file storage %s\n", server.ClientURL(), *directory)
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, os.Interrupt)
		<-signals
		server.Shutdown()
		server.WaitForShutdown()
		return nil
	}
	if command == "experiment" {
		return experiment(*feed, *evidence)
	}
	if command == "missed" {
		raw, err := os.ReadFile(*feed)
		if err != nil {
			return err
		}
		quakes, err := heard.Read(raw)
		if err != nil {
			return err
		}
		text, err := json.Marshal(heard.Missed(quakes))
		if err != nil {
			return err
		}
		return os.WriteFile("jelly/results.json", append(text, '\n'), 0o644)
	}
	if command == "serve" {
		mux := http.NewServeMux()
		mux.Handle("/", http.FileServer(http.Dir("web")))
		mux.Handle("/jelly/", http.StripPrefix("/jelly/", http.FileServer(http.Dir("jelly"))))
		mux.Handle("/evidence/", http.StripPrefix("/evidence/", http.FileServer(http.Dir(*evidence))))
		mux.Handle("/data/", http.StripPrefix("/data/", http.FileServer(http.Dir("data"))))
		mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"mode":"recorded-experiment","status":"ready"}`)
		})
		address := fmt.Sprintf("127.0.0.1:%d", *port)
		fmt.Printf("Operator review: http://%s\n", address)
		return http.ListenAndServe(address, mux)
	}
	if err := os.MkdirAll(filepath.Dir(*dbPath), 0755); err != nil {
		return err
	}
	store, err := pipeline.Open(*dbPath, *capacity)
	if err != nil {
		return err
	}
	defer store.Close()
	switch command {
	case "redrive":
		body, err := os.ReadFile(*correction)
		if err != nil {
			return err
		}
		event, err := pipeline.Decode(body)
		if err != nil {
			return err
		}
		added, err := store.Redrive(*sequence, *expected, event, *reason)
		if err != nil {
			return err
		}
		return printJSON(map[string]any{"redrive_recorded": added, "event_key": event.Key(), "counts": store.Counts()})
	case "ingest":
		events, err := pipeline.LoadFeed(*feed)
		if err != nil {
			return err
		}
		added := 0
		for _, event := range events {
			inserted, err := store.Ingest(event)
			if err != nil {
				return err
			}
			if inserted {
				added++
			}
		}
		return printJSON(map[string]any{"new_revisions": added, "source_features": len(events), "counts": store.Counts()})
	case "drain":
		broker, err := pipeline.Connect(*url)
		if err != nil {
			return err
		}
		defer broker.Close()
		if err := broker.Ensure(); err != nil {
			return err
		}
		result, err := pipeline.Drain(store, broker, "projection-v1")
		if err != nil {
			return err
		}
		return printJSON(map[string]any{"drain": result, "counts": store.Counts()})
	default:
		return fmt.Errorf("unknown command %q", command)
	}
}

func printJSON(value any) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}
