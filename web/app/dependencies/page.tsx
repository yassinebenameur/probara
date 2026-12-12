'use client';

import dynamic from 'next/dynamic';
import { useSearchParams } from 'next/navigation';
import { Suspense, useCallback, useEffect, useMemo, useState } from 'react';
import { Tag } from 'lucide-react';

import PageHeader from '@/components/ui/PageHeader';
import Page from '@/components/ui/Page';
import LiveStatus from '@/components/ui/LiveStatus';
import FilterPopover, { type FilterOption } from '@/components/ui/FilterPopover';
import { getTagColor } from '@/components/monitors/TagPill';
import { useCanWrite, useCurrentUser } from '@/components/providers/CurrentUserProvider';
import { useAISuggestions } from '@/components/dependencies/AISuggestions';
import { useDependencyMap } from '@/components/dependencies/useDependencyMap';
import { dependencyMapTags, formatDependencyMapTags, parseDependencyMapTags } from '@/lib/dependency-map';

// React Flow touches window at module scope — load client-side only.
const DependencyGraphView = dynamic(
  () => import('@/components/dependencies/DependencyGraphView'),
  { ssr: false }
);

// Applies `?tag=` on every navigation (useSearchParams needs a Suspense
// boundary); state changes are written back with replaceState, which Next
// mirrors into useSearchParams, so the re-read then finds nothing to change.
function DependencyMapUrlSync({ onTags }: { onTags: (tags: string[]) => void }) {
  const search = useSearchParams().toString();
  useEffect(() => {
    onTags(parseDependencyMapTags(search));
  }, [search, onTags]);
  return null;
}

export default function DependenciesPage() {
  const map = useDependencyMap();
  const { refresh } = map.liveState;
  // Accepting a suggestion adds an edge: reload the map (a user-requested
  // load, so the view refits around the new layout).
  const suggestions = useAISuggestions(() => void refresh());
  // Suggestions only lead to writes (accepting adds a dependency), so the
  // trigger is a write affordance like the rest of the graph editing.
  const canWrite = useCanWrite();
  const { loading: userLoading } = useCurrentUser();

  // The tag filter lives in the URL as repeatable ?tag=, like /monitors.
  const [selectedTags, setSelectedTags] = useState<ReadonlySet<string>>(new Set());
  const [urlRead, setUrlRead] = useState(false);
  const applyUrlTags = useCallback((tags: string[]) => {
    setSelectedTags((current) =>
      current.size === tags.length && tags.every((t) => current.has(t)) ? current : new Set(tags)
    );
    setUrlRead(true);
  }, []);
  useEffect(() => {
    if (!urlRead) return;
    const search = formatDependencyMapTags([...selectedTags], window.location.search);
    if (search !== window.location.search.replace(/^\?/, '')) {
      window.history.replaceState(null, '', `${window.location.pathname}${search ? `?${search}` : ''}${window.location.hash}`);
    }
  }, [urlRead, selectedTags]);

  const tagOptions: FilterOption[] = useMemo(() => {
    const counts = new Map<string, number>();
    for (const node of map.live.values()) for (const tag of node.tags ?? []) counts.set(tag, (counts.get(tag) ?? 0) + 1);
    return dependencyMapTags(map.live.values(), selectedTags).map((tag) => ({
      value: tag,
      label: tag,
      count: counts.get(tag) ?? 0,
      dotClassName: getTagColor(tag).dot,
    }));
  }, [map.live, selectedTags]);

  return (
    <Page width="data">
      <Suspense fallback={null}>
        <DependencyMapUrlSync onTags={applyUrlTags} />
      </Suspense>
      <PageHeader
        title="Dependencies"
        subtitle="How your monitors depend on each other, and what is down because of what. Alerts use this map to point at the likely root cause."
        action={
          <div className="flex items-center gap-2">
            {map.structure && (
              <LiveStatus
                updatedAt={map.liveState.updatedAt}
                refreshing={map.liveState.refreshing}
                failed={map.liveState.failed && !map.error}
                onRefresh={() => void refresh()}
                refreshLabel="Refresh dependency map"
                className="mr-1 hidden md:inline-flex"
              />
            )}
            {tagOptions.length > 0 && (
              <FilterPopover
                label="Tags"
                noun="tag"
                icon={<Tag strokeWidth={1.75} />}
                options={tagOptions}
                selected={selectedTags}
                onChange={setSelectedTags}
                countUnit="monitors"
                hint="Monitors carrying any selected tag, with their direct dependencies and dependents"
                size="md"
              />
            )}
          </div>
        }
      />
      {suggestions.results}
      <DependencyGraphView
        map={map}
        selectedTags={selectedTags}
        canWrite={canWrite}
        permissionsLoading={userLoading}
        renderAIButton={canWrite ? suggestions.renderButton : undefined}
      />
    </Page>
  );
}
