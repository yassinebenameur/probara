'use client';

import { CheckCircle2, Loader2, Send, XCircle } from 'lucide-react';
import type { TestMonitorConfigResponse } from '@/lib/api';
import { Location } from '@/lib/types';
import Button from '@/components/ui/Button';
import type { ConfigTest } from './useConfigTest';

interface ProbeTestRowProps {
  configTest: ConfigTest;
  onTest: () => void;
  /** The form is saving. */
  loading: boolean;
  /** The monitor's selected locations, offered as where to test from. */
  locationIds: string[];
  availableLocations: Location[];
  /** The success line, from the check's result ("Reply in 12ms, 40 bytes"). */
  describeSuccess: (result: TestMonitorConfigResponse) => string;
}

/**
 * The Test row of the UDP and NTP forms: one check from a worker without
 * saving, from the default fleet or one of the monitor's locations, and its
 * verdict on one line.
 */
export default function ProbeTestRow({ configTest, onTest, loading, locationIds, availableLocations, describeSuccess }: ProbeTestRowProps) {
  const test = configTest.state;
  return (
    <div className="glass-well flex flex-wrap items-center gap-3 px-4 py-3">
      <Button
        type="button"
        onClick={onTest}
        disabled={test.phase === 'running' || loading}
        icon={
          test.phase === 'running' ? (
            <Loader2 className="h-4 w-4 animate-spin" strokeWidth={1.75} />
          ) : (
            <Send className="h-4 w-4" strokeWidth={1.75} />
          )
        }
      >
        {test.phase === 'running' ? 'Testing…' : 'Test now'}
      </Button>
      {locationIds.length > 0 && (
        <select
          aria-label="Test from location"
          value={configTest.locationId}
          onChange={(e) => configTest.setLocationId(e.target.value)}
          className="input input-sm !w-auto"
        >
          <option value="">Test from: default fleet</option>
          {availableLocations
            .filter((loc) => locationIds.includes(loc.id))
            .map((loc) => (
              <option key={loc.id} value={loc.id}>
                Test from: {loc.name}
              </option>
            ))}
        </select>
      )}
      <div aria-live="polite" className="min-w-0">
        {test.phase === 'idle' && <p className="text-xs text-slate-500">Runs one check from a worker without saving anything.</p>}
        {test.phase === 'done' && test.result.status === 'success' && (
          <p className="flex items-center gap-1.5 text-xs text-emerald-300">
            <CheckCircle2 className="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} />
            <span className="break-all">{describeSuccess(test.result)}</span>
          </p>
        )}
        {test.phase === 'done' && test.result.status !== 'success' && (
          <p className="flex min-w-0 items-center gap-1.5 text-xs text-rose-300">
            <XCircle className="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} />
            <span className="break-words">{test.result.error_message || 'Check failed'}</span>
          </p>
        )}
        {test.phase === 'request_failed' && (
          <p className="flex min-w-0 items-center gap-1.5 text-xs text-amber-300">
            <XCircle className="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} />
            <span className="break-words">{test.message}</span>
          </p>
        )}
      </div>
    </div>
  );
}
