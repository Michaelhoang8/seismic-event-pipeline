# Seismic event pipeline

A working Go event-processing system with a SQLite transactional outbox, a real NATS JetStream broker, an idempotent projection and audited dead-letter corrections. The checked-in experiment processes **1,999 public USGS seismic events**, forcibly kills the broker twice, then rebuilds the projection independently from the retained stream.

![Event projection](docs/screenshots/event-projection.png)

## Review the work

- [Recorded walkthrough](docs/recordings/walkthrough.mp4) and [screenshots](docs/SCREENSHOTS.md).
- [Measured experiment](evidence/summary.json), [projected events](evidence/events.json) and [original poison evidence](evidence/deadletters.json).
- [Architecture and guarantees](docs/ARCHITECTURE.md), [operator runbook](docs/RUNBOOK.md), [interview explanation](docs/INTERVIEW.md).
- [Public source and licence](docs/DATA-SOURCES.md), including the exact downloaded GeoJSON and its SHA-256.

The interface is an **operator review of recorded evidence**. It filters actual projected records, shows source envelopes, exports matching events and steps through measured recovery states. The underlying pipeline and failure experiment run locally; the interface does not pretend to be a live emergency alert service.

## Job that informed the project

[Kaseya — Staff Software Engineer - Rust/Numaflow](https://www.kaseya.com/careers/jobs/id/6242710004/), Toronto, verified 29 November 2026. The live posting and official API use that title; a stale search snippet used “Platform Backend Engineer.” Its body describes Go/Rust event services and reliability concerns. This is a **staff-level stretch reference**, not a junior vacancy, employer assignment or claim of employment. Remote province eligibility needs employer confirmation. [Dated job record](docs/job-source.json).

| Relevant responsibility | Implemented evidence |
|---|---|
| Reliable asynchronous processing | File-backed NATS JetStream over TCP and durable SQLite delivery obligations |
| Retries and idempotency | Broker message IDs, durable inbox keys and atomic projection commits |
| Ordering and replay | Source revision timestamps suppress stale updates; independent consumer rebuild matches the projection hash |
| Backpressure and recovery | Bounded admission, persisted exponential retry deadlines and actual broker process kills |
| Operational clarity | Quarantine evidence, reviewed redrive receipts, source reconciliation and explicit failure boundaries |

Rust, Numaflow, Kubernetes, multi-tenant authorization and cloud integrations are outside this implementation.

## The failure cases that were executed

1. Delivered 250 real source events through the broker.
2. Killed the actual NATS subprocess; accepted the remaining 1,749 events into SQLite. A real publish attempt failed and left the outbox intact.
3. Restarted the broker, published one event, and killed it again **after its ACK but before the outbox was marked**. Retrying returned the original stream sequence.
4. Committed one consumer projection and closed its TCP connection **before ACK**. Redelivery found the inbox receipt and produced no second effect.
5. Drained the full backlog: all 1,999 real events projected, zero pending.
6. Sent two explicitly labeled revision fixtures newest-first and one unsupported-schema fixture. The older revision was suppressed; the poison message was quarantined on its third delivery.
7. Submitted an audited correction twice. One redrive receipt and delivery obligation were created; original poison bytes stayed intact.
8. Re-ingested the source snapshot without adding revisions, verified bounded admission, and rebuilt into an empty database through a separate durable consumer. Projection hashes matched.

The result is **at-least-once transport with idempotent projection effects**, not a universal “exactly once” claim. Process-kill recovery is not a power-loss or replicated-cluster test.

## Run the complete experiment

Requires **Go 1.27.4**. Go dependencies are pinned in `go.mod` and `go.sum`. The official NATS server is compiled into a dedicated broker command and launched as a separate process. Docker, cloud accounts and paid APIs are not required.

```sh
go test ./...
go build -o seismic ./cmd/seismic
./seismic experiment
./seismic serve --port 8779
```

On Windows, build with `go build -o seismic.exe ./cmd/seismic` and run `./seismic.exe`. Open <http://127.0.0.1:8779>. The experiment uses a fresh directory under `.runtime/`, preserves existing databases and overwrites only its explicit evidence outputs. Stop the review server with Ctrl+C.

To preserve checked-in evidence, run `./seismic experiment --evidence .runtime/my-evidence`; serve that directory with `./seismic serve --port 8779 --evidence .runtime/my-evidence`.

The [runbook](docs/RUNBOOK.md) explains separate broker/ingestion/drain commands, retry completion and reviewed redrive.

## Validation

- **28 top-level Go tests**, with additional parameterized malformed-input cases, including 32 concurrent identical submissions, bounded concurrent admission, SQL rollback faults, broker deduplication, ACK gaps and redrive atomicity.
- **11 end-to-end experiment invariants**, including two forcibly killed broker processes and a fresh projection rebuild.
- **14 browser checks** covering source filters, payload inspection, exports, recorded recovery, quarantine, keyboard dismissal and mobile layout.
- [Independent Python reconciliation](scripts/verify_evidence.py) compares every public event field with the original GeoJSON.
- GitHub Actions runs the Go race detector, vet, the real subprocess experiment, reconciliation and Chromium checks on Ubuntu 24.04.

```sh
python scripts/verify_evidence.py
python -m pip install playwright==1.58.0
python scripts/capture_review.py --no-record
```

The browser check defaults to installed Microsoft Edge. Use `--browser chromium` after `python -m playwright install chromium`. Capturing fresh video also requires `ffmpeg` and the binary at `.runtime/seismic.exe` on Windows or `.runtime/seismic` on Linux; build to that path before running the capture script.

![Actual broker outage](docs/screenshots/broker-outage.png)

## Scope

This is a single-node, local reliability exercise. The SQLite store serializes its transactions on one connection. The broker has a one-hour duplicate window, a 50,000-message / 64 MiB limit and explicit admission/backpressure behavior. It is not a highly available service, a throughput benchmark, an earthquake forecasting model or an emergency alerting system. Events retain the publisher's classifications: the source includes earthquakes, icequakes, explosions, quarry blasts and another event type.

Code: [MIT](LICENSE). Public data is attributed separately. AI assisted implementation and review; the tests and retained evidence make the work inspectable.
