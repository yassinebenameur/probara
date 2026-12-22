import type { MonitorType } from './monitor-configs';
import type { DependencySuppression, MonitorState } from './monitors';

// Dependency graph types
export interface DependencyMonitor {
  id: string;
  name: string;
  type: MonitorType;
  current_state: MonitorState;
  last_state_change_at?: string;
}

/** The open availability alert of a dependency-map node. */
export interface DependencyGraphAlert {
  id: string;
  status: 'active' | 'acknowledged';
  triggered_at: string;
  /** The alerter is withholding this alert's notifications (server-decided). */
  suppressed: boolean;
  suppression_reason?: 'dependency' | 'location_offline';
  root_cause_monitor_id?: string;
  root_cause_monitor_name?: string;
  root_cause_down_since?: string;
}

/**
 * A monitor on the dependency map. The live fields are optional: a monitor
 * placed on the canvas from the picker carries only the DependencyMonitor
 * fields until it is wired up and the next refresh returns it as a node.
 */
export interface DependencyGraphNode extends DependencyMonitor {
  /** false = paused. Absent counts as enabled. */
  enabled?: boolean;
  in_maintenance?: boolean;
  maintenance_until?: string;
  tags?: string[];
  /** The monitor's own setting. */
  dependency_suppression?: DependencySuppression;
  /** Whether suppression applies to it once 'inherit' resolves. */
  dependency_suppression_effective?: boolean;
  /** Open alerts this monitor silences as their root cause (the alerts API's impacted_count). */
  impacted_count?: number;
  alert?: DependencyGraphAlert;
}

export interface DependencyGraphEdge {
  from: string; // downstream monitor (depends on `to`)
  to: string; // upstream monitor
}

/** The workspace's dependency suppression policy. */
export interface DependencyGraphSuppression {
  enabled: boolean;
  grace_seconds: number;
}

export interface DependencyGraph {
  nodes: DependencyGraphNode[];
  edges: DependencyGraphEdge[];
  dependency_suppression?: DependencyGraphSuppression;
}
