package models

import (
	"time"

	"github.com/google/uuid"
)

// DependencyMonitor is a lightweight monitor reference returned by the
// dependency endpoints (upstream/downstream lists and graph nodes).
type DependencyMonitor struct {
	ID                uuid.UUID   `json:"id"`
	Name              string      `json:"name"`
	Type              MonitorType `json:"type"`
	CurrentState      string      `json:"current_state"`
	LastStateChangeAt *time.Time  `json:"last_state_change_at,omitempty"`
}

// DependencyListResponse wraps an upstream or downstream dependency list.
type DependencyListResponse struct {
	Items []DependencyMonitor `json:"items"`
}

// DependencyGraphEdge is one directed dependency: From depends on To.
type DependencyGraphEdge struct {
	From uuid.UUID `json:"from"`
	To   uuid.UUID `json:"to"`
}

// DependencyGraphNode is one monitor on the dependency map: the
// DependencyMonitor fields plus what the map needs to show what is happening
// now. Every suppression and impact value is computed from the
// shared/alertrouting fragments the alerts API uses, so the map and the alert
// list cannot disagree about who is silenced.
type DependencyGraphNode struct {
	ID                uuid.UUID   `json:"id"`
	Name              string      `json:"name"`
	Type              MonitorType `json:"type"`
	CurrentState      string      `json:"current_state"`
	LastStateChangeAt *time.Time  `json:"last_state_change_at,omitempty"`
	// Enabled is false for a paused monitor.
	Enabled bool `json:"enabled"`
	// InMaintenance and MaintenanceUntil come from the same coverage the
	// monitors list reports (shared/maintenance).
	InMaintenance    bool       `json:"in_maintenance"`
	MaintenanceUntil *time.Time `json:"maintenance_until,omitempty"`
	Tags             []string   `json:"tags"`
	// DependencySuppression is the monitor's own setting: 'inherit' | 'on' |
	// 'off'. DependencySuppressionEffective is what applies to it once
	// 'inherit' resolves to the workspace setting.
	DependencySuppression          string `json:"dependency_suppression"`
	DependencySuppressionEffective bool   `json:"dependency_suppression_effective"`
	// ImpactedCount is how many open availability alerts name this monitor
	// as their root cause and are silenced by it: the alerts API's
	// impacted_count, reported even when this monitor has no open alert.
	ImpactedCount int `json:"impacted_count"`
	// Alert is the monitor's open availability alert, if any.
	Alert *DependencyGraphAlert `json:"alert,omitempty"`
}

// DependencyGraphAlert is the open availability alert of a dependency-map
// node.
type DependencyGraphAlert struct {
	ID          uuid.UUID `json:"id"`
	Status      string    `json:"status"` // active | acknowledged
	TriggeredAt time.Time `json:"triggered_at"`
	// Suppressed is true while the alerter withholds this alert's
	// notifications; SuppressionReason says why ('dependency' |
	// 'location_offline'), as on the alerts API.
	Suppressed           bool       `json:"suppressed"`
	SuppressionReason    *string    `json:"suppression_reason,omitempty"`
	RootCauseMonitorID   *uuid.UUID `json:"root_cause_monitor_id,omitempty"`
	RootCauseMonitorName *string    `json:"root_cause_monitor_name,omitempty"`
	RootCauseDownSince   *time.Time `json:"root_cause_down_since,omitempty"`
}

// DependencyGraphSuppression is the workspace's dependency suppression
// policy, so a client can explain why an alert is or is not silenced.
type DependencyGraphSuppression struct {
	Enabled      bool `json:"enabled"`
	GraceSeconds int  `json:"grace_seconds"`
}

// DependencyGraph is the tenant-wide dependency graph: every monitor that
// participates in at least one dependency edge, plus the edges.
type DependencyGraph struct {
	Nodes                 []DependencyGraphNode      `json:"nodes"`
	Edges                 []DependencyGraphEdge      `json:"edges"`
	DependencySuppression DependencyGraphSuppression `json:"dependency_suppression"`
}
