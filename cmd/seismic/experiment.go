package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"github.com/Michaelhoang8/seismic-event-pipeline/internal/pipeline"
	"github.com/nats-io/nats.go"
)

type processBroker struct {
	command   *exec.Cmd
	output    bytes.Buffer
	url       string
	port      int
	directory string
}

func newProcessBroker(directory string) (*processBroker, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	return &processBroker{port: port, url: fmt.Sprintf("nats://127.0.0.1:%d", port), directory: directory}, nil
}

func (p *processBroker) start() error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	p.command = exec.Command(executable, "broker", "--port", strconv.Itoa(p.port), "--store", p.directory)
	p.command.Stdout = &p.output
	p.command.Stderr = &p.output
	if err := p.command.Start(); err != nil {
		return err
	}
	for attempt := 0; attempt < 100; attempt++ {
		connection, err := pipeline.Connect(p.url)
		if err == nil {
			connection.Close()
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("broker failed to start: %s", p.output.String())
}

func (p *processBroker) kill() error {
	if p.command == nil {
		return nil
	}
	if err := p.command.Process.Kill(); err != nil {
		return err
	}
	_ = p.command.Wait()
	p.command = nil
	return nil
}

type Check struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Detail any    `json:"detail"`
}
type Phase struct {
	Name         string         `json:"name"`
	Milliseconds float64        `json:"milliseconds"`
	Counts       map[string]int `json:"counts"`
	Detail       string         `json:"detail"`
}

func experiment(feed, output string) error {
	started := time.Now()
	if err := os.MkdirAll(".runtime", 0755); err != nil {
		return err
	}
	directory, err := os.MkdirTemp(".runtime", "experiment-")
	if err != nil {
		return err
	}
	store, err := pipeline.Open(filepath.Join(directory, "events.sqlite"), 10000)
	if err != nil {
		return err
	}
	defer store.Close()
	events, err := pipeline.LoadFeed(feed)
	if err != nil {
		return err
	}
	if len(events) < 4 {
		return errors.New("experiment needs at least four real events")
	}
	brokerProcess, err := newProcessBroker(filepath.Join(directory, "jetstream"))
	if err != nil {
		return err
	}
	if err := brokerProcess.start(); err != nil {
		return err
	}
	defer brokerProcess.kill()
	broker, err := pipeline.Connect(brokerProcess.url)
	if err != nil {
		return err
	}
	defer func() { broker.Close() }()
	if err := broker.Ensure(); err != nil {
		return err
	}
	checks := []Check{}
	phases := []Phase{}
	check := func(name string, passed bool, detail any) error {
		checks = append(checks, Check{name, passed, detail})
		if !passed {
			return fmt.Errorf("invariant failed: %s (%v)", name, detail)
		}
		return nil
	}
	phase := func(name, detail string, start time.Time) {
		phases = append(phases, Phase{name, float64(time.Since(start).Microseconds()) / 1000, store.Counts(), detail})
	}
	step := time.Now()
	baseline := min(250, len(events)/2)
	for _, event := range events[:baseline] {
		if _, err := store.Ingest(event); err != nil {
			return err
		}
	}
	if _, err := pipeline.Drain(store, broker, "projection-v1"); err != nil {
		return err
	}
	if err := check("Baseline real events reach projection", store.Counts()["real_projected"] == baseline, baseline); err != nil {
		return err
	}
	phase("Baseline", "Real source events delivered through the broker and committed before ACK.", step)

	step = time.Now()
	if err := brokerProcess.kill(); err != nil {
		return err
	}
	for _, event := range events[baseline:] {
		if _, err := store.Ingest(event); err != nil {
			return err
		}
	}
	// Publish through the actual connection whose broker was killed, not a nil fixture.
	_, _, unavailable := pipeline.DispatchOne(store, broker, true)
	if err := check("Broker outage retains accepted revisions", unavailable != nil && store.Counts()["pending"] == len(events)-baseline, map[string]any{"pending": store.Counts()["pending"], "publish_error": fmt.Sprint(unavailable)}); err != nil {
		return err
	}
	broker.Close()
	phase("Broker killed", "The actual NATS process was forcibly terminated. Ingestion remained durable in SQLite; publication failed visibly.", step)

	step = time.Now()
	if err := brokerProcess.start(); err != nil {
		return err
	}
	broker, err = pipeline.Connect(brokerProcess.url)
	if err != nil {
		return err
	}
	time.Sleep(120 * time.Millisecond)
	sent, firstAck, err := pipeline.DispatchOne(store, broker, false)
	if err != nil || !sent {
		return fmt.Errorf("publish-before-mark setup: sent=%v err=%v", sent, err)
	}
	// Kill after the broker's persisted ACK, before updating the SQLite outbox.
	if err := brokerProcess.kill(); err != nil {
		return err
	}
	broker.Close()
	if err := brokerProcess.start(); err != nil {
		return err
	}
	broker, err = pipeline.Connect(brokerProcess.url)
	if err != nil {
		return err
	}
	_, secondAck, err := pipeline.DispatchOne(store, broker, true)
	if err != nil {
		return err
	}
	if err := check("Publish-before-mark crash does not append another message", secondAck.Duplicate && secondAck.Sequence == firstAck.Sequence, map[string]any{"first_sequence": firstAck.Sequence, "retry_sequence": secondAck.Sequence, "duplicate": secondAck.Duplicate}); err != nil {
		return err
	}
	phase("Outbox crash window", "Broker restarted from file storage. The same message ID returned the original stream sequence.", step)

	step = time.Now()
	consumer, err := pipeline.NewConsumer(broker, store, "projection-v1")
	if err != nil {
		return err
	}
	firstOutcome, err := consumer.ReadOne(false)
	if err != nil || firstOutcome != "applied" {
		return fmt.Errorf("consumer commit gap: %s %v", firstOutcome, err)
	}
	broker.Close() // No ACK; terminate the consumer session at its commit boundary.
	time.Sleep(300 * time.Millisecond)
	broker, err = pipeline.Connect(brokerProcess.url)
	if err != nil {
		return err
	}
	consumer, err = pipeline.NewConsumer(broker, store, "projection-v1")
	if err != nil {
		return err
	}
	outcome, err := consumer.ReadOne(true)
	if err != nil {
		return err
	}
	if err := check("Commit-before-ACK redelivery has one projection effect", outcome == "duplicate", outcome); err != nil {
		return err
	}
	phase("Consumer ACK gap", "SQLite committed, then the consumer TCP session closed without ACK. Redelivery found the durable inbox key.", step)

	step = time.Now()
	recovery, err := pipeline.Drain(store, broker, "projection-v1")
	if err != nil {
		return err
	}
	if err := check("Outage backlog fully recovered", store.Counts()["pending"] == 0 && store.Counts()["real_projected"] == len(events), store.Counts()); err != nil {
		return err
	}
	phase("Backlog recovered", "All accepted public-source observations reached the projection; pending outbox reached zero.", step)

	step = time.Now()
	fixture := events[0]
	fixture.ID = "fixture-ordering"
	fixture.Origin = "fault-fixture"
	fixture.Place = "Controlled stale-revision test; not an observed earthquake"
	fixture.SourceURL = ""
	newer := fixture
	newer.Updated += 1000
	if _, err := store.Ingest(newer); err != nil {
		return err
	}
	if _, err := store.Ingest(fixture); err != nil {
		return err
	}
	if _, err := pipeline.Drain(store, broker, "projection-v1"); err != nil {
		return err
	}
	if err := check("Late old revision cannot overwrite newer projection", store.Counts()["stale"] == 1, store.Counts()["stale"]); err != nil {
		return err
	}
	poison := []byte(`{"schema_version":999,"event":{"id":"fixture-poison"}}`)
	if _, err := broker.JS.Publish(pipeline.Subject, poison, nats.MsgId("fixture-poison")); err != nil {
		return err
	}
	if _, err := pipeline.Drain(store, broker, "projection-v1"); err != nil {
		return err
	}
	deadletters, err := store.Deadletters()
	if err != nil {
		return err
	}
	if err := check("Poison event quarantined after bounded retries", len(deadletters) == 1 && deadletters[0]["deliveries"].(int) == 3, deadletters); err != nil {
		return err
	}
	phase("Ordering and poison", "Two labeled test revisions arrived newest first. One labeled invalid schema retried twice and was quarantined durably.", step)

	step = time.Now()
	corrected := fixture
	corrected.ID = "fixture-corrected"
	corrected.Place = "Reviewed correction of poison schema fixture; not an observed earthquake"
	poisonSequence := uint64(deadletters[0]["stream_sequence"].(int))
	recorded, err := store.Redrive(poisonSequence, pipeline.Digest(poison), corrected, "Controlled experiment: replace unsupported schema fixture with a reviewed schema-one envelope")
	if err != nil {
		return err
	}
	replayed, err := store.Redrive(poisonSequence, pipeline.Digest(poison), corrected, "Retry the same reviewed correction after a simulated lost CLI response")
	if err != nil {
		return err
	}
	if _, err := pipeline.Drain(store, broker, "projection-v1"); err != nil {
		return err
	}
	if err := check("Reviewed redrive is auditable and idempotent", recorded && !replayed && store.Counts()["redrives"] == 1 && store.Counts()["deadletters"] == 1, store.Counts()); err != nil {
		return err
	}
	phase("Reviewed redrive", "A reviewed schema-one correction entered the outbox once. Original poison evidence and operator reason were retained.", step)

	step = time.Now()
	repeated := 0
	for _, event := range events {
		added, err := store.Ingest(event)
		if err != nil {
			return err
		}
		if !added {
			repeated++
		}
	}
	if err := check("Re-ingesting source snapshot creates no duplicate revisions", repeated == len(events) && store.Counts()["pending"] == 0, repeated); err != nil {
		return err
	}
	limited, err := pipeline.Open(filepath.Join(directory, "bounded.sqlite"), 2)
	if err != nil {
		return err
	}
	for _, event := range events[:2] {
		if _, err := limited.Ingest(event); err != nil {
			return err
		}
	}
	_, limitErr := limited.Ingest(events[2])
	if err := check("Backpressure rejects atomically before accepting a revision", errors.Is(limitErr, pipeline.ErrBackpressure) && limited.Counts()["revisions"] == 2, limited.Counts()); err != nil {
		return err
	}
	limited.Close()
	phase("Replay and admission", "Identical source snapshot was a no-op. A separate capacity-two fixture rejected the third revision without a partial insert.", step)

	step = time.Now()
	rebuilt, err := pipeline.Open(filepath.Join(directory, "rebuilt.sqlite"), 10000)
	if err != nil {
		return err
	}
	defer rebuilt.Close()
	replayResults, err := pipeline.Drain(rebuilt, broker, "rebuild-v1")
	if err != nil {
		return err
	}
	originalDigest, err := store.ProjectionDigest()
	if err != nil {
		return err
	}
	rebuiltDigest, err := rebuilt.ProjectionDigest()
	if err != nil {
		return err
	}
	if err := check("Independent durable consumer rebuild matches projection", originalDigest == rebuiltDigest, map[string]string{"original": originalDigest, "rebuilt": rebuiltDigest}); err != nil {
		return err
	}
	phase("Projection rebuilt", "A new durable consumer replayed retained stream messages into an empty SQLite database; canonical projection hashes match.", step)

	finalEvents, err := store.Events()
	if err != nil {
		return err
	}
	deadletters, err = store.Deadletters()
	if err != nil {
		return err
	}
	streamInfo, err := broker.JS.StreamInfo(pipeline.Stream)
	if err != nil {
		return err
	}
	summary := map[string]any{
		"recorded_at_utc": started.UTC().Format(time.RFC3339), "runtime_go": goVersion(), "duration_ms": float64(time.Since(started).Microseconds()) / 1000,
		"source_events": len(events), "source_sha256": sourceDigest(feed), "counts": store.Counts(), "checks": checks, "phases": phases,
		"recovery_results": recovery, "rebuild_results": replayResults, "projection_sha256": originalDigest,
		"broker":     map[string]any{"implementation": "Official NATS server, separate OS process, JetStream file storage", "forced_process_kills": 2, "stream_messages": streamInfo.State.Msgs, "stream_bytes": streamInfo.State.Bytes, "dedup_window_seconds": 3600, "max_ack_pending": 32, "pull_batch": 1},
		"boundaries": []string{"Public source events are real; ordering and poison messages are explicit fault fixtures.", "Local single-node experiment; no cloud, Kubernetes, replication or production throughput claim.", "At-least-once delivery with idempotent projection effects; not exactly-once transport.", "Consumer ACK gap is a deliberately closed TCP session after commit, not a forcibly killed consumer process.", "NATS server was forcibly killed twice; SQLite process stayed running. This tests process recovery, not power loss or fsync durability.", "Broker deduplication is time-bounded; durable inbox handles later duplicate delivery."},
	}
	if err := os.MkdirAll(output, 0755); err != nil {
		return err
	}
	for name, value := range map[string]any{"summary.json": summary, "events.json": finalEvents, "deadletters.json": deadletters} {
		body, err := json.MarshalIndent(value, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(output, name), append(body, '\n'), 0644); err != nil {
			return err
		}
	}
	if err := brokerProcess.kill(); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(output, "broker-process.log"), brokerProcess.output.Bytes(), 0644); err != nil {
		return err
	}
	return printJSON(map[string]any{"checks_passed": len(checks), "source_events": len(events), "projection_digest": originalDigest, "evidence": output, "runtime_directory": directory})
}

func sourceDigest(path string) string {
	body, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	return pipeline.Digest(body)
}
func goVersion() string { return runtime.Version() }
