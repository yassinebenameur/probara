'use client';

import Link from 'next/link';
import { ArrowRight, ArrowUpRight, Menu, createLucideIcon } from 'lucide-react';
import { BrandMark } from './BrandMark';

// lucide 1.x dropped its brand icons; this is the GitHub mark it shipped before.
const Github = createLucideIcon('github', [
  ['path', { d: 'M15 22v-4a4.8 4.8 0 0 0-1-3.5c3 0 6-2 6-5.5.08-1.25-.27-2.48-1-3.5.28-1.15.28-2.35 0-3.5 0 0-1 0-3 1.5-2.64-.5-5.36-.5-8 0C6 2 5 2 5 2c-.3 1.15-.3 2.35 0 3.5A5.403 5.403 0 0 0 4 9c0 3.5 3 5.5 6 5.5-.39.49-.68 1.05-.85 1.65-.17.6-.22 1.23-.15 1.85v4', key: 'tonef' }],
  ['path', { d: 'M9 18c-4.51 2-5-2-7-2', key: '9comsn' }],
]);

const links = [
  { href: '/#platform', label: 'Platform' },
  { href: '/#monitoring', label: 'Monitoring' },
  { href: '/#deployment', label: 'Deployment' },
  { href: '/docs/', label: 'Docs' },
];

export function SiteHeader({ docs = false }: { docs?: boolean }) {
  const appURL = process.env.NEXT_PUBLIC_APP_URL?.trim();

  return (
    <header className={`site-header ${docs ? 'site-header--docs' : ''}`}>
      <div className="site-header__inner">
        <Link href="/" aria-label="Probara home" className="site-header__brand">
          <BrandMark />
          {docs && <span className="site-header__docs-label">Docs</span>}
        </Link>

        <nav className="site-header__nav" aria-label="Primary navigation">
          {links.map((link) => (
            <Link key={link.href} href={link.href}>
              {link.label}
            </Link>
          ))}
        </nav>

        <div className="site-header__actions">
          {appURL ? (
            <a className="button button--ghost button--small desktop-action" href={appURL}>
              Open dashboard
              <ArrowUpRight size={14} />
            </a>
          ) : (
            <a
              className="button button--ghost button--small desktop-action"
              href="https://github.com/yassinebenameur/probara"
              target="_blank"
              rel="noreferrer"
            >
              <Github size={17} /> GitHub
            </a>
          )}
          <Link className="button button--primary button--small" href="/docs/getting-started/">
            Get started <ArrowRight size={16} />
          </Link>
          <details
            className="mobile-menu"
            onKeyDown={(event) => {
              if (event.key === 'Escape') {
                event.currentTarget.open = false;
                event.currentTarget.querySelector('summary')?.focus();
              }
            }}
            onBlur={(event) => {
              if (!event.currentTarget.contains(event.relatedTarget)) event.currentTarget.open = false;
            }}
            onClick={(event) => {
              if ((event.target as Element).closest('a')) event.currentTarget.open = false;
            }}
          >
            <summary aria-label="Navigation">
              <Menu size={20} />
            </summary>
            <div className="mobile-menu__panel">
              {links.map((link) => (
                <Link key={link.href} href={link.href}>
                  {link.label}
                </Link>
              ))}
              {appURL && <a href={appURL}>Open dashboard</a>}
              <a href="https://github.com/yassinebenameur/probara">GitHub</a>
            </div>
          </details>
        </div>
      </div>
    </header>
  );
}
