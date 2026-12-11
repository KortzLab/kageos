/**
 * SVG path data for a series in a viewBox `capacity - 1` wide and 100 high.
 * The newest value sits at the right edge; a series that is not yet full
 * starts part way along.
 */
export function linePath(values: readonly number[], capacity: number, max: number): string {
  const offset = capacity - values.length;
  return values
    .map((v, i) => {
      const y = 100 - Math.min(Math.max(v / max, 0), 1) * 100;
      return `${i === 0 ? 'M' : 'L'}${String(offset + i)} ${y.toFixed(2)}`;
    })
    .join('');
}

/** The path closed down to the baseline, for the flat fill under a line. */
export function areaPath(values: readonly number[], capacity: number, max: number): string {
  if (values.length === 0) {
    return '';
  }
  const start = capacity - values.length;
  return `${linePath(values, capacity, max)}L${String(capacity - 1)} 100L${String(start)} 100Z`;
}

/** The next round value at or above value (1, 2 or 5 times a power of ten). */
export function niceMax(value: number): number {
  if (value <= 0) {
    return 1;
  }
  const magnitude = 10 ** Math.floor(Math.log10(value));
  const step = [1, 2, 5, 10].find((s) => s * magnitude >= value) ?? 10;
  return step * magnitude;
}
