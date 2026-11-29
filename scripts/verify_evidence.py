"""Independent Python reconciliation of the Go projection with the source GeoJSON."""
import hashlib
import json
from pathlib import Path
import sys

ROOT = Path(__file__).resolve().parents[1]
EVIDENCE = Path(sys.argv[1]) if len(sys.argv)>1 else ROOT/'evidence'
raw = (ROOT/'data/usgs-week.geojson').read_bytes()
source = json.loads(raw)
manifest = json.loads((ROOT/'data/source-manifest.json').read_text(encoding='utf-8'))
summary = json.loads((EVIDENCE/'summary.json').read_text(encoding='utf-8'))
projected = json.loads((EVIDENCE/'events.json').read_text(encoding='utf-8'))
assert hashlib.sha256(raw).hexdigest() == manifest['sha256'] == summary['source_sha256']
expected = {}
for feature in source['features']:
    p = feature['properties']; lon,lat,depth = feature['geometry']['coordinates']
    event = {'id':feature['id'],'updated_ms':p['updated'],'occurred_ms':p['time'],'longitude':lon,'latitude':lat,'depth_km':depth,'magnitude':p['mag'],'place':p['place'],'type':p['type'],'source_url':p['url'],'origin':'usgs'}
    assert event['id'] not in expected
    expected[event['id']] = event
actual = {event['id']:event for event in projected if event['origin']=='usgs'}
assert expected == actual, 'Projection fields differ from original public source'
assert len(expected) == manifest['features'] == summary['source_events']
fixtures = [event for event in projected if event['origin']=='fault-fixture']
assert {event['id'] for event in fixtures} == {'fixture-ordering','fixture-corrected'}
assert all(check['passed'] for check in summary['checks']) and len(summary['checks']) == 11
assert summary['counts']['pending'] == 0
assert summary['counts']['real_projected'] == len(expected)
assert summary['counts']['redrives'] == 1
assert summary['broker']['forced_process_kills'] == 2
assert summary['broker']['stream_messages'] == len(expected)+4
assert summary['counts']['inbox'] == len(expected)+3
print(json.dumps({'result':'pass','independently_reconciled_source_events':len(expected),'explicit_projected_fixtures':len(fixtures),'checks':len(summary['checks'])}))
