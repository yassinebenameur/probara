// Package dependencies manages monitor-to-monitor dependency edges
// (monitor_dependencies table): a monitor can declare upstream monitors it
// depends on, which the alerter uses to annotate downstream alerts with a
// likely root cause. Mirrors the groups service conventions: tenant scoping
// and acyclicity are enforced here, not in the schema.
package dependencies

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/yassinebenameur/probara/api/internal/apperr"
	"github.com/yassinebenameur/probara/api/internal/dbtx"
	"github.com/yassinebenameur/probara/api/internal/models"
	"github.com/yassinebenameur/probara/shared/alertrouting"
	"github.com/yassinebenameur/probara/shared/db"
	"github.com/yassinebenameur/probara/shared/maintenance"
)

var (
	ErrDependencyCycle = errors.New("dependency would create a cycle")
	ErrMonitorNotFound = apperr.ErrMonitorNotFound
)

// Service handles monitor dependency business logic.
type Service struct {
	db db.DB
}

// NewService creates a new dependency service.
func NewService(database db.DB) *Service {
	return &Service{db: database}
}

// SetDependencies replaces the full upstream dependency set of a monitor.
// All targets must exist in the tenant; edges that would create a cycle
// (directly or transitively) are rejected with ErrDependencyCycle.
func (s *Service) SetDependencies(ctx context.Context, tenantID, monitorID uuid.UUID, dependsOnIDs []uuid.UUID) error {
	seen := make(map[uuid.UUID]bool, len(dependsOnIDs))
	deduped := make([]uuid.UUID, 0, len(dependsOnIDs))
	for _, id := range dependsOnIDs {
		if id == monitorID {
			return fmt.Errorf("%w: monitor cannot depend on itself", ErrDependencyCycle)
		}
		if !seen[id] {
			seen[id] = true
			deduped = append(deduped, id)
		}
	}

	return dbtx.Run(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		var exists bool
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS (SELECT 1 FROM monitors WHERE id = $1 AND tenant_id = $2 AND deleted_at IS NULL)
		`, monitorID, tenantID).Scan(&exists); err != nil {
			return fmt.Errorf("verify monitor: %w", err)
		}
		if !exists {
			return ErrMonitorNotFound
		}

		if len(deduped) > 0 {
			idStrings := make([]string, len(deduped))
			for i, id := range deduped {
				idStrings[i] = id.String()
			}
			var count int
			if err := tx.QueryRowContext(ctx, `
				SELECT COUNT(*) FROM monitors
				WHERE id = ANY($1::uuid[]) AND tenant_id = $2 AND deleted_at IS NULL
			`, pq.Array(idStrings), tenantID).Scan(&count); err != nil {
				return fmt.Errorf("verify dependency targets: %w", err)
			}
			if count != len(deduped) {
				return fmt.Errorf("%w: one or more dependency targets do not exist", ErrMonitorNotFound)
			}
		}

		if _, err := tx.ExecContext(ctx,
			`DELETE FROM monitor_dependencies WHERE monitor_id = $1`, monitorID); err != nil {
			return fmt.Errorf("clear dependencies: %w", err)
		}

		for _, dependsOnID := range deduped {
			// Adding edge monitor→dependsOn creates a cycle iff the monitor is
			// already transitively upstream of dependsOn. Checked after the DELETE
			// so replacing a set that reorders edges doesn't false-positive, and
			// after earlier inserts so the new set is internally consistent too.
			var cycle bool
			if err := tx.QueryRowContext(ctx, `
				WITH RECURSIVE upstream AS (
					SELECT md.depends_on_id
					FROM monitor_dependencies md
					WHERE md.monitor_id = $1
					UNION
					SELECT md.depends_on_id
					FROM upstream u
					JOIN monitor_dependencies md ON md.monitor_id = u.depends_on_id
				)
				SELECT EXISTS (SELECT 1 FROM upstream WHERE depends_on_id = $2)
			`, dependsOnID, monitorID).Scan(&cycle); err != nil {
				return fmt.Errorf("validate dependency cycle: %w", err)
			}
			if cycle {
				var name string
				if err := tx.QueryRowContext(ctx,
					`SELECT name FROM monitors WHERE id = $1`, dependsOnID).Scan(&name); err != nil {
					name = dependsOnID.String()
				}
				return fmt.Errorf("%w: %q already depends on this monitor", ErrDependencyCycle, name)
			}

			if _, err := tx.ExecContext(ctx, `
				INSERT INTO monitor_dependencies (monitor_id, depends_on_id, created_at)
				VALUES ($1, $2, NOW())
				ON CONFLICT (monitor_id, depends_on_id) DO NOTHING
			`, monitorID, dependsOnID); err != nil {
				return fmt.Errorf("insert dependency: %w", err)
			}
		}

		return nil
	})
}

// AddDependency creates a single dependency edge: monitor depends on dependsOn.
// Used by the interactive graph editor; SetDependencies remains the bulk path.
func (s *Service) AddDependency(ctx context.Context, tenantID, monitorID, dependsOnID uuid.UUID) error {
	if monitorID == dependsOnID {
		return fmt.Errorf("%w: monitor cannot depend on itself", ErrDependencyCycle)
	}

	return dbtx.Run(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		var count int
		if err := tx.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM monitors
			WHERE id IN ($1, $2) AND tenant_id = $3 AND deleted_at IS NULL
		`, monitorID, dependsOnID, tenantID).Scan(&count); err != nil {
			return fmt.Errorf("verify monitors: %w", err)
		}
		if count != 2 {
			return ErrMonitorNotFound
		}

		var cycle bool
		if err := tx.QueryRowContext(ctx, `
			WITH RECURSIVE upstream AS (
				SELECT md.depends_on_id
				FROM monitor_dependencies md
				WHERE md.monitor_id = $1
				UNION
				SELECT md.depends_on_id
				FROM upstream u
				JOIN monitor_dependencies md ON md.monitor_id = u.depends_on_id
			)
			SELECT EXISTS (SELECT 1 FROM upstream WHERE depends_on_id = $2)
		`, dependsOnID, monitorID).Scan(&cycle); err != nil {
			return fmt.Errorf("validate dependency cycle: %w", err)
		}
		if cycle {
			var name string
			if err := tx.QueryRowContext(ctx,
				`SELECT name FROM monitors WHERE id = $1`, dependsOnID).Scan(&name); err != nil {
				name = dependsOnID.String()
			}
			return fmt.Errorf("%w: %q already depends on this monitor", ErrDependencyCycle, name)
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO monitor_dependencies (monitor_id, depends_on_id, created_at)
			VALUES ($1, $2, NOW())
			ON CONFLICT (monitor_id, depends_on_id) DO NOTHING
		`, monitorID, dependsOnID); err != nil {
			return fmt.Errorf("insert dependency: %w", err)
		}

		return nil
	})
}

// WouldCycle reports whether making monitorID depend on dependsOnID would
// close a cycle (monitorID is already upstream of dependsOnID, or they are
// the same monitor) — the check SetDependencies and AddDependency refuse
// with. A restore uses it to leave such an edge out instead of failing.
func (s *Service) WouldCycle(ctx context.Context, monitorID, dependsOnID uuid.UUID) (bool, error) {
	if monitorID == dependsOnID {
		return true, nil
	}
	var cycle bool
	if err := dbtx.Of(ctx, s.db).QueryRowContext(ctx, `
		WITH RECURSIVE upstream AS (
			SELECT md.depends_on_id
			FROM monitor_dependencies md
			WHERE md.monitor_id = $1
			UNION
			SELECT md.depends_on_id
			FROM upstream u
			JOIN monitor_dependencies md ON md.monitor_id = u.depends_on_id
		)
		SELECT EXISTS (SELECT 1 FROM upstream WHERE depends_on_id = $2)
	`, dependsOnID, monitorID).Scan(&cycle); err != nil {
		return false, fmt.Errorf("validate dependency cycle: %w", err)
	}
	return cycle, nil
}

// RemoveDependency deletes a single dependency edge. Removing an edge that
// does not exist is a no-op, not an error (idempotent unlink).
func (s *Service) RemoveDependency(ctx context.Context, tenantID, monitorID, dependsOnID uuid.UUID) error {
	if _, err := dbtx.Of(ctx, s.db).ExecContext(ctx, `
		DELETE FROM monitor_dependencies md
		USING monitors m
		WHERE md.monitor_id = $1 AND md.depends_on_id = $2
		  AND m.id = md.monitor_id AND m.tenant_id = $3
	`, monitorID, dependsOnID, tenantID); err != nil {
		return fmt.Errorf("remove dependency: %w", err)
	}
	return nil
}

// GetDependencies returns the monitors the given monitor depends on (upstream).
func (s *Service) GetDependencies(ctx context.Context, tenantID, monitorID uuid.UUID) ([]models.DependencyMonitor, error) {
	return s.listRelated(ctx, tenantID, monitorID, `
		SELECT m.id, m.name, m.type, m.current_state, m.last_state_change_at
		FROM monitors m
		JOIN monitor_dependencies md ON md.depends_on_id = m.id
		WHERE md.monitor_id = $1 AND m.tenant_id = $2 AND m.deleted_at IS NULL
		ORDER BY m.name
	`)
}

// GetDependents returns the monitors that depend on the given monitor (downstream).
func (s *Service) GetDependents(ctx context.Context, tenantID, monitorID uuid.UUID) ([]models.DependencyMonitor, error) {
	return s.listRelated(ctx, tenantID, monitorID, `
		SELECT m.id, m.name, m.type, m.current_state, m.last_state_change_at
		FROM monitors m
		JOIN monitor_dependencies md ON md.monitor_id = m.id
		WHERE md.depends_on_id = $1 AND m.tenant_id = $2 AND m.deleted_at IS NULL
		ORDER BY m.name
	`)
}

func (s *Service) listRelated(ctx context.Context, tenantID, monitorID uuid.UUID, query string) ([]models.DependencyMonitor, error) {
	rows, err := dbtx.Of(ctx, s.db).QueryContext(ctx, query, monitorID, tenantID)
	if err != nil {
		return nil, fmt.Errorf("list dependencies: %w", err)
	}
	defer rows.Close()

	items := []models.DependencyMonitor{}
	for rows.Next() {
		var dm models.DependencyMonitor
		if err := rows.Scan(&dm.ID, &dm.Name, &dm.Type, &dm.CurrentState, &dm.LastStateChangeAt); err != nil {
			return nil, fmt.Errorf("scan dependency monitor: %w", err)
		}
		items = append(items, dm)
	}
	return items, rows.Err()
}

// graphAlertSuppressedPredicate is TRUE for an open alert whose notifications
// the alerter is withholding because an upstream dependency explains it. It
// wraps alertrouting.SuppressedByDependencyPredicate exactly as the alerts
// API does (alertDependencySuppressedPredicate in services/alerts), so the
// map's "silenced" marker and the alert list's suppression_reason agree;
// TestGetDependencyGraphMatchesAlertsAPI pins the pair. Aliases: a (alerts),
// m (monitors), te (tenants).
var graphAlertSuppressedByDependency = `(a.status IN ('active', 'acknowledged') AND COALESCE(` +
	alertrouting.SuppressedByDependencyPredicate("a", "m", "te") + `, FALSE))`

// graphAlertSuppressedByLocation mirrors the alerts API's location_offline
// reason. Only availability alerts are joined, so it is FALSE today (the
// fragment applies to mesh edges); it is kept so a reason the alerts API can
// report is never silently missing here.
var graphAlertSuppressedByLocation = `(a.status IN ('active', 'acknowledged') AND ` +
	alertrouting.SuppressedByOfflineLocationPredicate("a") + `)`

// graphNodesQuery is one row per monitor on the map, with its open
// availability alert (at most one: idx_alerts_one_open_per_monitor_kind).
// Maintenance comes from shared/maintenance like the monitors list, and the
// impact count is alertrouting.ImpactedMonitorsSubquery, the alerts API's
// impacted_count, which the partial index on alerts.root_cause_monitor_id
// keeps to an index probe per node.
var graphNodesQuery = `
	SELECT m.id, m.name, m.type, m.current_state, m.last_state_change_at,
		m.enabled, m.tags, m.dependency_suppression,
		` + alertrouting.DependencySuppressionEffectiveExpr("m", "te") + `,
		` + maintenance.InMaintenancePredicate("m") + `,
		` + maintenance.MaintenanceUntilExpr("m") + `,
		json_array_length(` + alertrouting.ImpactedMonitorsSubquery("m.id") + `),
		a.id, a.status, a.triggered_at,
		a.root_cause_monitor_id, rcm.name, a.root_cause_down_since,
		CASE WHEN ` + graphAlertSuppressedByDependency + ` THEN '` + alertrouting.SuppressionReasonDependency + `'
			WHEN ` + graphAlertSuppressedByLocation + ` THEN '` + alertrouting.SuppressionReasonLocationOffline + `' END
	FROM monitors m
	JOIN tenants te ON te.id = m.tenant_id
	LEFT JOIN alerts a ON a.monitor_id = m.id AND a.tenant_id = m.tenant_id
		AND a.kind = 'availability' AND a.status IN ('active', 'acknowledged')
	LEFT JOIN monitors rcm ON rcm.id = a.root_cause_monitor_id
	WHERE m.tenant_id = $1 AND m.deleted_at IS NULL
	  AND EXISTS (
		SELECT 1 FROM monitor_dependencies md
		WHERE md.monitor_id = m.id OR md.depends_on_id = m.id)
	ORDER BY m.name
`

// GetDependencyGraph returns every monitor in the tenant that participates in
// at least one dependency edge, plus the directed edges (from depends on to)
// and the workspace's dependency suppression policy. Three queries whatever
// the graph's size: edges, nodes (with their open alert), tenant policy.
func (s *Service) GetDependencyGraph(ctx context.Context, tenantID uuid.UUID) (*models.DependencyGraph, error) {
	graph := &models.DependencyGraph{
		Nodes: []models.DependencyGraphNode{},
		Edges: []models.DependencyGraphEdge{},
	}

	if err := dbtx.Of(ctx, s.db).QueryRowContext(ctx, `
		SELECT dependency_suppression_enabled, dependency_suppression_grace_seconds
		FROM tenants WHERE id = $1
	`, tenantID).Scan(&graph.DependencySuppression.Enabled, &graph.DependencySuppression.GraceSeconds); err != nil &&
		!errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("load dependency suppression policy: %w", err)
	}

	edgeRows, err := dbtx.Of(ctx, s.db).QueryContext(ctx, `
		SELECT md.monitor_id, md.depends_on_id
		FROM monitor_dependencies md
		JOIN monitors src ON src.id = md.monitor_id
			AND src.tenant_id = $1 AND src.deleted_at IS NULL
		JOIN monitors dst ON dst.id = md.depends_on_id
			AND dst.tenant_id = $1 AND dst.deleted_at IS NULL
		ORDER BY md.created_at
	`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("list dependency edges: %w", err)
	}
	defer edgeRows.Close()

	for edgeRows.Next() {
		var edge models.DependencyGraphEdge
		if err := edgeRows.Scan(&edge.From, &edge.To); err != nil {
			return nil, fmt.Errorf("scan dependency edge: %w", err)
		}
		graph.Edges = append(graph.Edges, edge)
	}
	if err := edgeRows.Err(); err != nil {
		return nil, err
	}

	nodeRows, err := dbtx.Of(ctx, s.db).QueryContext(ctx, graphNodesQuery, tenantID)
	if err != nil {
		return nil, fmt.Errorf("list dependency nodes: %w", err)
	}
	defer nodeRows.Close()

	for nodeRows.Next() {
		var (
			n                 models.DependencyGraphNode
			tags              []string
			alertID           uuid.NullUUID
			alertStatus       sql.NullString
			alertTriggeredAt  sql.NullTime
			rootCauseID       uuid.NullUUID
			rootCauseName     sql.NullString
			rootCauseSince    sql.NullTime
			suppressionReason sql.NullString
		)
		if err := nodeRows.Scan(&n.ID, &n.Name, &n.Type, &n.CurrentState, &n.LastStateChangeAt,
			&n.Enabled, pq.Array(&tags), &n.DependencySuppression, &n.DependencySuppressionEffective,
			&n.InMaintenance, &n.MaintenanceUntil, &n.ImpactedCount,
			&alertID, &alertStatus, &alertTriggeredAt,
			&rootCauseID, &rootCauseName, &rootCauseSince, &suppressionReason); err != nil {
			return nil, fmt.Errorf("scan dependency node: %w", err)
		}
		n.Tags = tags
		if n.Tags == nil {
			n.Tags = []string{}
		}
		if alertID.Valid {
			a := &models.DependencyGraphAlert{
				ID:          alertID.UUID,
				Status:      alertStatus.String,
				TriggeredAt: alertTriggeredAt.Time,
				Suppressed:  suppressionReason.Valid,
			}
			if suppressionReason.Valid {
				reason := suppressionReason.String
				a.SuppressionReason = &reason
			}
			if rootCauseID.Valid {
				id := rootCauseID.UUID
				a.RootCauseMonitorID = &id
			}
			if rootCauseName.Valid {
				name := rootCauseName.String
				a.RootCauseMonitorName = &name
			}
			if rootCauseSince.Valid {
				since := rootCauseSince.Time
				a.RootCauseDownSince = &since
			}
			n.Alert = a
		}
		graph.Nodes = append(graph.Nodes, n)
	}
	return graph, nodeRows.Err()
}

// GetDependsOnIDs returns the raw upstream IDs for a monitor, for read
// enrichment of the Monitor model (mirrors monitors repo GetMemberIDs).
func (s *Service) GetDependsOnIDs(ctx context.Context, monitorID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := dbtx.Of(ctx, s.db).QueryContext(ctx, `
		SELECT md.depends_on_id
		FROM monitor_dependencies md
		JOIN monitors m ON m.id = md.depends_on_id
		WHERE md.monitor_id = $1 AND m.deleted_at IS NULL
		ORDER BY md.created_at
	`, monitorID)
	if err != nil {
		return nil, fmt.Errorf("get depends-on IDs: %w", err)
	}
	defer rows.Close()

	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan depends-on ID: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
