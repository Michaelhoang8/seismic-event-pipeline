# Architecture and guarantees

## Durable boundaries

```mermaid
flowchart LR
  A[Reviewed USGS GeoJSON] --> B[Validate source hash and envelope]
  B --> C[SQLite revision + outbox transaction]
  C --> D[NATS JetStream file-backed stream]
  D --> E[Durable pull consumer]
  E --> F[SQLite inbox + latest projection transaction]
  F --> G[ACK after commit]
  E --> H[Quarantine after bounded invalid-message retries]
  H --> I[Reviewed correction + receipt + outbox transaction]
  I --> D
```

The broker is the official `nats-server` implementation, launched as a separate OS process by the experiment. Clients use NATS TCP connections and JetStream publish acknowledgements. It is not an in-memory queue substitute. Both broker and HTTP review bind to loopback.

## Ingestion contract

The source manifest's byte hash and feature count must match before ingestion. A wire event requires explicit non-null coordinate/depth/time fields; actual zero coordinates are valid. Magnitude can be unknown. Unsupported schema versions, extra envelope fields, oversized payloads, trailing JSON, invalid coordinates and unrecognized origins are rejected.

`event_key = source event ID + ':' + source updated milliseconds`. Canonical envelope SHA-256 binds that key to content. The same key/content is a no-op; changed content at the same revision is a conflict. A new source version is a new revision, even when it arrives late.

One transaction creates the immutable revision and outbox row. SQLite uses WAL and `synchronous=FULL`, with one connection serializing this application's transactions. Admission checks the unpublished count before either insert. A full outbox rejects new work; a duplicate already accepted revision remains a successful no-op.

The implementation is intended for one ingestion/dispatch process per database. It does not claim safe high-throughput horizontal writers or a distributed transactional database.

## Publication and the uncertain ACK window

The dispatcher publishes with `Nats-Msg-Id = event_key`, waits for the broker ACK, then marks the outbox row published. Killing the process between those two durable systems can cause a retry. JetStream's one-hour deduplication window returns the original stream sequence for that retry. This window is not permanent deduplication.

Failure leaves the outbox pending and persists exponential retry scheduling: 100 ms, 200 ms, 400 ms, up to 6.4 seconds. `drain` waits for eligible pending rows for up to ten seconds and returns an explicit error if obligations remain; it cannot report completion merely because all pending rows are temporarily in backoff. A broker error returns immediately with work retained.

The stream is bounded to 50,000 messages and 64 MiB with `DiscardNew`, so reaching its limit rejects publication instead of silently evicting old replay data. Operator retention management is required for sustained use. There is no automatic compaction job in this project.

## Consumer commit boundary

The durable pull consumer requests one message at a time, with explicit acknowledgement and a maximum of 32 outstanding acknowledgements. The durable inbox receipt and projection change commit in one SQLite transaction. The consumer then sends `AckSync`.

A crash after the database commit but before ACK causes redelivery. The durable inbox returns `duplicate` without repeating the effect. This also protects effects when transport deduplication no longer applies; a test publishes the same event under two different broker message IDs.

Projection ordering is by the source's `updated_ms`, not arrival time. An older revision still receives an inbox receipt marked `stale`, but cannot replace the latest event state. The project does not infer deletion events from absence in the weekly feed.

## Poison handling and corrections

Permanent decode/contract/content-conflict failures receive two delayed negative acknowledgements. At the third delivery, the original bytes, stream sequence, reason and delivery count are committed to SQLite quarantine before ACK. Database/infrastructure failures are negatively acknowledged and returned as errors; they are not mislabeled as corrupt data.

Reviewed redrive requires the original body hash, corrected valid envelope and a reason. It preserves the original message and atomically writes a receipt plus the corrected revision/outbox. Repeating the same correction is a no-op. A different correction against the same receipt is a conflict. Capacity or receipt-insert failure rolls back the entire correction.

Quarantine receipts use the sequence of the one retained `SEISMIC` stream. Recreating that stream from scratch while reusing the old SQLite database is unsupported because sequence numbers can restart. Preserve the broker directory or use a fresh database for a fresh stream generation.

## Replay and verification

A separate durable consumer replays retained stream messages into an empty SQLite database. The canonical projection hash must match. This verifies replayability of retained messages, not recovery after losing both broker storage and source snapshots. The Python checker independently reconstructs every public event field from original GeoJSON and compares it with the Go output.

## Tested and untested failures

Tested: actual broker process kills/restart, failed publish on the killed broker connection, publish-before-mark gap, consumer session closure after commit, stale revisions, invalid wire payloads, database-triggered rollback, bounded concurrent admission, poison retry/quarantine and audited correction retries.

Not tested: machine power loss, disk corruption, fsync guarantees under physical failure, broker replication, multi-region failover, Internet partition behavior, TLS/identity/authenticated multi-tenant access or Kubernetes scheduling. Local timings are measurements of this run and are not capacity estimates.

References: [NATS pull consumers](https://docs.nats.io/learn/jetstream/pull-consumers), [USGS GeoJSON contract](https://earthquake.usgs.gov/earthquakes/feed/v1.0/geojson.php). Dependency versions are locked in [go.mod](../go.mod).
