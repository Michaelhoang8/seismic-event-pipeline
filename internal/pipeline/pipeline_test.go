package pipeline

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
)

func sample(id string) Event {
	magnitude := 2.7
	return Event{ID: id, Updated: 1700000001000, Occurred: 1700000000000, Longitude: -115.2, Latitude: 51.1, DepthKM: 8.2, Magnitude: &magnitude, Place: "Controlled test event", Type: "earthquake", Origin: "fault-fixture"}
}

func testStore(t *testing.T, capacity int) *Store {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), "test.sqlite"), capacity)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func testBroker(t *testing.T) *Broker {
	t.Helper()
	server, err := natsserver.NewServer(&natsserver.Options{Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	server.Start()
	if !server.ReadyForConnections(5 * time.Second) {
		t.Fatal("broker not ready")
	}
	broker, err := Connect(server.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	if err := broker.Ensure(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { broker.Close(); server.Shutdown(); server.WaitForShutdown() })
	return broker
}

func TestRoundtripPreservesZeroCoordinatesAndNullMagnitude(t *testing.T) {
	event := sample("zero")
	event.Longitude = 0
	event.Latitude = 0
	event.DepthKM = 0
	event.Magnitude = nil
	body, err := Encode(event)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := Decode(body)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Longitude != 0 || decoded.Latitude != 0 || decoded.Magnitude != nil {
		t.Fatal(decoded)
	}
}

func TestRequiredNumericFieldsRejectMissingAndNull(t *testing.T) {
	original, _ := Encode(sample("numeric"))
	for _, field := range []string{"latitude", "longitude", "depth_km", "updated_ms", "occurred_ms"} {
		for _, mode := range []string{"missing", "null"} {
			t.Run(field+"_"+mode, func(t *testing.T) {
				var wire map[string]any
				json.Unmarshal(original, &wire)
				event := wire["event"].(map[string]any)
				if mode == "missing" {
					delete(event, field)
				} else {
					event[field] = nil
				}
				body, _ := json.Marshal(wire)
				if _, err := Decode(body); err == nil {
					t.Fatal("accepted missing/null numeric field")
				}
			})
		}
	}
}

func TestWireRejectsUnsupportedAndMalformedPayloads(t *testing.T) {
	oversized := sample("oversized-type")
	oversized.Type = strings.Repeat("x", 65)
	if _, err := Encode(oversized); err == nil {
		t.Fatal("oversized type accepted before publication")
	}
	valid, _ := Encode(sample("schema"))
	cases := map[string][]byte{
		"unsupported":      []byte(`{"schema_version":9,"event":{}}`),
		"trailing_object":  append(append([]byte{}, valid...), []byte(` {}`)...),
		"trailing_garbage": append(append([]byte{}, valid...), []byte(` garbage`)...),
		"unknown_field":    []byte(strings.Replace(string(valid), `"schema_version":1`, `"schema_version":1,"surprise":true`, 1)),
		"oversized":        []byte(strings.Repeat("x", 16385)),
		"bad_latitude":     []byte(strings.Replace(string(valid), `"latitude":51.1`, `"latitude":91`, 1)),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode(body); err == nil {
				t.Fatal("accepted invalid body")
			}
		})
	}
}

func TestConcurrentDuplicateIngestionCommitsOneRevisionAndOutbox(t *testing.T) {
	store := testStore(t, 100)
	var inserted atomic.Int32
	var failures atomic.Int32
	var group sync.WaitGroup
	for range 32 {
		group.Add(1)
		go func() {
			defer group.Done()
			added, err := store.Ingest(sample("same"))
			if err != nil {
				failures.Add(1)
			}
			if added {
				inserted.Add(1)
			}
		}()
	}
	group.Wait()
	if inserted.Load() != 1 || failures.Load() != 0 || store.Counts()["pending"] != 1 {
		t.Fatal(inserted.Load(), failures.Load(), store.Counts())
	}
}

func TestConcurrentCapacityAdmissionIsAtomic(t *testing.T) {
	store := testStore(t, 7)
	var accepted atomic.Int32
	var rejected atomic.Int32
	var group sync.WaitGroup
	for i := range 30 {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			added, err := store.Ingest(sample(fmt.Sprintf("cap-%d", i)))
			if added {
				accepted.Add(1)
			}
			if errors.Is(err, ErrBackpressure) {
				rejected.Add(1)
			}
		}(i)
	}
	group.Wait()
	if accepted.Load() != 7 || rejected.Load() != 23 || store.Counts()["revisions"] != 7 {
		t.Fatal(accepted.Load(), rejected.Load(), store.Counts())
	}
}

func TestDuplicateAllowedWhenOutboxIsFull(t *testing.T) {
	store := testStore(t, 1)
	store.Ingest(sample("same"))
	added, err := store.Ingest(sample("same"))
	if added || err != nil {
		t.Fatal(added, err)
	}
}

func TestRevisionConflictDoesNotMutateAcceptedPayload(t *testing.T) {
	store := testStore(t, 10)
	event := sample("conflict")
	store.Ingest(event)
	event.Place = "Different content at the same source version"
	if _, err := store.Ingest(event); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	item, err := store.Next(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	original, err := Decode(item.Payload)
	if err != nil {
		t.Fatal(err)
	}
	if original.Place == event.Place || store.Counts()["revisions"] != 1 {
		t.Fatal("original changed")
	}
}

func TestOutboxInsertFailureRollsBackRevision(t *testing.T) {
	store := testStore(t, 10)
	_, err := store.DB.Exec(`CREATE TRIGGER fail_outbox BEFORE INSERT ON outbox BEGIN SELECT RAISE(ABORT,'test outage'); END;`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Ingest(sample("rollback")); err == nil {
		t.Fatal("expected failure")
	}
	if store.Counts()["revisions"] != 0 || store.Counts()["pending"] != 0 {
		t.Fatal(store.Counts())
	}
}

func TestInboxAndProjectionRollbackTogether(t *testing.T) {
	store := testStore(t, 10)
	store.DB.Exec(`CREATE TRIGGER fail_inbox BEFORE INSERT ON inbox BEGIN SELECT RAISE(ABORT,'test outage'); END;`)
	body, _ := Encode(sample("rollback"))
	if _, err := store.Apply(body); err == nil {
		t.Fatal("expected failure")
	}
	if store.Counts()["projected"] != 0 || store.Counts()["inbox"] != 0 {
		t.Fatal(store.Counts())
	}
}

func TestOldRevisionCannotReplaceNewerProjection(t *testing.T) {
	store := testStore(t, 10)
	older := sample("revision")
	newer := older
	newer.Updated += 10
	newer.Place = "Reviewed revision"
	first, _ := Encode(newer)
	second, _ := Encode(older)
	store.Apply(first)
	result, err := store.Apply(second)
	if err != nil || result != "stale" {
		t.Fatal(result, err)
	}
	events, _ := store.Events()
	if len(events) != 1 || events[0].Place != newer.Place || store.Counts()["inbox"] != 2 {
		t.Fatal(events, store.Counts())
	}
}

func TestInboxSurvivesCloseAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "durable.sqlite")
	store, _ := Open(path, 10)
	body, _ := Encode(sample("persistent"))
	store.Apply(body)
	store.Close()
	reopened, err := Open(path, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	result, err := reopened.Apply(body)
	if err != nil || result != "duplicate" || reopened.Counts()["projected"] != 1 {
		t.Fatal(result, err)
	}
}

func TestInboxRejectsConflictingRevisionAfterCommit(t *testing.T) {
	store := testStore(t, 10)
	event := sample("inbox-conflict")
	body, _ := Encode(event)
	store.Apply(body)
	event.Place = "changed"
	body, _ = Encode(event)
	if _, err := store.Apply(body); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}

func TestPublishFailureRetainsOutboxWithBackoff(t *testing.T) {
	store := testStore(t, 10)
	store.Ingest(sample("offline"))
	sent, _, err := DispatchOne(store, nil, true)
	if sent || err == nil {
		t.Fatal(sent, err)
	}
	item, _ := store.Next(time.Now())
	if item != nil {
		t.Fatal("backoff was ignored")
	}
	item, _ = store.Next(time.Now().Add(time.Second))
	if item == nil || item.Attempts != 1 || store.Counts()["pending"] != 1 {
		t.Fatal(item, store.Counts())
	}
}

func TestBrokerPublishBeforeMarkDeduplicates(t *testing.T) {
	store := testStore(t, 10)
	broker := testBroker(t)
	store.Ingest(sample("gap"))
	_, first, err := DispatchOne(store, broker, false)
	if err != nil {
		t.Fatal(err)
	}
	_, second, err := DispatchOne(store, broker, true)
	if err != nil {
		t.Fatal(err)
	}
	if !second.Duplicate || first.Sequence != second.Sequence || store.Counts()["pending"] != 0 {
		t.Fatal(first, second, store.Counts())
	}
}

func TestDrainWaitsForPersistedRetryWithoutExternalSleep(t *testing.T) {
	store := testStore(t, 10)
	broker := testBroker(t)
	store.Ingest(sample("retry-now"))
	if _, _, err := DispatchOne(store, nil, true); err == nil {
		t.Fatal("expected outage fixture")
	}
	result, err := Drain(store, broker, "retry-drain")
	if err != nil {
		t.Fatal(err)
	}
	if result["published"] != 1 || result["applied"] != 1 || store.Counts()["pending"] != 0 {
		t.Fatal(result, store.Counts())
	}
}

func TestDeliveryBeyondBrokerDedupStillHasOneEffect(t *testing.T) {
	store := testStore(t, 10)
	broker := testBroker(t)
	body, _ := Encode(sample("duplicate-delivery"))
	broker.JS.Publish(Subject, body, nats.MsgId("transport-a"))
	broker.JS.Publish(Subject, body, nats.MsgId("transport-b"))
	result, err := Drain(store, broker, "two-messages")
	if err != nil {
		t.Fatal(err)
	}
	if result["applied"] != 1 || result["duplicate"] != 1 || store.Counts()["projected"] != 1 {
		t.Fatal(result, store.Counts())
	}
}

func TestCommitBeforeAckRedeliveryIsIdempotent(t *testing.T) {
	store := testStore(t, 10)
	broker := testBroker(t)
	body, _ := Encode(sample("ack-gap"))
	broker.JS.Publish(Subject, body)
	consumer, err := NewConsumer(broker, store, "ack-gap")
	if err != nil {
		t.Fatal(err)
	}
	result, err := consumer.ReadOne(false)
	if err != nil || result != "applied" {
		t.Fatal(result, err)
	}
	time.Sleep(300 * time.Millisecond)
	result, err = consumer.ReadOne(true)
	if err != nil || result != "duplicate" || store.Counts()["projected"] != 1 {
		t.Fatal(result, err)
	}
}

func TestMalformedEventQuarantinedAfterThreeDeliveries(t *testing.T) {
	store := testStore(t, 10)
	broker := testBroker(t)
	broker.JS.Publish(Subject, []byte(`{"schema_version":9}`))
	result, err := Drain(store, broker, "poison")
	if err != nil {
		t.Fatal(err)
	}
	deadletters, _ := store.Deadletters()
	if result["retry"] != 2 || result["quarantined"] != 1 || len(deadletters) != 1 || deadletters[0]["deliveries"] != 3 || store.Counts()["projected"] != 0 {
		t.Fatal(result, deadletters)
	}
}

func TestDatabaseFailureIsNotAcknowledgedOrQuarantined(t *testing.T) {
	store := testStore(t, 10)
	broker := testBroker(t)
	store.DB.Exec(`CREATE TRIGGER fail_projection BEFORE INSERT ON projection BEGIN SELECT RAISE(ABORT,'test disk error'); END;`)
	body, _ := Encode(sample("db-outage"))
	broker.JS.Publish(Subject, body)
	consumer, err := NewConsumer(broker, store, "db-outage")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := consumer.ReadOne(true); err == nil {
		t.Fatal("expected database failure")
	}
	if store.Counts()["deadletters"] != 0 || store.Counts()["inbox"] != 0 {
		t.Fatal(store.Counts())
	}
	store.DB.Exec("DROP TRIGGER fail_projection")
	time.Sleep(120 * time.Millisecond)
	result, err := consumer.ReadOne(true)
	if err != nil || result != "applied" {
		t.Fatal(result, err)
	}
}

func TestFreshConsumerRebuildMatchesDigest(t *testing.T) {
	first := testStore(t, 10)
	second := testStore(t, 10)
	broker := testBroker(t)
	for i := range 5 {
		first.Ingest(sample(fmt.Sprintf("rebuild-%d", i)))
	}
	if _, err := Drain(first, broker, "first"); err != nil {
		t.Fatal(err)
	}
	if _, err := Drain(second, broker, "second"); err != nil {
		t.Fatal(err)
	}
	a, _ := first.ProjectionDigest()
	b, _ := second.ProjectionDigest()
	if a != b || second.Counts()["projected"] != 5 {
		t.Fatal(a, b, second.Counts())
	}
}

func TestReviewedRedriveIsAtomicAndIdempotent(t *testing.T) {
	store := testStore(t, 10)
	original := []byte(`{"schema_version":9}`)
	store.Quarantine(41, original, "unsupported schema", 3)
	corrected := sample("corrected")
	added, err := store.Redrive(41, Digest(original), corrected, "Reviewed schema correction")
	if err != nil || !added {
		t.Fatal(added, err)
	}
	repeated, err := store.Redrive(41, Digest(original), corrected, "Retry same reviewed command")
	if err != nil || repeated {
		t.Fatal(repeated, err)
	}
	counts := store.Counts()
	if counts["pending"] != 1 || counts["redrives"] != 1 || counts["deadletters"] != 1 {
		t.Fatal(counts)
	}
	deadletters, _ := store.Deadletters()
	if deadletters[0]["body"] != string(original) || deadletters[0]["redriven"] != true {
		t.Fatal(deadletters)
	}
}

func TestRedriveRejectsWrongReviewHashAndConflictingReceipt(t *testing.T) {
	store := testStore(t, 10)
	original := []byte(`bad`)
	store.Quarantine(9, original, "malformed", 3)
	event := sample("corrected")
	if _, err := store.Redrive(9, "wrong", event, "Reviewed correction"); err == nil {
		t.Fatal("wrong hash accepted")
	}
	store.Redrive(9, Digest(original), event, "Reviewed correction")
	event.Place = "Different correction"
	if _, err := store.Redrive(9, Digest(original), event, "Different reviewed correction"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}

func TestFullOutboxDoesNotPartiallyCommitRedrive(t *testing.T) {
	store := testStore(t, 1)
	store.Ingest(sample("full"))
	original := []byte(`bad`)
	store.Quarantine(9, original, "malformed", 3)
	if _, err := store.Redrive(9, Digest(original), sample("correction"), "Reviewed correction"); !errors.Is(err, ErrBackpressure) {
		t.Fatal(err)
	}
	if store.Counts()["redrives"] != 0 || store.Counts()["revisions"] != 1 {
		t.Fatal(store.Counts())
	}
}

func TestRedriveReceiptFailureRollsBackDeliveryObligation(t *testing.T) {
	store := testStore(t, 10)
	original := []byte(`bad`)
	store.Quarantine(9, original, "malformed", 3)
	store.DB.Exec(`CREATE TRIGGER fail_redrive BEFORE INSERT ON redrives BEGIN SELECT RAISE(ABORT,'test disk error'); END;`)
	if _, err := store.Redrive(9, Digest(original), sample("correction"), "Reviewed correction"); err == nil {
		t.Fatal("expected injected failure")
	}
	if store.Counts()["revisions"] != 0 || store.Counts()["pending"] != 0 || store.Counts()["redrives"] != 0 {
		t.Fatal(store.Counts())
	}
}

func writeFeed(t *testing.T, coordinates string) string {
	t.Helper()
	directory := t.TempDir()
	body := []byte(fmt.Sprintf(`{"features":[{"id":"us-test","properties":{"updated":1700000001000,"time":1700000000000,"mag":null,"place":"test","type":"earthquake","url":"https://earthquake.usgs.gov/earthquakes/eventpage/us-test"},"geometry":{"coordinates":%s}}]}`, coordinates))
	path := filepath.Join(directory, "feed.geojson")
	os.WriteFile(path, body, 0600)
	manifest, _ := json.Marshal(map[string]any{"sha256": Digest(body), "features": 1})
	os.WriteFile(filepath.Join(directory, "source-manifest.json"), manifest, 0600)
	return path
}

func TestSourceRejectsNullCoordinates(t *testing.T) {
	for _, coordinates := range []string{"[null,1,2]", "[1,null,2]", "[1,2,null]", "[1,2]"} {
		t.Run(coordinates, func(t *testing.T) {
			if _, err := LoadFeed(writeFeed(t, coordinates)); err == nil {
				t.Fatal("invalid coordinates accepted")
			}
		})
	}
}

func TestSourceAllowsRealZeroCoordinates(t *testing.T) {
	events, err := LoadFeed(writeFeed(t, "[0,0,0]"))
	if err != nil || len(events) != 1 || events[0].Magnitude != nil {
		t.Fatal(events, err)
	}
}

func TestModifiedSourceFailsManifestVerification(t *testing.T) {
	path := writeFeed(t, "[0,0,0]")
	body, _ := os.ReadFile(path)
	os.WriteFile(path, append(body, ' '), 0600)
	if _, err := LoadFeed(path); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatal(err)
	}
}

func TestCommittedSourceReconciles(t *testing.T) {
	events, err := LoadFeed("../../data/usgs-week.geojson")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, event := range events {
		if seen[event.Key()] {
			t.Fatal("duplicate source revision", event.Key())
		}
		seen[event.Key()] = true
	}
	if len(events) != 1999 {
		t.Fatalf("source snapshot changed: review expected count before updating; got %d", len(events))
	}
}
