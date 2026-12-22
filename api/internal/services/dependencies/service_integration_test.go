//go:build !unit

package dependencies_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/yassinebenameur/probara/api/internal/models"
	alertsvc "github.com/yassinebenameur/probara/api/internal/services/alerts"
	depsvc "github.com/yassinebenameur/probara/api/internal/services/dependencies"
	"github.com/yassinebenameur/probara/shared/alertrouting"
	"github.com/yassinebenameur/probara/shared/testutil"
)

func TestSetDependenciesRoundTripAndReplace(t *testing.T) {
	ctx := context.Background()
	dbClient, cleanup := testutil.SetupPostgresDB(ctx, t)
	t.Cleanup(cleanup)

	tenantID := testutil.InsertTenant(ctx, t, dbClient, "deps")
	api := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "API")
	postgres := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "Postgres")
	redis := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "Redis")
	svc := depsvc.NewService(dbClient)

	// Duplicates in the request collapse to one edge.
	require.NoError(t, svc.SetDependencies(ctx, tenantID, api, []uuid.UUID{postgres, redis, postgres}))
	deps, err := svc.GetDependencies(ctx, tenantID, api)
	require.NoError(t, err)
	require.Len(t, deps, 2)

	dependents, err := svc.GetDependents(ctx, tenantID, postgres)
	require.NoError(t, err)
	require.Len(t, dependents, 1)
	require.Equal(t, api, dependents[0].ID)

	// Full replace: dropping redis keeps only postgres.
	require.NoError(t, svc.SetDependencies(ctx, tenantID, api, []uuid.UUID{postgres}))
	deps, err = svc.GetDependencies(ctx, tenantID, api)
	require.NoError(t, err)
	require.Len(t, deps, 1)
	require.Equal(t, postgres, deps[0].ID)

	// Empty replace clears everything.
	require.NoError(t, svc.SetDependencies(ctx, tenantID, api, nil))
	deps, err = svc.GetDependencies(ctx, tenantID, api)
	require.NoError(t, err)
	require.Empty(t, deps)
}

func TestSetDependenciesRejectsCycles(t *testing.T) {
	ctx := context.Background()
	dbClient, cleanup := testutil.SetupPostgresDB(ctx, t)
	t.Cleanup(cleanup)

	tenantID := testutil.InsertTenant(ctx, t, dbClient, "deps")
	a := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "A")
	b := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "B")
	c := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "C")
	svc := depsvc.NewService(dbClient)

	require.ErrorIs(t, svc.SetDependencies(ctx, tenantID, a, []uuid.UUID{a}),
		depsvc.ErrDependencyCycle, "self-dependency")

	// B depends on A; adding A -> B is a direct cycle.
	require.NoError(t, svc.SetDependencies(ctx, tenantID, b, []uuid.UUID{a}))
	require.ErrorIs(t, svc.SetDependencies(ctx, tenantID, a, []uuid.UUID{b}),
		depsvc.ErrDependencyCycle, "direct cycle")

	// C depends on B (which depends on A); adding A -> C is a transitive cycle.
	require.NoError(t, svc.SetDependencies(ctx, tenantID, c, []uuid.UUID{b}))
	require.ErrorIs(t, svc.SetDependencies(ctx, tenantID, a, []uuid.UUID{c}),
		depsvc.ErrDependencyCycle, "transitive cycle")

	// A failed set must not leave partial edges behind.
	deps, err := svc.GetDependencies(ctx, tenantID, a)
	require.NoError(t, err)
	require.Empty(t, deps)

	// Replacing a set with reordered-but-acyclic edges must not false-positive.
	require.NoError(t, svc.SetDependencies(ctx, tenantID, c, []uuid.UUID{a, b}))
}

func TestAddAndRemoveSingleDependency(t *testing.T) {
	ctx := context.Background()
	dbClient, cleanup := testutil.SetupPostgresDB(ctx, t)
	t.Cleanup(cleanup)

	tenantID := testutil.InsertTenant(ctx, t, dbClient, "deps")
	otherTenant := testutil.InsertTenant(ctx, t, dbClient, "other")
	api := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "API")
	postgres := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "Postgres")
	foreign := testutil.InsertHTTPMonitor(ctx, t, dbClient, otherTenant, "Foreign")
	svc := depsvc.NewService(dbClient)

	// Add, then idempotent re-add.
	require.NoError(t, svc.AddDependency(ctx, tenantID, api, postgres))
	require.NoError(t, svc.AddDependency(ctx, tenantID, api, postgres))
	deps, err := svc.GetDependencies(ctx, tenantID, api)
	require.NoError(t, err)
	require.Len(t, deps, 1)

	// Cycle and tenant guards.
	require.ErrorIs(t, svc.AddDependency(ctx, tenantID, postgres, api), depsvc.ErrDependencyCycle)
	require.ErrorIs(t, svc.AddDependency(ctx, tenantID, api, api), depsvc.ErrDependencyCycle)
	require.ErrorIs(t, svc.AddDependency(ctx, tenantID, api, foreign), depsvc.ErrMonitorNotFound)

	// Remove, then idempotent re-remove.
	require.NoError(t, svc.RemoveDependency(ctx, tenantID, api, postgres))
	require.NoError(t, svc.RemoveDependency(ctx, tenantID, api, postgres))
	deps, err = svc.GetDependencies(ctx, tenantID, api)
	require.NoError(t, err)
	require.Empty(t, deps)

	// Cross-tenant remove must not touch the edge.
	require.NoError(t, svc.AddDependency(ctx, tenantID, api, postgres))
	require.NoError(t, svc.RemoveDependency(ctx, otherTenant, api, postgres))
	deps, err = svc.GetDependencies(ctx, tenantID, api)
	require.NoError(t, err)
	require.Len(t, deps, 1, "edge must survive a cross-tenant delete attempt")
}

func TestSetDependenciesRejectsCrossTenantAndUnknownTargets(t *testing.T) {
	ctx := context.Background()
	dbClient, cleanup := testutil.SetupPostgresDB(ctx, t)
	t.Cleanup(cleanup)

	tenantA := testutil.InsertTenant(ctx, t, dbClient, "tenant-a")
	tenantB := testutil.InsertTenant(ctx, t, dbClient, "tenant-b")
	monitorA := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantA, "A")
	monitorB := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantB, "B")
	svc := depsvc.NewService(dbClient)

	require.ErrorIs(t, svc.SetDependencies(ctx, tenantA, monitorA, []uuid.UUID{monitorB}),
		depsvc.ErrMonitorNotFound, "cross-tenant dependency")
	require.ErrorIs(t, svc.SetDependencies(ctx, tenantA, monitorA, []uuid.UUID{uuid.New()}),
		depsvc.ErrMonitorNotFound, "unknown dependency target")
	require.ErrorIs(t, svc.SetDependencies(ctx, tenantA, monitorB, []uuid.UUID{monitorA}),
		depsvc.ErrMonitorNotFound, "monitor from another tenant")
}

func TestGetDependencyGraph(t *testing.T) {
	ctx := context.Background()
	dbClient, cleanup := testutil.SetupPostgresDB(ctx, t)
	t.Cleanup(cleanup)

	tenantID := testutil.InsertTenant(ctx, t, dbClient, "deps")
	otherTenant := testutil.InsertTenant(ctx, t, dbClient, "other")
	api := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "API")
	postgres := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "Postgres")
	lonely := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "Lonely")
	foreignAPI := testutil.InsertHTTPMonitor(ctx, t, dbClient, otherTenant, "Foreign API")
	foreignDB := testutil.InsertHTTPMonitor(ctx, t, dbClient, otherTenant, "Foreign DB")
	svc := depsvc.NewService(dbClient)

	require.NoError(t, svc.SetDependencies(ctx, tenantID, api, []uuid.UUID{postgres}))
	require.NoError(t, svc.SetDependencies(ctx, otherTenant, foreignAPI, []uuid.UUID{foreignDB}))

	graph, err := svc.GetDependencyGraph(ctx, tenantID)
	require.NoError(t, err)
	require.Len(t, graph.Edges, 1, "only this tenant's edges")
	require.Equal(t, api, graph.Edges[0].From)
	require.Equal(t, postgres, graph.Edges[0].To)

	require.Len(t, graph.Nodes, 2, "only monitors participating in an edge")
	nodeIDs := map[uuid.UUID]bool{}
	for _, n := range graph.Nodes {
		nodeIDs[n.ID] = true
	}
	require.True(t, nodeIDs[api])
	require.True(t, nodeIDs[postgres])
	require.False(t, nodeIDs[lonely])
}

// graphNodesByID indexes a graph's nodes for assertions.
func graphNodesByID(nodes []models.DependencyGraphNode) map[uuid.UUID]models.DependencyGraphNode {
	out := make(map[uuid.UUID]models.DependencyGraphNode, len(nodes))
	for _, n := range nodes {
		out[n.ID] = n
	}
	return out
}

// TestGetDependencyGraphLiveFields covers what the map shows beyond
// structure: paused, maintenance, tags, the per-monitor and effective
// suppression policy, the open alert (suppressed or not, with its root
// cause), the root cause's impacted count, and the workspace policy — for a
// workspace with suppression on and then off. Another workspace's graph,
// alerts and policy never leak in.
func TestGetDependencyGraphLiveFields(t *testing.T) {
	ctx := context.Background()
	dbClient, cleanup := testutil.SetupPostgresDB(ctx, t)
	t.Cleanup(cleanup)

	tenantID := testutil.InsertTenant(ctx, t, dbClient, "deps-live")
	otherTenant := testutil.InsertTenant(ctx, t, dbClient, "deps-other")
	db := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "Postgres")
	api := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "API")
	web := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "Web")
	paused := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "Batch")
	maint := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "Reports")
	foreignDB := testutil.InsertHTTPMonitor(ctx, t, dbClient, otherTenant, "Foreign DB")
	foreignAPI := testutil.InsertHTTPMonitor(ctx, t, dbClient, otherTenant, "Foreign API")
	svc := depsvc.NewService(dbClient)

	for _, dependent := range []uuid.UUID{api, paused, maint} {
		require.NoError(t, svc.SetDependencies(ctx, tenantID, dependent, []uuid.UUID{db}))
	}
	require.NoError(t, svc.SetDependencies(ctx, tenantID, web, []uuid.UUID{api}))
	require.NoError(t, svc.SetDependencies(ctx, otherTenant, foreignAPI, []uuid.UUID{foreignDB}))

	exec := func(query string, args ...any) {
		t.Helper()
		_, err := dbClient.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}
	exec(`UPDATE tenants SET dependency_suppression_enabled = TRUE, dependency_suppression_grace_seconds = 90 WHERE id = $1`, tenantID)
	// The other workspace keeps the default (off) and must not colour ours.
	exec(`UPDATE monitors SET tags = ARRAY['payments', 'core'] WHERE id = $1`, api)
	exec(`UPDATE monitors SET enabled = FALSE WHERE id = $1`, paused)
	exec(`UPDATE monitors SET dependency_suppression = 'off' WHERE id = $1`, web)
	exec(`UPDATE monitors SET current_state = 'down' WHERE id IN ($1, $2, $3)`, db, api, web)

	windowID := uuid.New()
	exec(`INSERT INTO maintenance_windows (id, tenant_id, title, description, starts_at, ends_at)
		VALUES ($1, $2, 'patching', '', NOW() - interval '10 minutes', NOW() + interval '1 hour')`, windowID, tenantID)
	testutil.MaterializeOneOffMaintenance(ctx, t, dbClient, windowID)
	exec(`INSERT INTO maintenance_window_monitors (maintenance_window_id, monitor_id) VALUES ($1, $2)`, windowID, maint)

	insertOpenAlert := func(tenant, monitorID uuid.UUID, status string, rootCause *uuid.UUID) uuid.UUID {
		t.Helper()
		id := uuid.New()
		exec(`INSERT INTO alerts (id, tenant_id, monitor_id, kind, status, triggered_at, failure_count,
				root_cause_monitor_id, root_cause_down_since, created_at, updated_at)
			VALUES ($1, $2, $3, 'availability', $4, NOW() - interval '5 minutes', 1, $5,
				CASE WHEN $5::uuid IS NULL THEN NULL ELSE NOW() - interval '6 minutes' END, NOW(), NOW())`,
			id, tenant, monitorID, status, rootCause)
		return id
	}
	dbAlert := insertOpenAlert(tenantID, db, "active", nil)
	apiAlert := insertOpenAlert(tenantID, api, "acknowledged", &db)
	webAlert := insertOpenAlert(tenantID, web, "active", &db)
	// A resolved alert is not the node's alert.
	exec(`INSERT INTO alerts (id, tenant_id, monitor_id, kind, status, triggered_at, resolved_at, failure_count, created_at, updated_at)
		VALUES ($1, $2, $3, 'availability', 'resolved', NOW() - interval '2 hours', NOW() - interval '1 hour', 1, NOW(), NOW())`,
		uuid.New(), tenantID, paused)
	// The other workspace's open alerts (one annotated) stay out of ours.
	insertOpenAlert(otherTenant, foreignDB, "active", nil)
	insertOpenAlert(otherTenant, foreignAPI, "active", &foreignDB)

	t.Run("suppression on", func(t *testing.T) {
		graph, err := svc.GetDependencyGraph(ctx, tenantID)
		require.NoError(t, err)
		require.True(t, graph.DependencySuppression.Enabled)
		require.Equal(t, 90, graph.DependencySuppression.GraceSeconds)
		require.Len(t, graph.Nodes, 5, "only this workspace's map")
		require.Len(t, graph.Edges, 4)
		nodes := graphNodesByID(graph.Nodes)
		require.NotContains(t, nodes, foreignDB)
		require.NotContains(t, nodes, foreignAPI)

		root := nodes[db]
		require.NotNil(t, root.Alert)
		require.Equal(t, dbAlert, root.Alert.ID)
		require.Equal(t, "active", root.Alert.Status)
		require.False(t, root.Alert.Suppressed)
		require.Nil(t, root.Alert.RootCauseMonitorID)
		require.Equal(t, 1, root.ImpactedCount, "API is silenced by it; Web opted out")
		require.Equal(t, []string{}, root.Tags)

		apiNode := nodes[api]
		require.NotNil(t, apiNode.Alert)
		require.Equal(t, apiAlert, apiNode.Alert.ID)
		require.Equal(t, "acknowledged", apiNode.Alert.Status)
		require.True(t, apiNode.Alert.Suppressed)
		require.NotNil(t, apiNode.Alert.SuppressionReason)
		require.Equal(t, alertrouting.SuppressionReasonDependency, *apiNode.Alert.SuppressionReason)
		require.NotNil(t, apiNode.Alert.RootCauseMonitorID)
		require.Equal(t, db, *apiNode.Alert.RootCauseMonitorID)
		require.NotNil(t, apiNode.Alert.RootCauseMonitorName)
		require.Equal(t, "Postgres", *apiNode.Alert.RootCauseMonitorName)
		require.NotNil(t, apiNode.Alert.RootCauseDownSince)
		require.Equal(t, "inherit", apiNode.DependencySuppression)
		require.True(t, apiNode.DependencySuppressionEffective)
		require.ElementsMatch(t, []string{"payments", "core"}, apiNode.Tags)

		webNode := nodes[web]
		require.NotNil(t, webNode.Alert)
		require.Equal(t, webAlert, webNode.Alert.ID)
		require.False(t, webNode.Alert.Suppressed, "monitor override off pages")
		require.Nil(t, webNode.Alert.SuppressionReason)
		require.NotNil(t, webNode.Alert.RootCauseMonitorID, "still annotated: impacted, not silenced")
		require.Equal(t, "off", webNode.DependencySuppression)
		require.False(t, webNode.DependencySuppressionEffective)

		pausedNode := nodes[paused]
		require.False(t, pausedNode.Enabled)
		require.Nil(t, pausedNode.Alert, "a resolved alert is not shown")
		require.False(t, pausedNode.InMaintenance)

		maintNode := nodes[maint]
		require.True(t, maintNode.Enabled)
		require.True(t, maintNode.InMaintenance)
		require.NotNil(t, maintNode.MaintenanceUntil)
		require.Nil(t, maintNode.Alert)
	})

	t.Run("suppression off", func(t *testing.T) {
		exec(`UPDATE tenants SET dependency_suppression_enabled = FALSE WHERE id = $1`, tenantID)
		t.Cleanup(func() {
			exec(`UPDATE tenants SET dependency_suppression_enabled = TRUE WHERE id = $1`, tenantID)
		})
		graph, err := svc.GetDependencyGraph(ctx, tenantID)
		require.NoError(t, err)
		require.False(t, graph.DependencySuppression.Enabled)
		nodes := graphNodesByID(graph.Nodes)
		require.Equal(t, 0, nodes[db].ImpactedCount)
		require.False(t, nodes[api].Alert.Suppressed)
		require.Nil(t, nodes[api].Alert.SuppressionReason)
		require.NotNil(t, nodes[api].Alert.RootCauseMonitorID, "annotation stays on")
		require.False(t, nodes[api].DependencySuppressionEffective)
	})

	t.Run("other workspace", func(t *testing.T) {
		graph, err := svc.GetDependencyGraph(ctx, otherTenant)
		require.NoError(t, err)
		require.False(t, graph.DependencySuppression.Enabled)
		require.Len(t, graph.Nodes, 2)
		nodes := graphNodesByID(graph.Nodes)
		require.NotNil(t, nodes[foreignAPI].Alert)
		require.Equal(t, foreignDB, *nodes[foreignAPI].Alert.RootCauseMonitorID)
		require.False(t, nodes[foreignAPI].Alert.Suppressed, "this workspace's policy is off")
	})
}

// TestGetDependencyGraphMatchesAlertsAPI pins the map to the alert list: for
// every open alert on the map, the graph's suppression reason and the root
// cause's impacted count equal what the alerts API reports for that alert,
// in each policy combination.
func TestGetDependencyGraphMatchesAlertsAPI(t *testing.T) {
	ctx := context.Background()
	dbClient, cleanup := testutil.SetupPostgresDB(ctx, t)
	t.Cleanup(cleanup)

	tenantID := testutil.InsertTenant(ctx, t, dbClient, "deps-parity")
	db := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "DB")
	api := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "API")
	web := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, "Web")
	svc := depsvc.NewService(dbClient)
	require.NoError(t, svc.SetDependencies(ctx, tenantID, api, []uuid.UUID{db}))
	require.NoError(t, svc.SetDependencies(ctx, tenantID, web, []uuid.UUID{api}))

	exec := func(query string, args ...any) {
		t.Helper()
		_, err := dbClient.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}
	alertIDs := map[uuid.UUID]uuid.UUID{}
	for monitorID, rootCause := range map[uuid.UUID]*uuid.UUID{db: nil, api: &db, web: &db} {
		id := uuid.New()
		exec(`INSERT INTO alerts (id, tenant_id, monitor_id, kind, status, triggered_at, failure_count,
				root_cause_monitor_id, created_at, updated_at)
			VALUES ($1, $2, $3, 'availability', 'active', NOW(), 1, $4, NOW(), NOW())`, id, tenantID, monitorID, rootCause)
		alertIDs[monitorID] = id
	}
	alerts := alertsvc.NewService(dbClient, nil)

	cases := []struct {
		name          string
		tenantEnabled bool
		webSetting    string
	}{
		{"tenant on, inherit", true, "inherit"},
		{"tenant on, web off", true, "off"},
		{"tenant off, inherit", false, "inherit"},
		{"tenant off, web on", false, "on"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			exec(`UPDATE tenants SET dependency_suppression_enabled = $2 WHERE id = $1`, tenantID, tc.tenantEnabled)
			exec(`UPDATE monitors SET dependency_suppression = $2 WHERE id = $1`, web, tc.webSetting)
			graph, err := svc.GetDependencyGraph(ctx, tenantID)
			require.NoError(t, err)
			nodes := graphNodesByID(graph.Nodes)
			for monitorID, alertID := range alertIDs {
				want, err := alerts.GetAlert(ctx, tenantID, alertID)
				require.NoError(t, err)
				node := nodes[monitorID]
				require.NotNil(t, node.Alert)
				require.Equal(t, want.SuppressionReason, node.Alert.SuppressionReason, "suppression of %s", node.Name)
				require.Equal(t, want.SuppressionReason != nil, node.Alert.Suppressed)
				require.Equal(t, want.ImpactedCount, node.ImpactedCount, "impacted count of %s", node.Name)
			}
		})
	}
}
