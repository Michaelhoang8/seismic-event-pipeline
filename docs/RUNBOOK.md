# Operating the local pipeline

## Build and inspect

Build `go build -o seismic ./cmd/seismic` (use `seismic.exe` on Windows). The program runs from the repository root. No credentials or external database service are required. Dependency download needs network access initially; committed source processing and experiments do not fetch live data.

For the complete measured scenario:

```sh
./seismic experiment --evidence .runtime/review-evidence
./seismic serve --port 8779 --evidence .runtime/review-evidence
```

Each experiment creates a new runtime directory and prints its path. Existing experiment databases are preserved. Use the default `--evidence evidence` only when deliberately regenerating the repository's reference evidence.

The review server binds to loopback and serves recorded evidence. The animated stage selector is playback, not live fault injection. Stop it with Ctrl+C.

## Run the components separately

Terminal one:

```sh
./seismic broker --port 4229 --store .runtime/manual-broker
```

Terminal two:

```sh
./seismic ingest --db .runtime/manual.sqlite --feed data/usgs-week.geojson
./seismic drain --db .runtime/manual.sqlite --broker nats://127.0.0.1:4229
```

Ingestion requires the adjacent `source-manifest.json`; its SHA and feature count must match. Repeating the same ingestion does not create duplicate revisions. A revised source event needs a newer publisher revision timestamp; changed content under the same key is a conflict to investigate.

## Pending outbox

If the broker is unavailable, confirm its process, loopback port and storage path. Keep the SQLite database: pending rows are the delivery obligations. Restart the broker with its existing directory, then run `drain` again.

Publication retries persist their next-eligible timestamp. `drain` waits up to ten seconds for delayed pending rows and returns an explicit incomplete error if work remains; a publish error also exits nonzero with work retained. Do not interpret “no row eligible right now” as an empty queue.

The default admission bound is 10,000 unpublished revisions, configurable with `--capacity`. A full outbox rejects a new revision atomically. Increasing capacity does not repair a stopped consumer or full broker. The retained stream rejects new publications after 50,000 messages or 64 MiB; review retention and replay requirements before removing broker data. This project does not automate retention management.

## Quarantine and reviewed redrive

Permanent malformed-message failures are retried twice, then committed to quarantine at the third delivery before ACK. SQL/infrastructure failures remain retryable and are not quarantined as bad data.

Inspect the original bytes, error reason and stream sequence. Correct the producer or prepare a separately reviewed schema-one envelope. Preserve original observations and label test fixtures honestly. Then submit:

```sh
./seismic redrive --db PATH_TO_DATABASE \
  --sequence STREAM_SEQUENCE \
  --expected-sha ORIGINAL_BODY_SHA256 \
  --event reviewed-envelope.json \
  --reason "Document the reviewed correction and its source"
./seismic drain --db PATH_TO_DATABASE --broker nats://127.0.0.1:4229
```

Use one line or PowerShell's continuation syntax on Windows. Sequence, original hash and correction must match the reviewed incident. The command adds an audit receipt and outbox obligation atomically. A retry with the same correction is a no-op; a changed correction against the same receipt is rejected. The original quarantined bytes remain available.

## Rebuild and compare

The experiment creates a new durable consumer and an empty SQLite database, replays retained messages, then compares canonical projection hashes. Check [the recorded result](../evidence/summary.json) and run `python scripts/verify_evidence.py` for an independent field-by-field source reconciliation.

A matching projection hash establishes the result for this retained snapshot and event contract. It does not prove recovery after losing both the source and broker files, or correctness of untested future schema revisions.

## Local controls and limits

The broker and review server bind to `127.0.0.1`. No authentication, TLS, public ingress or tenant isolation is supplied. Do not change the bindings to expose this service publicly without implementing those controls. Database and broker storage are separate durable boundaries, not one distributed transaction. Physical power loss, replication and production capacity were not tested.
