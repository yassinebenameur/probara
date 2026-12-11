// Certificate and domain inventory (mirrors Go shared/certinventory): what
// the workspace's monitors already observe, written by the results ingest.

/** A location that saw a certificate; the default fleet has a null id and no name. */
export interface InventoryLocation {
  id: string | null;
  name: string;
}

export interface InventoryMonitor {
  id: string;
  name: string;
  type: string;
  /** The monitor's current_state. */
  state: string;
  enabled: boolean;
}

/** The fields every certificate entry carries. */
export interface InventoryCertificateFields {
  /** Hex SHA-256 of the leaf, or `issuer-serial:…` when fingerprint_derived. */
  fingerprint: string;
  /** Recorded by a worker that predates fingerprints: identified by issuer + serial. */
  fingerprint_derived: boolean;
  subject: string;
  issuer: string;
  serial_number: string;
  dns_names: string[];
  not_before?: string;
  not_after?: string;
  chain_not_after?: string;
  chain_expiring_subject?: string;
  /** The expiry the tls_expiry alert acts on: the chain's earliest, else the leaf's. */
  expires_at?: string;
  /** Whose expiry expires_at is (an intermediate when it differs from subject). */
  expiring_subject?: string;
  /** Whole days left at read time, rounded down; negative once expired. */
  days_until_expiry?: number;
}

export interface PreviousCertificate {
  fingerprint: string;
  subject: string;
  issuer: string;
  not_after?: string;
}

/** One monitor that sees a certificate now. */
export interface CertificateUse {
  monitor: InventoryMonitor;
  tls_min_days_valid?: number;
  server_name?: string;
  locations: InventoryLocation[];
  /** Above 1: the monitor's locations see different certificates. */
  certificates_in_use: number;
  first_seen_at: string;
  last_seen_at: string;
  /** When this certificate replaced `previous` on this monitor. */
  changed_at?: string;
  previous?: PreviousCertificate;
}

export interface InventoryCertificate extends InventoryCertificateFields {
  first_seen_at: string;
  last_seen_at: string;
  /** The latest change among its monitors. */
  changed_at?: string;
  monitors: CertificateUse[];
  location_count: number;
}

export interface CertificateSummary {
  total: number;
  expired: number;
  expiring_soon: number;
  expiring_soon_days: number;
  changed_recently: number;
  changed_recently_days: number;
}

export interface CertificateInventoryPage {
  items: InventoryCertificate[];
  page: number;
  page_size: number;
  total: number;
  /** Counts over the whole inventory, before filters. */
  summary: CertificateSummary;
  /** The monitor_id filter's monitor, when one is set. */
  monitor?: InventoryMonitor;
}

export interface CertificateHistoryEntry extends InventoryCertificateFields {
  server_name?: string;
  first_seen_at: string;
  last_seen_at: string;
  /** In use: the latest sighting of a location the monitor runs at, recently enough. */
  current: boolean;
  locations: InventoryLocation[];
}

export interface CertificateHistory {
  monitor: InventoryMonitor;
  tls_min_days_valid?: number;
  /** How many certificates per monitor are kept. */
  history_cap: number;
  items: CertificateHistoryEntry[];
}

export interface DomainRegistration {
  monitor: InventoryMonitor;
  min_days_valid?: number;
  domain: string;
  registrar?: string;
  expires_at?: string;
  days_until_expiry?: number;
  registered_at?: string;
  /** False: a registry reported the name as not registered. */
  registered?: boolean;
  statuses: string[];
  source?: string;
  unknown_reason?: string;
  renewal_grace?: boolean;
  on_hold?: boolean;
  no_expiry_published?: boolean;
  /** The expiry before it last moved (a renewal), and when it moved. */
  previous_expires_at?: string;
  expiry_changed_at?: string;
  last_seen_at: string;
}

export interface DomainInventoryPage {
  items: DomainRegistration[];
  page: number;
  page_size: number;
  total: number;
}
