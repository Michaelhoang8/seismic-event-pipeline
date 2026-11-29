# Explaining the project conversationally

## Thirty seconds

“I used a public USGS seismic-event feed to build a Go event pipeline. The main problem wasn't drawing points on a map; it was making sure accepted events survived a broker outage and weren't applied twice after a retry. I used a SQLite outbox, a real NATS JetStream process and an inbox on the consumer. Then I killed the broker, deliberately interrupted acknowledgement boundaries, and rebuilt the projection from the stream to check the result.”

This is an AI-assisted independent portfolio project. Review and understand the code before using this explanation; it is not work performed for Kaseya or a claim of staff-level professional experience.

## Where did the data come from?

“USGS publishes a GeoJSON feed. I downloaded its past-week all-events response directly; I didn't scrape pages or invent the observations. The repo retains the exact bytes and a hash. It has 1,999 global seismic events, including a few quarry blasts and other classifications, so I don't call every record an earthquake. I added separately labeled fixtures only to test stale revisions and malformed messages.”

## Why is the outbox needed?

“Writing to a database and publishing to a broker aren't one transaction. If I record an event and crash before publishing, it can disappear from downstream processing. I put the source revision and its delivery obligation into the same SQLite transaction. A dispatcher keeps trying until the broker acknowledges it. Pending work stays inspectable during an outage.”

## What happens if publication succeeds but the acknowledgement is uncertain?

“There are two protections. The publish uses a stable event-version ID, so NATS can recognize a retry within its configured duplicate window. But that window expires, so I don't rely on it alone. The consumer has a durable inbox key and commits that key with the projection change. Repeated delivery then has no second effect.”

## Did you achieve exactly-once delivery?

“No. Delivery is at least once. The projection effect is idempotent for a validated event revision. I deliberately let the consumer commit and then closed the connection without acknowledging. When the message was delivered again, the inbox recognized it. That's a much narrower, testable guarantee than saying the entire distributed system is exactly once.”

## What was a concrete bug found during review?

“The first drain loop stopped when there wasn't an immediately eligible outbox row. That was wrong if rows still existed but were waiting for a retry deadline. It could look complete while work was still pending. I changed it to distinguish empty from delayed, wait within a bounded deadline, and fail explicitly if obligations remain. The regression starts a drain immediately after a persisted retry, without a convenient sleep first.”

Another useful example: missing or null coordinates initially became zero in Go numeric fields. The wire and source parsers now check presence and null separately, while allowing legitimate zero coordinates. Those cases are tested.

## How did you handle bad messages?

“Invalid schema messages get two delayed retries, then their original bytes and error are stored in quarantine before ACK. An operator can submit a reviewed correction with the original hash and a reason. That creates one correction receipt and outbox entry in a transaction. Retrying the command can't create another correction, and I keep the original bad payload for investigation.”

## How did you verify recovery?

“The experiment first delivered 250 source events, killed the actual NATS subprocess, and accepted the remaining 1,749 into SQLite. Publication failed on the real connection. After recovery, all 1,999 source records were projected and pending work reached zero. A separate durable consumer replayed into an empty database and produced the same projection hash. A Python checker independently compared every public event field against the original GeoJSON.”

## What would change in production?

“I'd address replicated storage, authentication/TLS, retention and replay policy, schema governance, deployment controls, monitoring, and sustained-load testing. This version uses one SQLite connection and one broker node. I tested process kills, not physical power failure. I wouldn't claim the local timing represents production capacity or that the map is an emergency alert service.”

## A defensible résumé description

**Durable Event Processing — Go, NATS JetStream, SQLite**

Built an AI-assisted portfolio pipeline for 1,999 real public seismic events, with transactional outbox/inbox processing, stale-revision suppression and audited dead-letter redrive. Verified broker process recovery, acknowledgement-gap idempotency and independent replay with fault-injection tests and source reconciliation.
