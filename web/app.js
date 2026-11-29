const $ = (selector) => document.querySelector(selector);
const escapeHTML = (value) => String(value ?? '').replace(/[&<>"']/g, (c) => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
const number = (value) => new Intl.NumberFormat('en-CA').format(value);
const date = (value) => new Date(value).toISOString().replace('T', ' ').slice(0, 16) + ' UTC';
let events = [], summary, source, deadletters, filtered = [], selected, phaseIndex = 0, playback;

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
  $('#visible-count').textContent = `${number(filtered.length)} of ${number(summary.source_events)} source events`;
  renderMap(); renderList(); renderDetail();
}

function renderMap() {
  let svg = '<svg viewBox="0 0 1000 500" preserveAspectRatio="xMidYMid meet" xmlns="http://www.w3.org/2000/svg">';
  for (let lon = -180; lon <= 180; lon += 30) {
    const x = (lon + 180) / 360 * 1000;
    svg += `<path d="M${x} 0V500" stroke="#294055" stroke-width=".7"/><text x="${Math.min(970,Math.max(8,x+5))}" y="488" fill="#6c879d" font-size="11">${lon}°</text>`;
  }
  for (let lat = -60; lat <= 60; lat += 30) {
    const y = (90 - lat) / 180 * 500;
    svg += `<path d="M0 ${y}H1000" stroke="${lat===0?'#426076':'#294055'}" stroke-width=".7"/><text x="8" y="${y-7}" fill="#6c879d" font-size="11">${lat}°</text>`;
  }
  for (const event of filtered) {
    const x = (event.longitude + 180) / 360 * 1000;
    const y = (90 - event.latitude) / 180 * 500;
    const radius = Math.max(2, Math.min(9, (event.magnitude ?? 1) * 1.2));
    const colour = event.id === selected?.id ? '#c7adff' : event.magnitude >= 4.5 ? '#f2bd79' : '#51b9b0';
    svg += `<circle data-id="${escapeHTML(event.id)}" cx="${x}" cy="${y}" r="${radius}" fill="${colour}" opacity=".7"><title>${escapeHTML(event.place)} · M ${event.magnitude ?? 'unknown'}</title></circle>`;
  }
  if (selected) {
    const x = (selected.longitude + 180) / 360 * 1000, y = (90 - selected.latitude) / 180 * 500;
    svg += `<circle cx="${x}" cy="${y}" r="13" fill="none" stroke="#dbcaff" stroke-width="1.7" pointer-events="none"/>`;
  }
  $('#map').innerHTML = svg + '</svg>';
  $('#map').querySelectorAll('[data-id]').forEach((point) => point.addEventListener('click', () => selectEvent(point.dataset.id)));
}

function renderList() {
  $('#event-list').innerHTML = filtered.slice(0,60).map((event) => `<button class="event-row" data-id="${escapeHTML(event.id)}" aria-pressed="${event.id===selected?.id}"><span class="mag">${event.magnitude === null ? '—' : event.magnitude.toFixed(1)}</span><span><span class="place">${escapeHTML(event.place || event.id)}</span><time>${date(event.occurred_ms)}</time></span></button>`).join('') + `<p class="list-note">${filtered.length > 60 ? 'Showing the newest 60 matches. Refine the search or export all matching events.' : filtered.length ? 'All matching events shown.' : 'No events match these filters.'}</p>`;
  $('#event-list').querySelectorAll('button').forEach((button) => button.addEventListener('click', () => selectEvent(button.dataset.id)));
}

function selectEvent(id) {
  selected = filtered.find((event) => event.id === id);
  renderMap(); renderList(); renderDetail();
}

function renderDetail() {
  if (!selected) { $('#event-detail').innerHTML = '<p class="muted">Change the filters to inspect an event.</p>'; return; }
  const event = selected;
  $('#event-detail').innerHTML = `<div class="detail-head"><strong>${escapeHTML(event.place || event.id)}</strong><small>${escapeHTML(event.id)}</small></div><dl class="detail-grid"><div><dt>Magnitude / type</dt><dd>${event.magnitude ?? 'Unknown'} · ${escapeHTML(event.type)}</dd></div><div><dt>Depth</dt><dd>${event.depth_km.toFixed(1)} km</dd></div><div><dt>Coordinates</dt><dd>${event.latitude.toFixed(3)}, ${event.longitude.toFixed(3)}</dd></div><div><dt>Source revision</dt><dd>${date(event.updated_ms)}</dd></div></dl><div class="detail-actions"><button id="inspect-payload">Inspect envelope</button><a href="${escapeHTML(event.source_url)}" target="_blank" rel="noreferrer">USGS event record</a></div>`;
  $('#inspect-payload').addEventListener('click', () => { $('#payload-content').textContent = JSON.stringify({schema_version:1,event},null,2); $('#payload-dialog').showModal(); });
}

function renderPhase() {
  const phase = summary.phases[phaseIndex];
  $('#phase-list').innerHTML = summary.phases.map((p,index) => `<li><button data-index="${index}" ${index===phaseIndex?'aria-current="step"':''}>${escapeHTML(p.name)}<span>${p.milliseconds.toFixed(0)} ms</span></button></li>`).join('');
  $('#phase-list').querySelectorAll('button').forEach((button) => button.addEventListener('click', () => { stopPlayback(); phaseIndex=Number(button.dataset.index); renderPhase(); }));
  $('#phase-position').textContent = `Recorded stage ${phaseIndex+1} / ${summary.phases.length}`;
  $('#phase-title').textContent = phase.name;
  $('#phase-description').textContent = phase.detail;
  const lanes = [['Accepted revisions','revisions',''],['Pending outbox','pending','pending'],['Published outbox','published',''],['Projected events','projected','applied']];
  $('#flow').innerHTML = lanes.map(([label,key,kind]) => `<div class="flow-lane"><span class="flow-label">${label}</span><div class="flow-track"><div class="flow-fill ${kind}" style="width:${100*(phase.counts[key]??0)/(summary.source_events+3)}%"></div></div><span class="flow-value">${number(phase.counts[key]??0)}</span></div>`).join('');
  $('#phase-metrics').innerHTML = [['Publish failures','publish_failures'],['Stale revisions','stale'],['Quarantined','deadletters'],['Reviewed redrives','redrives']].map(([label,key])=>`<span>${label}: <strong>${phase.counts[key]??0}</strong></span>`).join('');
}

function stopPlayback() { clearInterval(playback); playback=undefined; $('#play').textContent='Play stages'; }

function renderQuarantine() {
  const entry = deadletters[0];
  if (!entry) { $('#quarantine-content').textContent='No quarantined messages in this experiment.'; return; }
  $('#quarantine-content').innerHTML = `<div class="quarantine-grid"><div><span class="eyebrow">Stream sequence ${entry.stream_sequence}</span><h2>${escapeHTML(entry.reason)}</h2><p>${entry.deliveries} deliveries. Two delayed retries, then durable quarantine before acknowledgement.</p><pre>${escapeHTML(JSON.stringify(JSON.parse(entry.body),null,2))}</pre><p class="hash">Original SHA-256<br>${entry.original_sha256}</p></div><div><span class="status-label">${entry.redriven?'Reviewed correction recorded':'Awaiting review'}</span><h2>Original evidence retained</h2><p>The experiment submitted a separately labeled schema-one fixture. A second submission of the same correction returned the existing receipt without another outbox entry.</p><p>To redrive a message, the CLI requires its stream sequence, original body hash, corrected envelope and a review reason. The receipt, revision and outbox entry commit in one SQLite transaction.</p><pre>seismic redrive --db PATH_TO_RECORDED_DATABASE --sequence ${entry.stream_sequence} --expected-sha ${entry.original_sha256} --event reviewed-envelope.json --reason "Describe the reviewed correction"</pre><p class="muted">This page reviews recorded evidence. It does not modify a running broker or database.</p></div></div>`;
}

function renderVerification() {
  $('#checks-count').textContent=`${summary.checks.filter((c)=>c.passed).length} / ${summary.checks.length} experiment invariants passed`;
  $('#projection-digest').textContent=summary.projection_sha256;
  $('#check-list').innerHTML=summary.checks.map((check)=>`<details class="check"><summary>${escapeHTML(check.name)}<span>${check.passed?'PASS':'FAIL'}</span></summary><pre>${escapeHTML(JSON.stringify(check.detail,null,2))}</pre></details>`).join('');
  $('#source-details').innerHTML=`<p>${number(source.features)} features, downloaded ${date(source.retrieved_at_utc)}. Raw feed bytes are retained and verified before ingestion.</p><p class="hash">${source.sha256}</p><ul>${summary.boundaries.map((item)=>`<li>${escapeHTML(item)}</li>`).join('')}</ul><a href="${escapeHTML(source.url)}" target="_blank" rel="noreferrer">Publisher feed (changes over time)</a>`;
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
  const url=URL.createObjectURL(blob),link=document.createElement('a');link.href=url;link.download='filtered-usgs-events.json';link.click();setTimeout(()=>URL.revokeObjectURL(url),1000);
});
$('#play').addEventListener('click',()=>{
  if (!summary) return;
  if(playback){stopPlayback();return;}
  phaseIndex=0;renderPhase();$('#play').textContent='Pause stages';
  playback=setInterval(()=>{if(phaseIndex>=summary.phases.length-1){stopPlayback();return;}phaseIndex++;renderPhase();},1300);
});

Promise.all([loadJSON('/evidence/events.json'),loadJSON('/evidence/summary.json'),loadJSON('/data/source-manifest.json'),loadJSON('/evidence/deadletters.json')]).then(([loadedEvents,loadedSummary,loadedSource,loadedDeadletters])=>{
  events=loadedEvents;summary=loadedSummary;source=loadedSource;deadletters=loadedDeadletters;
  $('#recorded-date').textContent=date(summary.recorded_at_utc);
  $('#evidence-strip').innerHTML=`<span><strong>${number(summary.source_events)}</strong>real source events</span><span><strong>${summary.counts.pending}</strong>pending after recovery</span><span><strong>${summary.broker.forced_process_kills}</strong>broker process kills</span><span><strong>${summary.counts.projected-summary.counts.real_projected}</strong>labeled projected fixtures</span>`;
  phaseIndex=summary.phases.length-1;
  applyFilters();renderPhase();renderQuarantine();renderVerification();switchView(location.hash.slice(1));
}).catch((error)=>{$('#load-error').hidden=false;$('#load-error').textContent=`Evidence could not be loaded. ${error.message}`;});
