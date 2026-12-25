const $ = (selector) => document.querySelector(selector);
const escapeHTML = (value) => String(value ?? '').replace(/[&<>"']/g, (c) => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
const number = (value) => new Intl.NumberFormat('en-CA').format(value);
const date = (value) => new Date(value).toLocaleString('en-GB', { weekday:'short', day:'numeric', month:'short', hour:'2-digit', minute:'2-digit', timeZone:'UTC' });
let events = [], summary, source, deadletters, land = '', filtered = [], selected, phaseIndex = 0, playback;

// The recorded names on the left, and what the page says on the right.
const PHASES = {
  'Baseline': ['Working normally', 'The first 250 earthquakes went through.'],
  'Broker killed': ['The messenger was killed', 'New earthquakes kept arriving. They were written down and left to wait, because there was no one to carry them.'],
  'Outbox crash window': ['Killed again, at the worst moment', 'It had just passed one on, but hadn’t ticked it off. When it came back it sent it again, and the second copy was spotted.'],
  'Consumer ACK gap': ['The line dropped', 'One was put on the map, but the “got it” never made it back. It was sent again, and not counted twice.'],
  'Backlog recovered': ['All caught up', 'Every earthquake that was waiting got through.'],
  'Ordering and poison': ['Out of order, and one that made no sense', 'A correction arrived before the thing it corrected. The newer one won. A message nobody could read was held back after three tries.'],
  'Reviewed redrive': ['The bad one, fixed', 'Someone sent a corrected copy. It went through once, and the original was kept.'],
  'Replay and admission': ['The whole list, again', 'Sending it all a second time added nothing. And when there’s no room left, it says so, and doesn’t drop anything.'],
  'Projection rebuilt': ['Built again from nothing', 'A second copy of the map, made from the messages alone, came out exactly the same.'],
};
const CHECKS = {
  'Baseline real events reach projection': 'The first 250 all arrived',
  'Broker outage retains accepted revisions': 'Nothing was lost while the messenger was dead',
  'Publish-before-mark crash does not append another message': 'Sending one again didn’t make two',
  'Commit-before-ACK redelivery has one projection effect': 'Getting one twice counted once',
  'Outage backlog fully recovered': 'Everything waiting got through',
  'Late old revision cannot overwrite newer projection': 'Old news can’t replace new news',
  'Poison event quarantined after bounded retries': 'A message nobody could read was held back after three tries',
  'Reviewed redrive is auditable and idempotent': 'Fixing it twice only fixed it once',
  'Re-ingesting source snapshot creates no duplicate revisions': 'Sending the whole list again added nothing',
  'Backpressure rejects atomically before accepting a revision': 'When it’s full it says no, and keeps nothing half done',
  'Independent durable consumer rebuild matches projection': 'Building it again from nothing gave the same map',
};

async function loadJSON(url) {
  const response = await fetch(url);
  if (!response.ok) throw new Error(`Cannot load ${url}: HTTP ${response.status}`);
  return response.json();
}

function switchView(view) {
  if (!['events','recovery','quarantine','verification'].includes(view)) view = 'events';
  document.querySelectorAll('.view').forEach((section) => section.hidden = section.id !== `${view}-view`);
  document.querySelectorAll('nav button').forEach((button) => {
    if (button.dataset.view === view) button.setAttribute('aria-current', 'page');
    else button.removeAttribute('aria-current');
  });
  if (view !== 'recovery') stopPlayback();
  history.replaceState(null, '', `#${view}`);
}

function applyFilters() {
  if (!summary) return;
  const query = $('#search').value.trim().toLowerCase();
  const magnitude = $('#magnitude').value;
  const region = $('#region').value;
  filtered = events.filter((event) => {
    if (event.origin !== 'usgs') return false;
    if (query && !`${event.place} ${event.id}`.toLowerCase().includes(query)) return false;
    if (magnitude !== 'all' && (event.magnitude === null || event.magnitude < Number(magnitude))) return false;
    if (region === 'north-america' && !(event.longitude >= -170 && event.longitude <= -50 && event.latitude >= 5 && event.latitude <= 85)) return false;
    if (region === 'pacific' && Math.abs(event.longitude) < 140) return false;
    return true;
  }).sort((a,b) => b.occurred_ms - a.occurred_ms || a.id.localeCompare(b.id));
  if (!filtered.some((event) => event.id === selected?.id)) selected = filtered[0];
  $('#visible-count').textContent = `Showing ${number(filtered.length)} of ${number(summary.source_events)}`;
  renderMap(); renderList(); renderDetail();
}

const X = (lon) => ((lon + 180) / 360 * 1000).toFixed(1), Y = (lat) => ((84 - lat) / 360 * 1000).toFixed(1);
/** Land outlines. One that crosses the edge of the map is drawn again on the other side. */
function outline(shapes) {
  let path = '';
  for (const shape of shapes) for (const over of [0,-360,360]) {
    let turn = 0, was = shape[0][0];
    const points = shape.map(([lon,lat]) => {
      if (Math.abs(lon - was) > 180) turn += lon < was ? 360 : -360;
      was = lon;
      return [lon + turn + over, lat];
    });
    if (points.some(([lon]) => lon > -180 && lon < 180)) path += `M${points.map(([lon,lat]) => `${X(lon)} ${Y(lat)}`).join('L')}Z`;
  }
  return path;
}

function renderMap() {
  let svg = `<svg viewBox="0 0 1000 420" xmlns="http://www.w3.org/2000/svg"><path class="land" d="${land}"/>`;
  for (const event of filtered) {
    const size = event.magnitude >= 4.5 ? 'big' : event.magnitude >= 2.5 ? 'medium' : 'small';
    svg += `<circle class="${size}" data-id="${escapeHTML(event.id)}" cx="${X(event.longitude)}" cy="${Y(event.latitude)}" r="${Math.max(3, Math.min(11, (event.magnitude ?? 1) * 1.5)).toFixed(1)}"><title>${escapeHTML(event.place)}, ${event.magnitude ?? 'size unknown'}</title></circle>`;
  }
  if (selected) svg += `<circle class="here" cx="${X(selected.longitude)}" cy="${Y(selected.latitude)}" r="17"/>`;
  $('#map').innerHTML = svg + '</svg>';
  $('#map').querySelectorAll('[data-id]').forEach((point) => point.addEventListener('click', () => selectEvent(point.dataset.id)));
}

function renderList() {
  $('#event-list').innerHTML = filtered.slice(0,60).map((event) => `<button class="event-row" data-id="${escapeHTML(event.id)}" aria-pressed="${event.id===selected?.id}"><span class="mag">${event.magnitude === null ? '?' : event.magnitude.toFixed(1)}</span><span><span class="place">${escapeHTML(event.place || event.id)}</span><time>${date(event.occurred_ms)}</time></span></button>`).join('') + `<p>${filtered.length > 60 ? 'These are the newest 60. Search to find the rest.' : filtered.length ? 'That’s all of them.' : 'None match. Try clearing the search.'}</p>`;
  $('#event-list').querySelectorAll('button').forEach((button) => button.addEventListener('click', () => selectEvent(button.dataset.id)));
}

function selectEvent(id) {
  selected = filtered.find((event) => event.id === id);
  renderMap(); renderList(); renderDetail();
}

function renderDetail() {
  if (!selected) { $('#event-detail').innerHTML = ''; return; }
  const event = selected;
  $('#event-detail').innerHTML = `<h2>${escapeHTML(event.place || event.id)}</h2><dl><div><dt>Size</dt><dd>${event.magnitude ?? 'Unknown'}</dd></div><div><dt>When (UTC)</dt><dd>${date(event.occurred_ms)}</dd></div><div><dt>How deep</dt><dd>${event.depth_km.toFixed(1)} km</dd></div><div><dt>What it was</dt><dd>${escapeHTML(event.type)}</dd></div></dl><div class="actions"><button id="inspect-payload">See what was sent</button><a href="${escapeHTML(event.source_url)}" target="_blank" rel="noreferrer">More about it from USGS</a></div>`;
  $('#inspect-payload').addEventListener('click', () => { $('#payload-content').textContent = JSON.stringify({schema_version:1,event},null,2); $('#payload-dialog').showModal(); });
}

function renderPhase() {
  const phase = summary.phases[phaseIndex], [title, detail] = PHASES[phase.name] ?? [phase.name, phase.detail];
  $('#phase-list').innerHTML = summary.phases.map((p,index) => `<li><button data-index="${index}" ${index===phaseIndex?'aria-current="step"':''}>${escapeHTML(PHASES[p.name]?.[0] ?? p.name)}</button></li>`).join('');
  $('#phase-list').querySelectorAll('button').forEach((button) => button.addEventListener('click', () => { stopPlayback(); phaseIndex=Number(button.dataset.index); renderPhase(); }));
  $('#phase-title').textContent = title;
  $('#phase-description').textContent = detail;
  const lanes = [['Written down','revisions'],['Waiting','pending'],['Sent','published'],['On the map','projected']];
  $('#flow').innerHTML = lanes.map(([label,key]) => `<div class="flow-lane ${key}"><span>${label}</span><div class="track"><div style="width:${100*(phase.counts[key]??0)/(summary.source_events+3)}%"></div></div><b class="flow-value">${number(phase.counts[key]??0)}</b></div>`).join('');
}

function stopPlayback() { clearInterval(playback); playback=undefined; $('#play').textContent='Play'; }

function renderQuarantine() {
  const entry = deadletters[0];
  if (!entry) { $('#quarantine-content').textContent='Nothing was held back.'; return; }
  $('#quarantine-content').innerHTML = `<div class="columns even"><div class="card"><h2>The one it couldn’t read</h2><p>This was made up, to test it. It says it’s version 999, and there’s no such thing. It was tried ${entry.deliveries} times and then put aside, so it couldn’t hold up the rest.</p><pre>${escapeHTML(JSON.stringify(JSON.parse(entry.body),null,2))}</pre></div><div class="card"><h2>${entry.redriven?'Fixed':'Waiting for someone to look'}</h2><p>To fix one you need the original’s fingerprint, a corrected copy and a reason. Here the same fix was sent twice, and it went through once. The original stays, exactly as it came.</p><p>Fingerprint: <span class="hash">${escapeHTML(entry.original_sha256)}</span></p></div></div>`;
}

function renderVerification() {
  $('#checks-count').textContent=`${summary.checks.filter((c)=>c.passed).length} of ${summary.checks.length} came out right. Open one to see what was measured.`;
  $('#check-list').innerHTML=summary.checks.map((check)=>`<details class="check"><summary>${escapeHTML(CHECKS[check.name] ?? check.name)}${check.passed?'':' (went wrong)'}</summary><pre>${escapeHTML(JSON.stringify(check.detail,null,2))}</pre></details>`).join('');
  $('#source-details').innerHTML=`<p>The U.S. Geological Survey’s list of the past week, saved on ${date(source.retrieved_at_utc)} (UTC). It has ${number(source.features)} entries, and a few are quarry blasts or ice.</p><p>Fingerprint of the file: <span class="hash">${source.sha256}</span></p><p>This is a recording, not an earthquake warning.</p><p><a href="${escapeHTML(source.url)}" target="_blank" rel="noreferrer">The list as it is now</a></p>`;
}

document.querySelectorAll('nav button').forEach((button)=>button.addEventListener('click',()=>switchView(button.dataset.view)));
$('#search').addEventListener('input',applyFilters);
$('#magnitude').addEventListener('change',applyFilters);
$('#region').addEventListener('change',applyFilters);
$('#reset').addEventListener('click',()=>{$('#search').value='';$('#magnitude').value='all';$('#region').value='global';applyFilters();});
$('#close-dialog').addEventListener('click',()=>$('#payload-dialog').close());
$('#download').addEventListener('click',()=>{
  if (!source) return;
  const blob=new Blob([JSON.stringify({source_sha256:source.sha256,events:filtered},null,2)],{type:'application/json'});
  const url=URL.createObjectURL(blob),link=document.createElement('a');link.href=url;link.download='earthquakes.json';link.click();setTimeout(()=>URL.revokeObjectURL(url),1000);
});
$('#play').addEventListener('click',()=>{
  if (!summary) return;
  if(playback){stopPlayback();return;}
  phaseIndex=0;renderPhase();$('#play').textContent='Stop';
  playback=setInterval(()=>{if(phaseIndex>=summary.phases.length-1){stopPlayback();return;}phaseIndex++;renderPhase();},2200);
});

Promise.all(['/evidence/events.json','/evidence/summary.json','/data/source-manifest.json','/evidence/deadletters.json','/jelly/land.json'].map(loadJSON)).then((loaded)=>{
  [events,summary,source,deadletters]=loaded;
  land=outline(loaded[4]);
  phaseIndex=summary.phases.length-1;
  applyFilters();renderPhase();renderQuarantine();renderVerification();switchView(location.hash.slice(1));
}).catch((error)=>{$('#load-error').hidden=false;$('#load-error').textContent=`The recording didn’t load. ${error.message}`;});
