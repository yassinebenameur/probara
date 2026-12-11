import assert from 'node:assert/strict';
import test from 'node:test';
import {
  createResponseSequencer,
  deriveIncidents,
  dependencyEdgeId,
  dependencyMapTags,
  formatDependencyMapTags,
  graphStructureKey,
  idSetKey,
  impactPath,
  mergeLiveNodes,
  nodeOperatorState,
  nodeOverlays,
  NO_OVERLAY,
  parseDependencyMapTags,
  planGraphRefresh,
  restrictGraph,
  sameOverlay,
  silencedLabel,
  suppressionSettingLabel,
  tagScope,
  type DependencyLinks,
} from './dependency-map';
import type { DependencyGraph, DependencyGraphEdge, DependencyGraphNode } from './types';

function node(id: string, extra: Partial<DependencyGraphNode> = {}): DependencyGraphNode {
  return { id, name: id.toUpperCase(), type: 'http', current_state: 'up', enabled: true, tags: [], ...extra };
}

function impactedBy(id: string, root: string, extra: Partial<DependencyGraphNode> = {}): DependencyGraphNode {
  return node(id, {
    current_state: 'down',
    alert: {
      id: `alert-${id}`,
      status: 'active',
      triggered_at: '2026-12-11T10:00:00Z',
      suppressed: true,
      suppression_reason: 'dependency',
      root_cause_monitor_id: root,
      root_cause_monitor_name: root.toUpperCase(),
      root_cause_down_since: '2026-12-11T09:58:00Z',
    },
    ...extra,
  });
}

// Edges read "from depends on to".
function links(edges: Array<[string, string]>): DependencyLinks {
  const dependenciesOf = new Map<string, string[]>();
  const dependentsOf = new Map<string, string[]>();
  for (const [from, to] of edges) {
    (dependenciesOf.get(from) ?? dependenciesOf.set(from, []).get(from)!).push(to);
    (dependentsOf.get(to) ?? dependentsOf.set(to, []).get(to)!).push(from);
  }
  return { dependenciesOf, dependentsOf };
}

function graph(nodes: DependencyGraphNode[], edges: Array<[string, string]>): DependencyGraph {
  return { nodes, edges: edges.map(([from, to]): DependencyGraphEdge => ({ from, to })) };
}

test('planGraphRefresh: state and alert changes keep the layout', () => {
  const before = graph([node('a'), node('b')], [['a', 'b']]);
  const after = graph(
    [impactedBy('a', 'b'), node('b', { current_state: 'down', in_maintenance: true, name: 'Renamed' })],
    [['a', 'b']]
  );
  assert.equal(planGraphRefresh(before, after, { editing: false }), 'live-only');
});

test('planGraphRefresh: node and edge order do not count as a change', () => {
  const before = graph([node('a'), node('b'), node('c')], [['a', 'b'], ['b', 'c']]);
  const after = graph([node('c'), node('a'), node('b')], [['b', 'c'], ['a', 'b']]);
  assert.equal(graphStructureKey(before), graphStructureKey(after));
  assert.equal(planGraphRefresh(before, after, { editing: false }), 'live-only');
});

test('planGraphRefresh: a new edge or node re-lays out', () => {
  const before = graph([node('a'), node('b'), node('c')], [['a', 'b']]);
  assert.equal(planGraphRefresh(before, graph(before.nodes, [['a', 'b'], ['c', 'b']]), { editing: false }), 'relayout');
  assert.equal(
    planGraphRefresh(before, graph([...before.nodes, node('d')], [['a', 'b']]), { editing: false }),
    'relayout'
  );
  // An edge reversed is a different structure.
  assert.equal(planGraphRefresh(before, graph(before.nodes, [['b', 'a']]), { editing: false }), 'relayout');
});

test('planGraphRefresh: the first load lays out; an edit in progress defers a structural change', () => {
  const next = graph([node('a'), node('b')], [['a', 'b']]);
  assert.equal(planGraphRefresh(null, next, { editing: true }), 'relayout');
  assert.equal(planGraphRefresh(graph([node('a')], []), next, { editing: true }), 'live-only');
});

test('mergeLiveNodes reuses unchanged nodes and the map itself', () => {
  const a = node('a');
  const b = node('b');
  const first = mergeLiveNodes(new Map(), [a, b]);
  assert.equal(first.get('a'), a);

  const same = mergeLiveNodes(first, [node('a'), node('b')]);
  assert.equal(same, first, 'nothing changed: same map');

  const next = mergeLiveNodes(first, [node('a'), node('b', { current_state: 'down' })]);
  assert.notEqual(next, first);
  assert.equal(next.get('a'), a, 'unchanged node keeps its object');
  assert.equal(next.get('b')?.current_state, 'down');

  const fewer = mergeLiveNodes(first, [node('a')]);
  assert.notEqual(fewer, first);
  assert.equal(fewer.size, 1);
});

test('deriveIncidents groups impacted monitors under each root cause', () => {
  const nodes = [
    node('db', { current_state: 'down', impacted_count: 2 }),
    impactedBy('api', 'db'),
    impactedBy('web', 'db', { alert: { ...impactedBy('web', 'db').alert!, suppressed: false, suppression_reason: undefined } }),
    node('cache', { current_state: 'down', impacted_count: 1 }),
    impactedBy('sessions', 'cache'),
    node('quiet'),
  ];
  const incidents = deriveIncidents(nodes);
  assert.deepEqual(
    incidents.map((i) => [i.rootId, i.impactedIds, i.silencedCount]),
    [
      ['db', ['api', 'web'], 2],
      ['cache', ['sessions'], 1],
    ]
  );
  assert.equal(incidents[0].rootName, 'DB');
  assert.equal(incidents[0].downSince, '2026-12-11T09:58:00Z');
});

test('deriveIncidents keeps a root cause that is not on the map, named from the alert', () => {
  const pages = impactedBy('web', 'gone');
  pages.alert = { ...pages.alert!, suppressed: false, suppression_reason: undefined };
  const incidents = deriveIncidents([impactedBy('api', 'gone'), pages]);
  assert.equal(incidents.length, 1);
  assert.equal(incidents[0].root, undefined);
  assert.equal(incidents[0].rootName, 'GONE');
  assert.deepEqual(incidents[0].impactedIds, ['api', 'web']);
  assert.equal(incidents[0].silencedCount, 1, 'counted from the impacted alerts silenced by a dependency');
});

test('createResponseSequencer drops a response older than the last applied', () => {
  const seq = createResponseSequencer();
  const background = seq.start();
  const manual = seq.start();
  assert.equal(seq.accept(manual), true, 'the newer request lands first');
  assert.equal(seq.accept(background), false, 'the older one arriving later is dropped');
  const next = seq.start();
  assert.equal(seq.accept(next), true);
  assert.equal(seq.accept(next), false, 'a response is applied once');
});

test('deriveIncidents ignores a self-referencing annotation and alerts without a root cause', () => {
  const self = impactedBy('a', 'a');
  const plain = node('b', { alert: { id: 'x', status: 'active', triggered_at: '2026-12-11T10:00:00Z', suppressed: false } });
  assert.deepEqual(deriveIncidents([self, plain]), []);
});

test('impactPath: a chain is emphasised end to end', () => {
  const l = links([['web', 'api'], ['api', 'db'], ['other', 'db']]);
  const path = impactPath(l, 'db', ['web']);
  assert.deepEqual([...path.nodes].sort(), ['api', 'db', 'web']);
  assert.deepEqual(
    [...path.edges].sort(),
    [dependencyEdgeId('api', 'db'), dependencyEdgeId('web', 'api')].sort()
  );
});

test('impactPath: a diamond keeps both branches', () => {
  // web depends on api-a and api-b, both of which depend on db.
  const l = links([['web', 'api-a'], ['web', 'api-b'], ['api-a', 'db'], ['api-b', 'db'], ['api-b', 'cache']]);
  const path = impactPath(l, 'db', ['web']);
  assert.deepEqual([...path.nodes].sort(), ['api-a', 'api-b', 'db', 'web']);
  assert.deepEqual(
    [...path.edges].sort(),
    ['api-a->db', 'api-b->db', 'web->api-a', 'web->api-b'].sort(),
    'the branch to cache is not on the way to the root cause'
  );
});

test('impactPath: with two root causes each path stays its own', () => {
  const l = links([['web', 'db'], ['jobs', 'queue'], ['web', 'queue']]);
  const nodes = [
    node('db', { current_state: 'down' }),
    node('queue', { current_state: 'down' }),
    impactedBy('web', 'db'),
    impactedBy('jobs', 'queue'),
  ];
  const [first, second] = deriveIncidents(nodes);
  const pathDb = impactPath(l, first.rootId, first.impactedIds);
  const pathQueue = impactPath(l, second.rootId, second.impactedIds);
  const byRoot = { [first.rootId]: pathDb, [second.rootId]: pathQueue };
  assert.deepEqual([...byRoot.db.edges], ['web->db']);
  assert.deepEqual([...byRoot.queue.edges], ['jobs->queue'], 'web is not impacted by queue');
});

test('impactPath: a root cause outside the visible set still yields its path from the full links', () => {
  // The caller passes the whole graph's links, whatever is on the canvas.
  const l = links([['web', 'api'], ['api', 'db']]);
  const path = impactPath(l, 'db', ['web']);
  assert.ok(path.nodes.has('db'));
  assert.ok(path.edges.has('api->db'));
});

test('impactPath: an impacted monitor no longer connected keeps its node, gains no edge', () => {
  const l = links([['api', 'db']]);
  const path = impactPath(l, 'db', ['api', 'orphan']);
  assert.ok(path.nodes.has('orphan'));
  assert.deepEqual([...path.edges], ['api->db']);
});

test('impactPath terminates on a cycle', () => {
  // The API refuses cycles; a stale or hand-made graph must still not hang.
  const l = links([['a', 'b'], ['b', 'c'], ['c', 'a'], ['c', 'root']]);
  const path = impactPath(l, 'root', ['a']);
  assert.ok(path.nodes.has('root'));
  assert.ok(path.edges.has('c->root'));
  assert.ok(path.edges.has('a->b'));
});

test('idSetKey is order-independent', () => {
  assert.equal(idSetKey(new Set(['b', 'a'])), idSetKey(['a', 'b']));
  assert.equal(idSetKey(null), '');
});

test('tagScope keeps matches plus their direct upstream and downstream', () => {
  const g = graph(
    [
      node('web', { tags: ['payments'] }),
      node('api'),
      node('db'),
      node('edge'),
      node('ledger', { tags: ['finance'] }),
      node('far'),
    ],
    [['edge', 'web'], ['web', 'api'], ['api', 'db'], ['ledger', 'far']]
  );
  assert.equal(tagScope(g, new Set()), null, 'no tag selected: no filter');

  const scope = tagScope(g, new Set(['payments']))!;
  assert.deepEqual([...scope.matched], ['web']);
  assert.deepEqual([...scope.scope].sort(), ['api', 'edge', 'web'], 'one hop each way, not db');

  const any = tagScope(g, new Set(['payments', 'finance']))!;
  assert.deepEqual([...any.matched].sort(), ['ledger', 'web'], 'ANY selected tag, as /monitors');
  assert.deepEqual([...any.scope].sort(), ['api', 'edge', 'far', 'ledger', 'web']);

  const restricted = restrictGraph(g, scope.scope);
  assert.deepEqual(restricted.nodes.map((n) => n.id).sort(), ['api', 'edge', 'web']);
  assert.deepEqual(restricted.edges.map((e) => `${e.from}->${e.to}`).sort(), ['edge->web', 'web->api']);
});

test('tag options and the ?tag= round trip follow the monitors list', () => {
  assert.deepEqual(dependencyMapTags([{ tags: ['b', 'a'] }, { tags: ['a'] }, {}], ['zz']), ['a', 'b', 'zz']);
  assert.deepEqual(parseDependencyMapTags('?tag=a&tag=b,c&focus=x'), ['a', 'b', 'c']);
  const search = formatDependencyMapTags(['core', 'pay ments'], 'x=1&tag=old');
  assert.equal(search, 'x=1&tag=core&tag=pay+ments');
  assert.deepEqual(parseDependencyMapTags(search), ['core', 'pay ments']);
  assert.equal(formatDependencyMapTags([], 'tag=a'), '');
});

test('nodeOverlays marks roots, impacted monitors and filter context', () => {
  const nodes = [node('db', { impacted_count: 1 }), impactedBy('api', 'db'), node('edge')];
  const overlays = nodeOverlays(deriveIncidents(nodes), { matched: new Set(['api']), scope: new Set(['api', 'db', 'edge']) });
  assert.deepEqual(overlays.get('db'), { impactedCount: 1, silencedCount: 1, impactedBy: null, context: true });
  assert.deepEqual(overlays.get('api'), { impactedCount: 0, silencedCount: 0, impactedBy: 'DB', context: false });
  assert.equal(overlays.get('edge')?.context, true);
  assert.ok(sameOverlay(overlays.get('api')!, { ...overlays.get('api')! }));
  assert.ok(!sameOverlay(overlays.get('api')!, NO_OVERLAY));
});

test('nodeOperatorState: paused wins over maintenance; absent enabled is running', () => {
  assert.equal(nodeOperatorState(node('a', { enabled: false, in_maintenance: true })), 'paused');
  assert.equal(nodeOperatorState(node('a', { in_maintenance: true })), 'maintenance');
  assert.equal(nodeOperatorState(node('a', { current_state: 'down' })), null);
  assert.equal(nodeOperatorState({ id: 'x', name: 'X', type: 'http', current_state: 'up' }), null);
});

test('silencedLabel says what silences an alert', () => {
  assert.equal(silencedLabel(undefined), null);
  assert.equal(silencedLabel(impactedBy('a', 'db').alert), 'Silenced: depends on DB');
  assert.equal(
    silencedLabel({ id: 'x', status: 'active', triggered_at: '', suppressed: true, suppression_reason: 'location_offline' }),
    'Silenced: location offline'
  );
  assert.match(
    silencedLabel({ id: 'x', status: 'active', triggered_at: '', suppressed: true, suppression_reason: 'dependency' })!,
    /grace period/
  );
  assert.equal(silencedLabel({ ...impactedBy('a', 'db').alert!, suppressed: false }), null);
});

test('suppressionSettingLabel reports the setting and, for inherit, what it resolves to', () => {
  assert.equal(suppressionSettingLabel({ dependency_suppression: 'on' }, { enabled: false, grace_seconds: 0 }), 'Dependency suppression: on');
  assert.match(suppressionSettingLabel({ dependency_suppression: 'off' }, null), /always pages/);
  assert.equal(
    suppressionSettingLabel({ dependency_suppression: 'inherit', dependency_suppression_effective: true }, { enabled: false, grace_seconds: 0 }),
    'Dependency suppression: workspace default (on)',
    'the server-resolved value wins'
  );
  assert.equal(
    suppressionSettingLabel({ dependency_suppression: 'inherit' }, { enabled: false, grace_seconds: 120 }),
    'Dependency suppression: workspace default (off)'
  );
  assert.equal(suppressionSettingLabel({}, null), 'Dependency suppression: workspace default');
});
