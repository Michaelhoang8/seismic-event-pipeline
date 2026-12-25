import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { atLeast, guess, inStates, steepness } from './heard.js';

const read = (name) => readFileSync(new URL(name, import.meta.url), 'utf8');
const before = read('index.html');
const { week } = await import('./build.mjs');
const { quakes } = week();
const sizes = quakes.map((q) => q[1]);
const R = JSON.parse(read('results.json'));

test('the page counts and guesses the same as the Go program', () => {
  assert.equal(quakes.length, R.quakes);
  assert.ok(Math.abs(steepness(sizes) - R.steepness) < 1e-9);
  for (const s of R.steps) {
    assert.equal(atLeast(sizes, s.size), s.heard);
    assert.equal(Math.round(guess(sizes, s.size)), s.guess);
    assert.ok(s.low <= s.guess && s.guess <= s.high);
  }
});

test('the box holds the states and not their neighbours', () => {
  for (const [lon, lat] of [[-119, 36], [-150, 61], [-155.3, 19.4], [-103, 31.7], [179, 51.5]]) assert.ok(inStates(lon, lat));
  for (const [lon, lat] of [[-114, 51], [160, 53], [140, 36], [-66.5, 18], [-99, 19]]) assert.ok(!inStates(lon, lat));
});

test('nearly all the small ones are in the states, and hardly any big ones', () => {
  const share = (list) => list.filter((q) => inStates(q[2], q[3])).length / list.length;
  assert.ok(share(quakes.filter((q) => q[1] < 2.5)) > 0.95);
  assert.ok(share(quakes.filter((q) => q[1] >= 4.5)) < 0.05);
});

test('the committed page is current', () => assert.equal(read('index.html'), before));
