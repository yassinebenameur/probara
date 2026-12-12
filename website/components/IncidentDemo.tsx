'use client';

import Link from 'next/link';
import { useState } from 'react';
import { ArrowRight, BellRing, Globe2, Play, Radio, RotateCcw, X } from 'lucide-react';
import MonitorPreview from './MonitorPreview';
import ServerStack from './ServerStack';

const stages = [
  {
    label: 'Checks', icon: Radio, title: 'Checkout API', accent: 'times out.',
    copy: 'Two of three locations can’t reach the checkout API. Probara repeats the check to confirm the outage before paging anyone.',
    action: 'See the alert',
  },
  {
    label: 'Alerts', icon: BellRing, title: 'On-call gets', accent: 'the alert.',
    copy: 'The retry fails in Frankfurt and Virginia. With two locations reporting a failure, Probara alerts the on-call engineer and opens an incident.',
    action: 'View status update',
  },
  {
    label: 'Status pages', icon: Globe2, title: 'Customers', accent: 'stay informed.',
    copy: 'The public status page shows the checkout outage. Customers can follow the incident while the team works to restore service.',
    action: 'Replay demo',
  },
];

export default function IncidentDemo() {
  const [layer, setLayer] = useState<number | null>(null);
  const step = layer === null ? null : stages[layer];
  return (
    <>
      <section className="intro" aria-label="Explore Probara">
        <div className="intro-copy">
          <div aria-live="polite" aria-atomic="true">
            <div className="intro-label">
              <span />{layer === null ? 'Open source uptime monitoring' : `Incident demo  /  0${layer + 1} of 03`}
            </div>
            <div key={layer} className="step-copy">
              <h1>{step?.title ?? 'Uptime on'}<br /><span>{step?.accent ?? 'your terms.'}</span></h1>
              <p>{step?.copy ?? 'Monitor websites, APIs and private networks on your own infrastructure. Confirm outages, alert your team and keep users informed with status pages.'}</p>
            </div>
          </div>
          <div className="intro-actions">
            {step && layer !== null ? (
              <>
                <button className="button button--primary" onClick={() => setLayer((layer + 1) % stages.length)}>
                  {step.action} {layer === 2 ? <RotateCcw size={16} /> : <ArrowRight size={17} />}
                </button>
                <button className="button button--secondary" onClick={() => setLayer(null)}><X size={16} /> Exit demo</button>
              </>
            ) : (
              <>
                <Link className="button button--primary" href="/docs/getting-started/">Get started <ArrowRight size={18} /></Link>
                <button className="button button--secondary" onClick={() => setLayer(0)}>
                  <Play size={15} fill="currentColor" /> Try incident demo
                </button>
              </>
            )}
          </div>
        </div>
        <div className="network">
          <svg className="orbits" viewBox="0 0 640 520" aria-hidden="true" fill="none">
            <ellipse cx="320" cy="271" rx="310" ry="130" transform="rotate(-24 320 271)" />
            <ellipse cx="320" cy="271" rx="332" ry="146" strokeDasharray="2 6" transform="rotate(-24 320 271)" />
            <ellipse cx="320" cy="260" rx="303" ry="120" transform="rotate(22 320 260)" />
            <ellipse cx="320" cy="260" rx="320" ry="134" strokeDasharray="2 6" transform="rotate(22 320 260)" />
            <g key={layer} stroke="none" fill="#fc591d">
              <g transform="rotate(-24 320 271)">
                <circle className="signal" r="4" />
              </g>
              <g transform="rotate(22 320 260)">
                <circle className="signal return" r="4" />
              </g>
            </g>
          </svg>
          <ServerStack layer={layer} onSelect={setLayer} />
          <div role="group" aria-label="Explore the layers of an incident">
            {stages.map(({icon: Icon, label}, index) => (
              <button key={label} className={`node node-${index}`} aria-pressed={layer === index}
                onClick={() => setLayer(layer === index ? null : index)}>
                <Icon size={17} strokeWidth={2} /> {label}
              </button>
            ))}
          </div>
        </div>
      </section>
      <MonitorPreview incidentStage={layer} />
    </>
  );
}
