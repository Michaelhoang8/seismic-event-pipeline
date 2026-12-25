// The same sums as internal/heard, for the page.
export const SURE = 4.5;

/** How many times rarer each step up is, as a power of ten. Aki's estimate, from the big ones only. */
export function steepness(magnitudes) {
  const big = magnitudes.filter((m) => m > SURE - 0.05);
  return Math.log10(Math.E) / (big.reduce((s, m) => s + m, 0) / big.length - (SURE - 0.05));
}

/** How many this size or bigger there should have been, going by the big ones. */
export const guess = (magnitudes, size) => atLeast(magnitudes, SURE) * 10 ** (steepness(magnitudes) * (SURE - size));
export const atLeast = (magnitudes, size) => magnitudes.filter((m) => m > size - 0.05).length;

/** A rough box around the fifty states: the lower 48, Alaska and Hawaii. */
export const inStates = (lon, lat) =>
  (lat > 24.4 && lat < 49 && lon > -125.5 && lon < -66.9) || (lat > 51 && lat < 72 && (lon < -129.9 || lon > 172)) || (lat > 18.5 && lat < 23 && lon > -161 && lon < -154);
