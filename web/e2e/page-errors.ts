import type { BrowserContext } from '@playwright/test';

export interface PageErrors {
  /** Set while a session exists. */
  signedIn: boolean;
  list: string[];
}

/**
 * Collects everything the pages of a context complain about: console errors,
 * uncaught exceptions and CSP violations. The policy is report-only today
 * (lib/csp.ts), so a violation breaks nothing visible; the DOM event reports
 * it whether or not it is enforced.
 *
 * Without a session the browser logs a 401 for each request that finds out
 * (the session probe, whatever is in flight during sign-out), and the page
 * that sent it reports "Unauthorized"; only those are let through, and only
 * while signedIn is false.
 */
export async function collectPageErrors(context: BrowserContext): Promise<PageErrors> {
  const errors: PageErrors = { signedIn: false, list: [] };
  context.on('console', (message) => {
    if (message.type() !== 'error') return;
    if (!errors.signedIn && /\b401\b|Unauthorized/.test(message.text())) return;
    errors.list.push(`console: ${message.text()} (${message.location().url})`);
  });
  context.on('weberror', (error) => {
    errors.list.push(`exception: ${error.error().stack ?? error.error()}`);
  });
  await context.exposeFunction('__reportCspViolation', (violation: string) => {
    errors.list.push(`csp: ${violation}`);
  });
  await context.addInitScript(() => {
    document.addEventListener('securitypolicyviolation', (event) => {
      const report = (window as unknown as { __reportCspViolation: (violation: string) => void }).__reportCspViolation;
      report(`${event.effectiveDirective} blocked ${event.blockedURI || 'inline'} on ${event.documentURI}`);
    });
  });
  return errors;
}
