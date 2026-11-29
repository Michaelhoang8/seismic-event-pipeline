# Screenshots and recording

These are actual rendered views of the local operator review. The evidence is recorded, not live earthquake monitoring. The video shows automated interactions, not manual development footage.

| View | Evidence |
|---|---|
| Event projection | [Global source-event plot and inspector](screenshots/event-projection.png) |
| Source envelope | [Selected normalized event](screenshots/event-envelope.png) |
| Broker killed | [Accepted events retained in pending outbox](screenshots/broker-outage.png) |
| Recovery | [Measured empty backlog](screenshots/backlog-recovered.png) |
| Quarantine | [Original poison bytes and reviewed correction](screenshots/quarantine-review.png) |
| Verification | [Executed invariants and details](screenshots/verification.png) |
| Mobile | [390-pixel event review](screenshots/mobile-projection.png) |

[MP4 walkthrough](recordings/walkthrough.mp4). [Browser checks and screenshot hashes](browser-validation.json).

To reproduce, build the binary to `.runtime/seismic.exe` (Windows) or `.runtime/seismic` (Linux), install Python Playwright and use `python scripts/capture_review.py`. An installed Edge browser is used by default. Pass `--browser chromium` to use Playwright's Chromium. Recording additionally requires `ffmpeg`; `--no-record` exercises the same interactions without replacing media.
