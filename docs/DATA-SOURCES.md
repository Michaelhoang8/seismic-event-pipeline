# Data provenance

## Public observations

Provider: **USGS Earthquake Hazards Program**. The [all-events past-week GeoJSON feed](https://earthquake.usgs.gov/earthquakes/feed/v1.0/summary/all_week.geojson) was downloaded directly on 29 November 2026. It is a published machine-readable feed, not a scraped web table or synthetic dataset.

The repository retains the original [1,424,216-byte response](../data/usgs-week.geojson) and [manifest](../data/source-manifest.json). The SHA-256 is `c82082fbaea5c6b6525dc235b58dba471bfd07ded8ec39b776b4285bacd4d01c`. Git does not normalize these source bytes. Ingestion checks that hash and feature count before parsing.

The snapshot contains 1,999 global seismic events: 1,976 earthquakes, 5 icequakes, 5 explosions, 12 quarry blasts and 1 event classified as `other event`. It is not a Canadian-only catalogue. The project uses the existing event IDs, publisher revision timestamps, occurrence times, coordinates, depth, magnitude, place, type and source URLs. No claim is made that all global seismic activity is equally observable or that catalogue counts represent hazard.

The USGS feed changes over time and observations can be revised. Re-running this project uses the retained snapshot, not the current live response. Fresh source acquisition should be a deliberate review: keep a new file and manifest, reconcile schema/coverage, update the expected source test, then rebuild evidence.

Documentation: [GeoJSON summary format](https://earthquake.usgs.gov/earthquakes/feed/v1.0/geojson.php). Rights: [USGS copyrights and credits](https://www.usgs.gov/information-policies-and-instructions/copyrights-and-credits). USGS-produced information is generally public domain; source attribution is retained. The project code licence does not change third-party source terms.

## Deliberate test fixtures

The original GeoJSON is never altered. Additional records exist only inside the experiment and carry `origin: fault-fixture`:

- `fixture-ordering`: two controlled revisions delivered newest first, to test stale suppression.
- `fixture-poison`: unsupported schema 999, to exercise retries and quarantine.
- `fixture-corrected`: a reviewed schema-one correction of the poison fixture, to exercise audited redrive.

The two projected fixture IDs are excluded from the default event map and public-event totals. Their coordinates are copied from a source row purely to create valid test envelopes; they are not additional observed earthquakes. Queue capacity and concurrent-ingestion tests use separately generated unit fixtures in temporary databases.

## Evidence files

`evidence/summary.json` records actual process-experiment checks, durations, counts, replay digest and limits. `events.json` holds normalized projection records. `deadletters.json` preserves the invalid wire body and redrive status. `broker-process.log` is actual subprocess output; local ephemeral port and runtime-directory names may differ between executions.

## The ones nobody heard

`jelly/results.json` is written by `seismic missed` from the same week. It uses the 1,975 earthquakes with a magnitude, rounded to a tenth, and leaves out quarry blasts and ice. The rule that small ones are about ten times as common for each step down is Gutenberg and Richter's, from 1944. The steepness is Aki's maximum likelihood estimate (1965) with Utsu's correction for rounding, from the 86 at magnitude 4.5 and up. The range comes from drawing the week again 4,000 times. The list mixes several kinds of magnitude, as published.

`jelly/land.json` is Natural Earth's 1:110m land, public domain, by way of the `world-atlas` package, rounded to a tenth of a degree. The fonts, Modak and Lexend, are under the SIL Open Font License, with the texts in `jelly/page`.
