'use client';

import { useId, useState } from 'react';
import { Activity, ChevronRight } from 'lucide-react';
import styles from './MonitorPreview.module.css';

const periods = ['24h', '7d', '30d'] as const;
type Period = (typeof periods)[number];
type Incident = { tick: number; status: 'degraded' | 'down' };
type Reading = { uptime: string; latencyMs: number; incidents: Incident[] };

const periodLabels: Record<Period, string> = {
  '24h': 'Last 24 hours',
  '7d': 'Last 7 days',
  '30d': 'Last 30 days',
};

const monitors: {
  name: string;
  type: string;
  locations: string;
  readings: Record<Period, Reading>;
}[] = [
  {
    name: 'Checkout API',
    type: 'HTTPS',
    locations: 'Frankfurt · Virginia · Singapore',
    readings: {
      '24h': {
        uptime: '99.96%',
        latencyMs: 142,
        incidents: [{ tick: 34, status: 'degraded' }, { tick: 35, status: 'down' }],
      },
      '7d': { uptime: '99.99%', latencyMs: 138, incidents: [{ tick: 46, status: 'down' }] },
      '30d': {
        uptime: '99.98%',
        latencyMs: 144,
        incidents: [
          { tick: 12, status: 'down' },
          { tick: 13, status: 'degraded' },
          { tick: 47, status: 'down' },
        ],
      },
    },
  },
  {
    name: 'Production database',
    type: 'PostgreSQL',
    locations: 'Private network · Frankfurt',
    readings: {
      '24h': { uptime: '100%', latencyMs: 18, incidents: [] },
      '7d': { uptime: '100%', latencyMs: 19, incidents: [] },
      '30d': { uptime: '100%', latencyMs: 21, incidents: [{ tick: 24, status: 'degraded' }] },
    },
  },
  {
    name: 'Login journey',
    type: 'Browser',
    locations: 'Frankfurt · Virginia',
    readings: {
      '24h': { uptime: '100%', latencyMs: 1800, incidents: [{ tick: 19, status: 'degraded' }] },
      '7d': {
        uptime: '99.98%',
        latencyMs: 1900,
        incidents: [
          { tick: 6, status: 'down' },
          { tick: 31, status: 'degraded' },
          { tick: 43, status: 'degraded' },
        ],
      },
      '30d': {
        uptime: '99.95%',
        latencyMs: 2000,
        incidents: [
          { tick: 11, status: 'degraded' },
          { tick: 18, status: 'down' },
          { tick: 34, status: 'down' },
          { tick: 43, status: 'degraded' },
        ],
      },
    },
  },
  {
    name: 'European edge',
    type: 'Ping',
    locations: 'Frankfurt · Virginia · Singapore',
    readings: {
      '24h': { uptime: '100%', latencyMs: 31, incidents: [] },
      '7d': { uptime: '100%', latencyMs: 34, incidents: [] },
      '30d': { uptime: '100%', latencyMs: 32, incidents: [] },
    },
  },
];

const tickCount = 48;

function formatLatency(ms: number) {
  return ms < 1000 ? `${ms} ms` : `${(ms / 1000).toFixed(1)} s`;
}

function UptimeHistory({ incidents }: { incidents: Incident[] }) {
  return (
    <span className={styles.history} aria-hidden="true">
      {Array.from({ length: tickCount }, (_, tick) => {
        const status = incidents.find((incident) => incident.tick === tick)?.status ?? 'up';
        return <span className={styles.tick} data-status={status} key={tick}
          title={`Interval ${tick + 1} of ${tickCount} · ${status === 'up' ? 'Operational' : status === 'down' ? 'Down' : 'Degraded'}`} />;
      })}
    </span>
  );
}

export default function MonitorPreview({ incidentStage }: { incidentStage: number | null }) {
  const [period, setPeriod] = useState<Period>('24h');
  const headingId = useId();

  return (
    <section className={styles.preview} aria-labelledby={headingId}>
      <header className={styles.header}>
        <div className={styles.heading}>
          <span className={styles.icon}><Activity size={18} aria-hidden="true" /></span>
          <h2 id={headingId}>Monitor overview</h2>
          <span className={styles.badge}>Demo</span>
        </div>
        <div className={styles.periods} role="group" aria-label="Uptime history period">
          {periods.map((option) => (
            <button
              type="button"
              aria-label={periodLabels[option]}
              aria-pressed={option === period}
              onClick={() => setPeriod(option)}
              key={option}
            >
              {option}
            </button>
          ))}
        </div>
      </header>
      <div className={`${styles.columns} ${styles.grid}`} aria-hidden="true">
        <span>Monitor</span>
        <span>Uptime history</span>
        <span>Uptime</span>
        <span>Avg. latency</span>
      </div>
      <p className={styles.srOnly} aria-live="polite">{periodLabels[period]} selected</p>
      {monitors.map(({ name, type, locations, readings }) => {
        const { uptime, latencyMs, incidents: history } = readings[period];
        const affected = incidentStage !== null && name === 'Checkout API';
        const state = !affected ? 'Operational' : incidentStage === 0 ? 'Checking again' : 'Down';
        const status = incidentStage === 0 ? 'degraded' : 'down';
        const incidents: Incident[] = affected
          ? [...history.filter(item => item.tick !== tickCount - 1), { tick: tickCount - 1, status }]
          : history;
        const down = incidents.filter(({ status }) => status === 'down').length;
        const degraded = incidents.length - down;

        return (
          <details className={styles.monitor} key={name}>
            <summary className={styles.grid}>
              <span className={styles.identity}>
                <span className={styles.status} data-status={affected ? status : undefined} aria-hidden="true" />
                <span className={styles.labels}>
                  <strong>{name}</strong>
                  <span>{affected ? state : type}</span>
                </span>
              </span>
              <UptimeHistory incidents={incidents} />
              <span className={styles.uptime}><span className={styles.srOnly}>Uptime </span>{uptime}</span>
              <span className={styles.latency}>
                <span className={styles.srOnly}>Average latency </span>{formatLatency(latencyMs)}
              </span>
              <ChevronRight className={styles.chevron} size={16} aria-hidden="true" />
            </summary>
            <div className={styles.detail}>
              <p><strong>Current state</strong> {state}</p>
              <p><strong>Check locations</strong> {locations}</p>
              <p>
                <strong>{periodLabels[period]}</strong>
                {incidents.length === 0 ? ' No interruptions recorded' : ` ${down} down · ${degraded} degraded intervals`}
              </p>
            </div>
          </details>
        );
      })}
    </section>
  );
}
