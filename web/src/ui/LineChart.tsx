import { areaPath, linePath } from './chart';
import styles from './LineChart.module.css';

export interface Series {
  label: string;
  values: readonly number[];
}

interface Props {
  /** Describes the chart for screen readers. */
  label: string;
  series: Series[];
  /** How many values fit across the chart. */
  capacity: number;
  max: number;
  height?: number;
}

/**
 * A flat line chart following the design system: 1.5 px lines in the chart
 * colours, grid lines in the border colour, and a 12 % fill under a single
 * series.
 */
export function LineChart({ label, series, capacity, max, height = 96 }: Props) {
  const width = Math.max(capacity - 1, 1);
  const only = series.length === 1 ? series[0] : undefined;
  return (
    <svg
      className={styles.chart}
      viewBox={`0 0 ${String(width)} 100`}
      preserveAspectRatio="none"
      style={{ height }}
      role="img"
      aria-label={label}
    >
      {[25, 50, 75].map((y) => (
        <line key={y} className={styles.grid} x1={0} x2={width} y1={y} y2={y} vectorEffect="non-scaling-stroke" />
      ))}
      {only && <path className={styles.fill} d={areaPath(only.values, capacity, max)} />}
      {series.map((s, i) => (
        <path
          key={s.label}
          className={styles.line}
          data-series={i + 1}
          d={linePath(s.values, capacity, max)}
          vectorEffect="non-scaling-stroke"
        />
      ))}
    </svg>
  );
}
