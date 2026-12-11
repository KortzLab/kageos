import { useEffect, useReducer, type ReactNode } from 'react';

import { formatBytes, formatDuration, formatPercent, formatRate } from '../../lib/format';
import { useStream } from '../../lib/stream';
import { niceMax } from '../../ui/chart';
import { LineChart } from '../../ui/LineChart';
import { addSample, emptyHistory, HISTORY, type History } from './history';
import { parseMetrics, type Metrics } from './metrics';
import styles from './Monitor.module.css';

export function Monitor() {
  const metrics = useStream('metrics', parseMetrics);
  const [history, record] = useReducer(addSample, emptyHistory);

  useEffect(() => {
    if (metrics) {
      record(metrics);
    }
  }, [metrics]);

  if (!metrics) {
    return <p className={styles.note}>Collecting metrics.</p>;
  }
  return (
    <div className={styles.monitor}>
      <Summary metrics={metrics} />
      <div className={styles.charts}>
        <CpuChart metrics={metrics} history={history} />
        <Panel title="Memory" value={`${formatBytes(metrics.memory.used)} of ${formatBytes(metrics.memory.total)}`}>
          <LineChart label="Memory used over the last five minutes" capacity={HISTORY} max={100} series={[{ label: 'Used', values: history.memory }]} />
        </Panel>
        <RateChart title="Network" label="Network throughput" history={[history.rx, history.tx]} names={['Received', 'Sent']} />
        <RateChart title="Disk I/O" label="Disk throughput" history={[history.read, history.write]} names={['Read', 'Written']} />
      </div>
      <Filesystems disks={metrics.disks} />
      {metrics.temperatures.length > 0 && <Temperatures temperatures={metrics.temperatures} />}
    </div>
  );
}

function Summary({ metrics: m }: { metrics: Metrics }) {
  const memoryShare = m.memory.total > 0 ? (m.memory.used / m.memory.total) * 100 : 0;
  const tiles: [string, string][] = [
    ['CPU', formatPercent(m.cpu.percent)],
    ['Memory', formatPercent(memoryShare)],
    ['Swap', m.swap.total > 0 ? `${formatBytes(m.swap.used)} of ${formatBytes(m.swap.total)}` : 'None'],
    ['Load', m.load.map((l) => l.toFixed(2)).join(', ')],
    ['Uptime', formatDuration(m.uptime)],
  ];
  return (
    <dl className={styles.summary}>
      {tiles.map(([label, value]) => (
        <div key={label} className={styles.tile}>
          <dt>{label}</dt>
          <dd>{value}</dd>
        </div>
      ))}
    </dl>
  );
}

function Panel({ title, value, children }: { title: string; value: ReactNode; children: ReactNode }) {
  return (
    <section className={styles.panel} aria-label={title}>
      <header className={styles.panelHeader}>
        <h3>{title}</h3>
        <span className={styles.value}>{value}</span>
      </header>
      {children}
    </section>
  );
}

function CpuChart({ metrics, history }: { metrics: Metrics; history: History }) {
  return (
    <Panel title="CPU" value={formatPercent(metrics.cpu.percent)}>
      <LineChart label="CPU use over the last five minutes" capacity={HISTORY} max={100} series={[{ label: 'CPU', values: history.cpu }]} />
      <ul className={styles.cores} aria-label="Use per core">
        {metrics.cpu.cores.map((percent, i) => (
          <li key={i} title={`Core ${String(i)}: ${formatPercent(percent)}`}>
            <span className={styles.coreBar} style={{ height: `${String(Math.max(percent, 2))}%` }} />
          </li>
        ))}
      </ul>
    </Panel>
  );
}

function RateChart({ title, label, history, names }: { title: string; label: string; history: [number[], number[]]; names: [string, string] }) {
  const [first, second] = history;
  const max = niceMax(Math.max(1024, ...first, ...second));
  return (
    <Panel
      title={title}
      value={
        <span className={styles.legend}>
          <span data-series="1">
            {names[0]} {formatRate(first.at(-1) ?? 0)}
          </span>
          <span data-series="2">
            {names[1]} {formatRate(second.at(-1) ?? 0)}
          </span>
        </span>
      }
    >
      <LineChart
        label={`${label} over the last five minutes, up to ${formatRate(max)}`}
        capacity={HISTORY}
        max={max}
        series={[
          { label: names[0], values: first },
          { label: names[1], values: second },
        ]}
      />
    </Panel>
  );
}

function Filesystems({ disks }: { disks: Metrics['disks'] }) {
  return (
    <section className={styles.section} aria-labelledby="monitor-filesystems">
      <h3 id="monitor-filesystems" className={styles.heading}>
        Filesystems
      </h3>
      <table className={styles.table}>
        <thead>
          <tr>
            <th scope="col">Mount</th>
            <th scope="col">Device</th>
            <th scope="col">Type</th>
            <th scope="col" data-numeric>
              Used
            </th>
            <th scope="col" data-numeric>
              Size
            </th>
            <th scope="col">Use</th>
          </tr>
        </thead>
        <tbody>
          {disks.map((d) => {
            const share = d.total > 0 ? (d.used / d.total) * 100 : 0;
            return (
              <tr key={d.mount}>
                <td className={styles.mono}>{d.mount}</td>
                <td className={styles.mono}>{d.device}</td>
                <td>{d.filesystem}</td>
                <td data-numeric>{formatBytes(d.used)}</td>
                <td data-numeric>{formatBytes(d.total)}</td>
                <td>
                  <span className={styles.usage} data-level={share >= 90 ? 'danger' : share >= 75 ? 'warning' : 'normal'}>
                    <span style={{ width: `${String(share)}%` }} />
                  </span>
                  <span className={styles.usageText}>{formatPercent(share)}</span>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </section>
  );
}

function Temperatures({ temperatures }: { temperatures: Metrics['temperatures'] }) {
  return (
    <section className={styles.section} aria-labelledby="monitor-temperatures">
      <h3 id="monitor-temperatures" className={styles.heading}>
        Temperatures
      </h3>
      <dl className={styles.temperatures}>
        {temperatures.map((t) => (
          <div key={t.sensor}>
            <dt className={styles.mono}>{t.sensor}</dt>
            <dd>{t.celsius.toFixed(0)} °C</dd>
          </div>
        ))}
      </dl>
    </section>
  );
}
