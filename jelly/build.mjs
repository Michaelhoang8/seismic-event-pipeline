// Pack the page into one file that opens anywhere: node jelly/build.mjs
import { readFileSync, writeFileSync } from 'node:fs';
import { steepness } from './heard.js';

const at = (name) => new URL(name, import.meta.url);
const text = (name) => readFileSync(at(name), 'utf8').replaceAll('\r\n', '\n');
const font = (name) => readFileSync(at(`page/${name}.woff2`)).toString('base64');

/** The week's earthquakes in the order they happened: minutes in, magnitude, where, and the place name. */
export function week() {
  const quakes = JSON.parse(text('../data/usgs-week.geojson'))
    .features.filter((f) => f.properties.type === 'earthquake' && f.properties.mag !== null)
    .sort((a, b) => a.properties.time - b.properties.time || (a.id < b.id ? -1 : 1));
  const start = quakes[0].properties.time;
  return {
    start,
    quakes: quakes.map((f) => [
      Math.round((f.properties.time - start) / 6e4),
      Math.round(f.properties.mag * 10) / 10,
      Math.round(f.geometry.coordinates[0] * 10) / 10,
      Math.round(f.geometry.coordinates[1] * 10) / 10,
      f.properties.place ?? '',
    ]),
  };
}
export { steepness };

let page = text('page/source.html');
for (const [key, value] of Object.entries({
  '@@SHOW@@': font('Modak'),
  '@@TEXT@@': font('Lexend'),
  '@@DATA@@': JSON.stringify({ ...week(), land: JSON.parse(text('land.json')), missed: JSON.parse(text('results.json')) }).replaceAll('<', '\\u003c'),
  '@@CODE@@': (text('heard.js') + text('page/page.js')).replace(/^export /gm, ''),
}))
  page = page.replace(key, () => value);
writeFileSync(at('index.html'), page);
