"""Exercise the real local review UI; capture actual automated interactions."""
import argparse
from datetime import datetime, timezone
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import time
from urllib.request import urlopen

from playwright.sync_api import sync_playwright, expect

ROOT = Path(__file__).resolve().parents[1]
parser = argparse.ArgumentParser()
parser.add_argument('--browser', default='msedge')
parser.add_argument('--no-record', action='store_true')
args = parser.parse_args()
binary = ROOT / '.runtime' / ('seismic.exe' if __import__('os').name == 'nt' else 'seismic')
screenshots = ROOT / '.runtime/screenshots'
recordings = ROOT / '.runtime/recordings'
screenshots.mkdir(parents=True, exist_ok=True)
recordings.mkdir(parents=True, exist_ok=True)
checks = []
errors = []

def passed(label):
    checks.append(label)

def capture(page, name):
    if not args.no_record:
        page.wait_for_timeout(1100)
        page.screenshot(path=str(screenshots / name), full_page=True)

server = subprocess.Popen([str(binary), 'serve', '--port', '8779'], cwd=ROOT, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
try:
    for attempt in range(100):
        try:
            with urlopen('http://127.0.0.1:8779/api/health', timeout=1) as response:
                assert json.load(response)['mode'] == 'recorded-experiment'
            break
        except Exception:
            if server.poll() is not None:
                raise RuntimeError(server.stdout.read().decode())
            time.sleep(.05)
    else:
        raise RuntimeError('Review server did not become ready')
    with sync_playwright() as p:
        options = {} if args.browser == 'chromium' else {'channel': args.browser}
        browser = p.chromium.launch(**options)
        context_options = {'viewport': {'width': 1512, 'height': 1060}, 'reduced_motion': 'reduce'}
        if not args.no_record:
            context_options.update(record_video_dir=str(ROOT / '.runtime/video'), record_video_size={'width': 1512, 'height': 1060})
        context = browser.new_context(**context_options)
        page = context.new_page()
        page.on('pageerror', lambda error: errors.append(str(error)))
        page.goto('http://127.0.0.1:8779', wait_until='networkidle')
        expect(page.locator('#visible-count')).to_have_text('Showing 1,999 of 1,999')
        assert page.locator('#map circle[data-id]').count() == 1999
        passed('All 1,999 public source events render; fault fixtures are excluded from the map')
        capture(page, 'event-projection.png')
        page.locator('#search').fill('Alaska')
        expect(page.locator('.event-row').first).to_contain_text('Alaska')
        assert page.locator('#map circle[data-id]').count() < 1999
        passed('Place search updates map and selectable event list')
        page.locator('#search').fill('')
        assert page.locator('#magnitude option').count() == 4
        page.locator('#magnitude').select_option('4.5')
        assert page.locator('.event-row').count() > 0
        for magnitude in page.locator('.event-row .mag').all_text_contents():
            assert float(magnitude) >= 4.5
        passed('Magnitude filter uses source values')
        page.locator('#reset').click()
        page.locator('#region').select_option('north-america')
        assert 0 < page.locator('#map circle[data-id]').count() < 1999
        passed('Geographic window changes visible coordinates')
        page.locator('#reset').click()
        page.locator('.event-row').nth(3).click()
        page.locator('#inspect-payload').click()
        expect(page.locator('#payload-dialog')).to_be_visible()
        payload = json.loads(page.locator('#payload-content').inner_text())
        assert payload['schema_version'] == 1 and payload['event']['origin'] == 'usgs'
        passed('Selected event opens its actual normalized envelope')
        if not args.no_record:
            page.wait_for_timeout(1100)
            page.screenshot(path=str(screenshots / 'event-envelope.png'), full_page=False)
        page.keyboard.press('Escape')
        expect(page.locator('#payload-dialog')).not_to_be_visible()
        passed('Escape closes native payload dialog')
        with page.expect_download() as download_info:
            page.locator('#download').click()
        download_path = Path(download_info.value.path())
        exported = json.loads(download_path.read_text(encoding='utf-8'))
        assert len(exported['events']) == 1999
        assert exported['source_sha256'] == json.loads((ROOT/'data/source-manifest.json').read_text())['sha256']
        passed('Export contains all matching events and source fingerprint')
        page.get_by_role('button', name='When it broke', exact=True).click()
        page.locator('#phase-list button').filter(has_text='The messenger was killed').click()
        expect(page.locator('#phase-title')).to_have_text('The messenger was killed')
        assert page.locator('#flow').inner_text().find('1,749') >= 0
        passed('Outage stage shows measured pending backlog')
        capture(page, 'broker-outage.png')
        page.locator('#phase-list button').filter(has_text='All caught up').click()
        pending = page.locator('.flow-lane').filter(has_text='Waiting').locator('.flow-value').inner_text()
        assert pending == '0'
        passed('Recovery stage shows zero pending outbox')
        capture(page, 'backlog-recovered.png')
        page.get_by_role('button', name='Play', exact=True).click()
        expect(page.locator('#phase-title')).to_have_text('Working normally')
        page.get_by_role('button', name='Stop', exact=True).click()
        passed('Recorded-stage playback can be started and paused')
        page.get_by_role('button', name='Held back', exact=True).click()
        expect(page.locator('#quarantine-content')).to_contain_text('Fixed')
        expect(page.locator('#quarantine-content')).to_contain_text('tried 3 times')
        passed('Quarantine shows original poison, bounded deliveries and redrive status')
        capture(page, 'quarantine-review.png')
        page.get_by_role('button', name='What was checked', exact=True).click()
        expect(page.locator('#checks-count')).to_have_text('11 of 11 came out right. Open one to see what was measured.')
        page.locator('.check summary').nth(1).click()
        expect(page.locator('.check').nth(1).locator('pre')).to_contain_text('publish_error')
        passed('Verification exposes measured invariant details')
        capture(page, 'verification.png')
        page.get_by_role('link', name='The ones nobody heard').click()
        page.locator('[data-lo="4.5"]').click()
        expect(page.locator('#now')).to_contain_text('86 in a week')
        passed('The missing-earthquakes page opens from the same server and filters by size')
        capture(page, 'jelly.png')
        video = page.video
        context.close()
        if video and not args.no_record:
            video_path = Path(video.path())
            ffmpeg = shutil.which('ffmpeg')
            if not ffmpeg:
                raise RuntimeError('ffmpeg is required to create the MP4 recording')
            subprocess.run([ffmpeg,'-y','-i',str(video_path),'-an','-c:v','libx264','-crf','25','-pix_fmt','yuv420p','-movflags','+faststart',str(recordings/'walkthrough.mp4')],check=True,capture_output=True)
        mobile_context = browser.new_context(viewport={'width':390,'height':844}, reduced_motion='reduce')
        mobile = mobile_context.new_page()
        mobile.on('pageerror', lambda error: errors.append(str(error)))
        mobile.goto('http://127.0.0.1:8779',wait_until='networkidle')
        expect(mobile.locator('#visible-count')).to_contain_text('1,999')
        assert mobile.evaluate('document.documentElement.scrollWidth <= innerWidth')
        mobile.locator('.event-row').first.click()
        expect(mobile.locator('#event-detail')).to_contain_text('How deep')
        passed('390-pixel mobile layout has no page overflow and supports event selection')
        capture(mobile,'mobile-projection.png')
        mobile_context.close()
        browser.close()
    assert not errors, errors
    passed('No JavaScript exceptions')
    result = {'verified_at_utc':datetime.now(timezone.utc).isoformat(),'browser':args.browser,'checks_passed':len(checks),'checks':checks,'page_errors':errors,'recording_disclosure':'Actual automated interactions with recorded local experiment evidence; not a live earthquake alert service or manual development footage.','screenshots':[{'file':path.name,'sha256':hashlib.sha256(path.read_bytes()).hexdigest()} for path in sorted(screenshots.glob('*.png'))]}
    destination = ROOT / '.runtime/browser-validation.json'
    destination.write_text(json.dumps(result,indent=2)+'\n')
    print(json.dumps({'checks_passed':len(checks),'errors':errors,'evidence':str(destination)}))
finally:
    server.terminate()
    try:
        server.wait(timeout=5)
    except subprocess.TimeoutExpired:
        server.kill();server.wait()
