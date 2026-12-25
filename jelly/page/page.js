const D = JSON.parse(document.getElementById('data').textContent);
const $ = (id) => document.getElementById(id);
const say = (n) => n.toLocaleString('en');
const calm = matchMedia('(prefers-reduced-motion: reduce)').matches;
const Q = D.quakes, END = Q.at(-1)[0], colour = (m) => (m >= 4.5 ? ['#c8103e', '#ff6f8e'] : m >= 2.5 ? ['#f5751a', '#ffc27a'] : ['#5a2a8c', '#b88be6']);

/** One jelly, sitting at x,y. lean pushes the top sideways, squash pushes it down. */
function jelly(c, x, y, wide, lean, squash, [dark, light]) {
  const high = wide * 0.72 * (1 - squash), top = lean * wide, r = wide / 2;
  const across = (f, up) => x + r * f * (1 - 0.34 * up ** 1.6) + top * up * up;
  c.fillStyle = '#3a0f2b22';
  c.beginPath();
  c.ellipse(x + wide * 0.05, y + wide * 0.03, r * 1.14, r * 0.22, 0, 0, 7);
  c.fill();
  c.fillStyle = dark;
  c.beginPath();
  c.moveTo(across(-1, 0), y);
  for (let u = 0.1; u <= 0.86; u += 0.095) c.lineTo(across(-1, u), y - high * u);
  // a ruffled top, like the mould it came out of
  for (let k = -2; k <= 2; k++) c.quadraticCurveTo(across((k - 0.1) * 0.42, 1), y - high * (1.18 - 0.03 * k * k), across((k + 0.5) * 0.42, 0.93), y - high * 0.93);
  for (let u = 0.86; u > 0; u -= 0.095) c.lineTo(across(1, u), y - high * u);
  c.lineTo(across(1, 0), y);
  c.ellipse(x, y, r, r * 0.17, 0, 0, Math.PI);
  c.fill();
  if (wide < 9) return;
  c.strokeStyle = light;
  c.globalAlpha = 0.55;
  c.lineWidth = Math.max(0.8, wide * 0.035);
  c.lineCap = 'round';
  for (const f of [-0.5, 0, 0.5]) {
    c.beginPath();
    for (let u = 0.08; u <= 0.84; u += 0.095) c.lineTo(across(f, u), y - high * u + r * 0.13 * (1 - Math.abs(f)));
    c.stroke();
  }
  c.globalAlpha = 0.85;
  c.fillStyle = '#fff';
  c.beginPath();
  c.ellipse(across(-0.5, 0.78), y - high * 0.8, wide * 0.075, wide * 0.045, -0.5, 0, 7);
  c.fill();
  c.globalAlpha = 1;
}
function canvas(node) {
  const dpr = Math.min(devicePixelRatio, 2), w = node.clientWidth, h = node.clientHeight;
  node.width = w * dpr;
  node.height = h * dpr;
  const c = node.getContext('2d');
  c.setTransform(dpr, 0, 0, dpr, 0, 0);
  return [c, w, h];
}

// ---- the map
const TOP = 80, LOW = -60;
let still = document.createElement('canvas'), sc, live, W, H, lo = -9, hi = 99, at = 0, next = 0, moving = [], playing = !calm, last = 0;
const fits = (m) => m > lo - 0.05 && m < hi + 0.05;
const X = (lon) => ((lon + 180) / 360) * W, Y = (lat) => ((TOP - lat) / (TOP - LOW)) * H;
const width = (m) => (W / 1160) * (W < 600 ? 1.7 : 1) * (6.5 + 0.95 * Math.max(0, m) ** 2);
function lay() {
  $('map').style.height = ($('map').clientWidth * (TOP - LOW)) / 360 + 'px';
  [live, W, H] = canvas($('map'));
  still.width = $('map').width;
  still.height = $('map').height;
  sc = still.getContext('2d');
  sc.setTransform(live.getTransform());
  set(at);
}
function ground() {
  sc.fillStyle = '#93d6be';
  sc.fillRect(0, 0, W, H);
  sc.fillStyle = '#fffaf0';
  for (const p of D.land) {
    // Some shapes cross the edge of the map. Walk past it, and draw them again on the other side.
    for (const over of [0, -360, 360]) {
      let turn = 0, was = p[0][0];
      sc.beginPath();
      for (const [a, b] of p) {
        if (Math.abs(a - was) > 180) turn += a < was ? 360 : -360;
        was = a;
        sc.lineTo(X(a + turn + over), Y(b));
      }
      sc.fill();
    }
  }
}
const put = (c, q, lean = 0, squash = 0) => jelly(c, X(q[2]), Y(q[3]), width(q[1]), lean, squash, colour(q[1]));
function set(t) {
  at = t;
  moving = [];
  ground();
  for (next = 0; next < Q.length && Q[next][0] <= at; next++) if (fits(Q[next][1])) put(sc, Q[next]);
  frame(performance.now());
}
let latest;
function frame(now) {
  live.drawImage(still, 0, 0, W, H);
  moving = moving.filter((j) => {
    const age = (now - j.born) / 1000;
    if (age > 1.4) {
      put(sc, j.q);
      put(live, j.q);
      return false;
    }
    const s = Math.exp(-3.2 * age) * Math.sin(age * 22);
    put(live, j.q, 0.42 * s, 0.28 * Math.exp(-4 * age) * Math.cos(age * 22));
    return true;
  });
  $('time').value = at;
  const when = new Date(D.start + at * 6e4).toLocaleString('en-GB', { weekday: 'long', hour: '2-digit', minute: '2-digit', timeZone: 'UTC' });
  const seen = Q.slice(0, next).filter((q) => fits(q[1])), states = seen.filter((q) => inStates(q[2], q[3])).length;
  const words = [];
  if (at >= END) {
    words.push(`${say(seen.length)} in a week. ${Math.round((100 * states) / seen.length)}% of them are in the United States.`);
    words.push(lo < -1 && hi > 9 ? 'Look at just the small ones, then just the big ones.' : hi < 3 ? 'The ground isn’t busier there. That’s where the listening is.' : lo > 4 ? 'These are too big to miss, so this is the real map.' : 'Bigger ones start to show up everywhere else.');
  } else words.push(`${when}, ${say(seen.length)} so far`, latest ? `${latest[1].toFixed(1)} at ${latest[4]}` : '');
  $('now').replaceChildren(Object.assign(document.createElement('b'), { textContent: words[0] }), words[1]);
}
function tick(now) {
  const gone = Math.min(60, now - last);
  last = now;
  if (playing) {
    at = Math.min(END, at + gone * (END / 38000));
    for (; next < Q.length && Q[next][0] <= at; next++)
      if (fits(Q[next][1])) {
        moving.push({ q: Q[next], born: now });
        if (!latest || Q[next][1] >= 2.5 || now - latest.t > 900) latest = Object.assign([...Q[next]], { t: now });
      }
    if (at >= END) stop();
  }
  if (playing || moving.length) frame(now);
  requestAnimationFrame(tick);
}
function stop() {
  playing = false;
  $('play').textContent = 'Play the week';
}
$('play').onclick = () => {
  if (playing) return stop();
  if (at >= END) set(0);
  playing = true;
  $('play').textContent = 'Stop';
};
$('time').max = END;
$('time').oninput = () => {
  stop();
  set(+$('time').value);
};
$('show').onclick = ({ target }) => {
  const b = target.closest('[data-lo]');
  if (!b) return;
  [lo, hi] = [+b.dataset.lo, +b.dataset.hi];
  press();
  if (!playing) set(END);
  else set(at);
};
const press = () => document.querySelectorAll('[data-lo]').forEach((b) => b.setAttribute('aria-pressed', +b.dataset.lo === lo && +b.dataset.hi === hi));

// ---- knocking the table
let hit = -1e9;
function wobble(now) {
  const [c, w, h] = canvas($('big')), age = (now - hit) / 1000, m = +$('size').value;
  const far = Math.min(0.5, 0.42 * 10 ** (m - 6)), s = calm ? 1 : Math.exp(-1.5 * age), wide = Math.min(w * 0.62, h * 1.05);
  c.fillStyle = '#e9f6f0';
  c.beginPath();
  c.ellipse(w / 2, h - 44, wide * 0.72, 32, 0, 0, 7);
  c.fill();
  c.strokeStyle = '#93d6be';
  c.lineWidth = 3;
  c.stroke();
  const on = age >= 0 && age < 5;
  jelly(c, w / 2, h - 52, wide, on ? far * s * Math.sin(calm ? 1.5 : age * 15) : 0, on ? 0.5 * far * s * Math.cos(age * 15) : 0, ['#c8103e', '#ff6f8e']);
  if (on && !calm) requestAnimationFrame(wobble);
}
const FEEL = { 1: 'Nothing. Only a machine would know.', 2: 'Still nothing you could see.', 3: 'Nothing here, though you might feel one this size if it was right under you.', 4: 'A shiver, if you know to look.', 5: 'There it goes. This can crack a chimney.', 6: 'That’s a proper wobble. This can bring down weak walls.', 7: 'That’s ten times more than this table can show.' };
const words = () => {
  $('mag').textContent = `Magnitude ${$('size').value}`;
  $('feel').textContent = FEEL[Math.floor($('size').value)];
};
$('knock').onclick = () => {
  hit = performance.now();
  wobble(hit + (calm ? 1 : 0));
};
$('size').oninput = words;
$('size').onchange = $('knock').onclick;

// ---- the missing ones
$('low').oninput = () => {
  const s = D.missed.steps.find((x) => Math.round(x.size * 10) === +$('low').value), lost = s.guess - s.heard;
  $('down').textContent = `Magnitude ${s.size.toFixed(1)} and up`;
  const got = $('share').firstElementChild, gone = $('share').lastElementChild;
  got.style.width = `${Math.min(100, (100 * s.heard) / s.guess)}%`;
  got.textContent = s.heard / s.guess > 0.16 ? `${say(s.heard)} heard` : '';
  gone.style.display = lost > 0 ? '' : 'none';
  gone.textContent = lost > 0 ? `about ${say(Math.round(lost / 10 ** Math.max(0, Math.floor(Math.log10(lost)) - 1)) * 10 ** Math.max(0, Math.floor(Math.log10(lost)) - 1))} missing` : '';
  $('found').textContent = lost > 0
    ? `The list has ${say(s.heard)}. There should be about ${say(s.guess)}, and with only ${D.missed.big} big ones to go on, anywhere from ${say(s.low)} to ${say(s.high)}.`
    : `The list has ${say(s.heard)}. At this size every one gets heard, wherever it is.`;
};
$('low').oninput();
const part = (a, b) => { const l = Q.filter((q) => q[1] > a - 0.05 && q[1] < b + 0.05); return Math.round((100 * l.filter((q) => inStates(q[2], q[3])).length) / l.length); };
$('where').textContent = `They weren’t quiet. They were out at sea, or under countries with fewer instruments, or in countries that keep their own lists. The United States has ${part(-9, 2.4)}% of the small ones here, and ${part(4.5, 99)}% of the big ones.`;
$('notes').innerHTML = `The list is the <a href="https://earthquake.usgs.gov/earthquakes/feed/v1.0/geojson.php">U.S. Geological Survey’s</a>, for the week to 29 November 2026: ${say(Q.length)} earthquakes, with quarry blasts and ice left out. It’s made by American networks and doesn’t try to have everyone’s small ones. The guess uses the ${D.missed.big} at 4.5 and up, which came out ${(10 ** D.missed.steepness).toFixed(1)} times as common for each step down. One week is a small sample, so the range is wide. “In the United States” means inside rough boxes around the fifty states. This doesn’t say where or when the next one will be. Land shapes are from Natural Earth.`;

new ResizeObserver(() => {
  lay();
  wobble(performance.now());
}).observe(document.body);
if (calm) at = END;
press();
words();
lay();
if (calm) stop();
requestAnimationFrame((t) => {
  last = t;
  tick(t);
});
