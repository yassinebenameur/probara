'use client';

import { useState } from 'react';
import Link from 'next/link';
import {
  ArrowDownRight,
  ArrowRight,
  ArrowUpRight,
  BellRing,
  Boxes,
  Check,
  Clock3,
  Container,
  Copy,
  Database,
  GitBranch,
  Globe2,
  HardDrive,
  Layers3,
  MapPin,
  Network,
  Radio,
  ShieldCheck,
  Terminal,
} from 'lucide-react';
import styles from './HomeSections.module.css';

const monitorGroups = [
  {
    name: 'Web & API',
    icon: Globe2,
    monitors: [
      ['HTTP', 'Validate responses, content, TLS certificates and latency.', '#http'],
      ['WebSocket', 'Verify the upgrade and optional message exchange.', '#websocket'],
      ['Synthetic API', 'Exercise multi-step API flows using extracted values.', '#synthetic-api'],
      ['Synthetic browser', 'Run scripted user journeys in Chromium.', '#synthetic-browser'],
    ],
  },
  {
    name: 'Network & mail',
    icon: Network,
    monitors: [
      ['Ping', 'Measure ICMP packet loss and round-trip time.', '#network-protocols'],
      ['DNS', 'Check resolution and expected records.', '#network-protocols'],
      ['gRPC', 'Verify the standard gRPC health service.', '#network-protocols'],
      ['TCP', 'Test connection and optional TLS handshake.', '#network-protocols'],
      ['UDP', 'Send a datagram and check the matching reply.', '#network-protocols'],
      ['NTP', 'Check synchronization, clock offset and stratum.', '#network-protocols'],
      ['SSH', 'Verify key exchange, host key and optional login.', '#network-protocols'],
      ['SIP', 'Probe registration or run a test call.', '#network-protocols'],
      ['Domain expiry', 'Track registration expiry using RDAP or WHOIS.', '#domain'],
      ['SMTP', 'Check mail transport, TLS and optional login.', '#mail'],
      ['IMAP', 'Verify mailbox server capabilities and optional login.', '#mail'],
      ['POP3', 'Verify mailbox server capabilities and optional login.', '#mail'],
    ],
  },
  {
    name: 'Data services',
    icon: Database,
    monitors: [
      ['PostgreSQL', 'Check connectivity with an optional query assertion.', '#data-services'],
      ['MySQL', 'Check connectivity with an optional query assertion.', '#data-services'],
      ['SQL Server', 'Check connectivity with an optional query assertion.', '#data-services'],
      ['Redis', 'Verify authentication, PING and optional role.', '#data-services'],
      ['MongoDB', 'Check connectivity and optional topology constraints.', '#data-services'],
      ['RabbitMQ', 'Verify AMQP handshake, authentication and virtual-host access.', '#data-services'],
    ],
  },
  {
    name: 'Infrastructure',
    icon: HardDrive,
    monitors: [
      ['Host agent', 'Receive host metrics from an OpenTelemetry collector.', '/docs/agents/#install'],
      ['Push heartbeat', 'Check whether an external job has reported in.', '/docs/agents/#push-config'],
      ['Prometheus query', 'Compare a PromQL result against a threshold.', '#prometheus'],
      ['Group roll-up', 'Derive health from member monitors.', '#groups'],
    ],
  },
];

const monitorCount = monitorGroups.reduce((count, group) => count + group.monitors.length, 0);

const deployments = [
  {
    name: 'Docker Compose',
    icon: Container,
    description: 'Bring up the development stack on a single machine.',
    href: '/docs/deployment/#docker-compose',
    command: [
      'git clone https://github.com/yassinebenameur/probara.git',
      'cd probara',
      'cp .env.example .env',
      '',
      '# Set ADMIN_JWT_SECRET and PUBLIC_BASE_URL in .env',
      'make start-all',
    ].join('\n'),
  },
  {
    name: 'Kubernetes',
    icon: Layers3,
    description: 'Install the bundled Helm chart. Create values.prod.yaml with your pinned release, secrets and ingress settings first.',
    href: '/docs/deployment/#helm-install',
    command: [
      'helm upgrade --install probara ./helm/monitoring-platform \\',
      '  --namespace probara --create-namespace \\',
      '  --values values.prod.yaml',
    ].join('\n'),
  },
  {
    name: 'Local services',
    icon: Terminal,
    description: 'Run the Go services directly while Docker runs PostgreSQL and NATS. Start from a configured repository checkout.',
    href: '/docs/deployment/#local-process-stack',
    command: [
      'cp .env.example .env',
      '',
      '# Set ADMIN_JWT_SECRET and PUBLIC_BASE_URL in .env',
      'make start-all-local',
    ].join('\n'),
  },
];

function Platform() {
  return (
    <section className={styles.section} id="platform" aria-labelledby="platform-heading">
      <div className={styles.shell}>
        <div className={styles.splitIntro}>
          <div>
            <p className={styles.kicker}>The platform</p>
            <h2 id="platform-heading">From the first failed check<br className={styles.wideBreak} /> to the public update.</h2>
          </div>
          <p>Run checks across your networks, confirm failures and keep responders and customers informed from one self-hosted platform.</p>
        </div>
        <div className={styles.featureGrid}>
          <article className={styles.featurePrimary}>
            <div className={styles.featureCopy}>
              <span className={styles.iconBox}><MapPin size={19} aria-hidden="true" /></span>
              <h3>See where a check is failing</h3>
              <p>Run NATS-only workers inside private networks. Use location quorum and inter-location mesh checks to distinguish an outage from an isolated network problem.</p>
              <Link className={styles.textLink} href="/docs/locations/">Distributed locations <ArrowUpRight size={15} aria-hidden="true" /></Link>
            </div>
            <div className={styles.featurePreview} role="group" aria-label="Example checkout API checks by location">
              <div className={styles.previewTitle}><Globe2 size={15} aria-hidden="true" /> checkout-api</div>
              <ul className={styles.previewRows}>
                <li><span>eu-west</span><span className={styles.healthy}>Healthy</span></li>
                <li><span>us-east</span><span className={styles.healthy}>Healthy</span></li>
                <li><span>private-dc</span><span className={styles.degraded}>Degraded</span></li>
              </ul>
            </div>
          </article>
          <article className={styles.featurePrimary}>
            <div className={styles.featureCopy}>
              <span className={styles.iconBox}><BellRing size={19} aria-hidden="true" /></span>
              <h3>Escalate confirmed failures</h3>
              <p>Tune failure and recovery thresholds, schedule maintenance and route notifications to Slack, PagerDuty, email or signed webhooks.</p>
              <Link className={styles.textLink} href="/docs/alerting/">Alerting and incidents <ArrowUpRight size={15} aria-hidden="true" /></Link>
            </div>
            <div className={styles.featurePreview} role="group" aria-label="Example incident notification timeline">
              <div className={styles.previewTitle}><Clock3 size={15} aria-hidden="true" /> Incident timeline</div>
              <ul className={styles.previewRows}>
                <li><span>Failure confirmed</span><time>14:32</time></li>
                <li><span>PagerDuty notified</span><time>14:32</time></li>
                <li><span>Status update published</span><time>14:34</time></li>
              </ul>
            </div>
          </article>
          <div className={styles.featureMore}>
            <article>
              <Radio size={20} aria-hidden="true" />
              <h3>Live status pages</h3>
              <p>Publish incident and maintenance updates. Customize the built-in page or deploy a versioned Go template.</p>
              <Link className={styles.textLink} href="/docs/status-pages/">Status pages <ArrowUpRight size={15} aria-hidden="true" /></Link>
            </article>
            <article>
              <GitBranch size={20} aria-hidden="true" />
              <h3>Dependencies and local AI</h3>
              <p>Map upstream dependencies and use an optional offline model to surface suspected incident causes.</p>
              <Link className={styles.textLink} href="/docs/dependencies/">Dependencies <ArrowUpRight size={15} aria-hidden="true" /></Link>
            </article>
            <article>
              <ShieldCheck size={20} aria-hidden="true" />
              <h3>Access and audit controls</h3>
              <p>Separate workspaces, connect OIDC and control access through roles and scoped keys. MCP uses the same roles.</p>
              <Link className={styles.textLink} href="/docs/security/">Security <ArrowUpRight size={15} aria-hidden="true" /></Link>
            </article>
          </div>
        </div>
      </div>
    </section>
  );
}

function Monitoring() {
  const [selectedGroup, setSelectedGroup] = useState(0);
  const group = monitorGroups[selectedGroup];

  return (
    <section className={styles.catalog} id="monitoring" aria-labelledby="monitor-heading">
      <div className={styles.shell}>
        <div className={styles.splitIntro}>
          <div>
            <p className={styles.kicker}>{monitorCount} monitor types</p>
            <h2 id="monitor-heading">Checks for every layer</h2>
          </div>
          <p>Check what your services depend on, from DNS and database queries to login flows and background-job heartbeats.</p>
        </div>
        <div className={styles.catalogBody}>
          <div className={styles.catalogGroups} role="group" aria-label="Monitor categories">
            {monitorGroups.map(({ name, icon: Icon, monitors }, index) => (
              <button
                type="button"
                key={name}
                aria-pressed={selectedGroup === index}
                aria-controls="monitor-catalog"
                onClick={() => setSelectedGroup(index)}
              >
                <Icon size={18} aria-hidden="true" />
                <span>{name}</span>
                <small>{monitors.length}</small>
              </button>
            ))}
          </div>
          <div className={styles.catalogPanel} id="monitor-catalog">
            <h3 aria-live="polite">{group.name} <span>{group.monitors.length} monitors</span></h3>
            <ul className={styles.monitorList}>
              {group.monitors.map(([name, description, href]) => (
                <li key={name}>
                  <Link href={href.startsWith('#') ? `/docs/monitors/${href}` : href}>
                    <strong>{name}</strong>
                    <span>{description}</span>
                    <ArrowUpRight size={16} aria-hidden="true" />
                  </Link>
                </li>
              ))}
            </ul>
            <Link className={styles.textLink} href="/docs/monitors/">Full monitor reference <ArrowRight size={16} aria-hidden="true" /></Link>
          </div>
        </div>
      </div>
    </section>
  );
}

const workflow = [
  { title: 'Schedule', icon: Clock3, detail: 'The scheduler sends due checks to location-specific queues.' },
  { title: 'Run checks', icon: Boxes, detail: 'Workers execute checks while agents and push endpoints report passive results.' },
  { title: 'Evaluate', icon: GitBranch, detail: 'Stored results drive quorum, history, alerts and incident context.' },
  { title: 'Notify', icon: Radio, detail: 'Responders receive alerts and public status pages update in real time.' },
];

function Architecture() {
  return (
    <section className={styles.section} aria-labelledby="architecture-heading">
      <div className={styles.shell}>
        <div className={styles.splitIntro}>
          <div>
            <p className={styles.kicker}>Architecture</p>
            <h2 id="architecture-heading">Workers scale independently</h2>
          </div>
          <p>Go services communicate through NATS JetStream. PostgreSQL stores application state and check history.</p>
        </div>
        <ol className={styles.workflow}>
          {workflow.map(({ title, icon: Icon, detail }) => (
            <li key={title}>
              <Icon size={21} aria-hidden="true" />
              <h3>{title}</h3>
              <p>{detail}</p>
              <ArrowRight size={16} className={styles.workflowArrow} aria-hidden="true" />
            </li>
          ))}
        </ol>
        <Link className={styles.textLink} href="/docs/architecture/">Read the architecture guide <ArrowRight size={16} aria-hidden="true" /></Link>
      </div>
    </section>
  );
}

function DeploymentCommand({ deployment }: { deployment: (typeof deployments)[number] }) {
  const [copyStatus, setCopyStatus] = useState('');

  async function copyCommand() {
    try {
      await navigator.clipboard.writeText(deployment.command);
      setCopyStatus('Copied');
    } catch {
      setCopyStatus('Select the commands to copy them manually.');
    }
  }

  return (
    <div className={styles.terminal} id="deployment-command">
      <div className={styles.terminalBar}>
        <span><Terminal size={15} aria-hidden="true" /> {deployment.name}</span>
        <button type="button" aria-label="Copy commands" onClick={copyCommand}>
          {copyStatus === 'Copied' ? <Check size={16} aria-hidden="true" /> : <Copy size={16} aria-hidden="true" />}
          {copyStatus === 'Copied' ? 'Copied' : 'Copy'}
        </button>
      </div>
      <pre tabIndex={0} aria-label={`${deployment.name} commands`}><code>{deployment.command.split('\n').map((line, index) => (
        <span className={line.startsWith('#') ? styles.comment : undefined} key={index}>{line}{'\n'}</span>
      ))}</code></pre>
      <span className={styles.copyStatus} role="status">{copyStatus}</span>
    </div>
  );
}

function Deployment() {
  const [selectedDeploy, setSelectedDeploy] = useState(0);
  const deployment = deployments[selectedDeploy];

  return (
    <section className={styles.deployment} id="deployment" aria-labelledby="deploy-heading">
      <div className={styles.shell}>
        <div className={styles.deployGrid}>
          <div>
            <p className={styles.kicker}>Deployment</p>
            <h2 id="deploy-heading">Run Probara on your infrastructure</h2>
            <p className={styles.deployIntro}>Keep telemetry and credentials within your network. Use bundled PostgreSQL and NATS or connect services you already operate.</p>
            <div className={styles.deployGroups} role="group" aria-label="Deployment method">
              {deployments.map(({ name, icon: Icon }, index) => (
                <button
                  type="button"
                  key={name}
                  aria-pressed={selectedDeploy === index}
                  aria-controls="deployment-command"
                  onClick={() => setSelectedDeploy(index)}
                >
                  <Icon size={17} aria-hidden="true" />
                  {name}
                </button>
              ))}
            </div>
            <p className={styles.deployDescription} aria-live="polite">{deployment.description}</p>
            <div className={styles.deployLinks}>
              <Link className={styles.textLink} href={deployment.href}>{deployment.name} instructions <ArrowRight size={16} aria-hidden="true" /></Link>
              {selectedDeploy === 0 && (
                <Link className={styles.textLink} href="/docs/deployment/#release-compose">Release Compose <ArrowRight size={16} aria-hidden="true" /></Link>
              )}
            </div>
          </div>
          <DeploymentCommand key={deployment.name} deployment={deployment} />
        </div>
      </div>
    </section>
  );
}

export default function HomeSections() {
  return (
    <div className={styles.homeSections}>
      <Platform />
      <Monitoring />
      <Architecture />
      <Deployment />
      <section className={styles.closing} aria-labelledby="closing-heading">
        <div className={`${styles.shell} ${styles.closingInner}`}>
          <div>
            <h2 id="closing-heading">Set up your first monitor</h2>
            <p>Install Probara, run a check and choose where alerts should go.</p>
          </div>
          <div className={styles.closingActions}>
            <Link href="/docs/getting-started/">Get started <ArrowRight size={17} aria-hidden="true" /></Link>
            <a href="https://github.com/yassinebenameur/probara">View on GitHub <ArrowUpRight size={17} aria-hidden="true" /></a>
          </div>
          <ArrowDownRight className={styles.closingArrow} size={300} strokeWidth={0.65} aria-hidden="true" />
        </div>
      </section>
    </div>
  );
}
