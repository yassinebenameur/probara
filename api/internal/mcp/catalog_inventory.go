package mcp

import "net/http"

// inventoryTools read the certificate and domain inventory: what the
// workspace's monitors already observe, never a new probe.
func inventoryTools() []spec {
	paging := []param{
		{Name: "page", Type: "integer", Description: "1-based page number (default 1)."},
		{Name: "page_size", Type: "integer", Description: "Items per page, 1-200 (default 50)."},
	}
	return []spec{
		{
			Name:  "list_certificate_inventory",
			Title: "List certificate inventory",
			Description: "Every TLS certificate the workspace's monitors see right now, one entry per certificate " +
				"(identity: the leaf's SHA-256 fingerprint; fingerprint_derived means issuer + serial, from a worker " +
				"that predates fingerprints), soonest expiry first. expires_at and days_until_expiry are the chain's " +
				"earliest expiry, the one the tls_expiry alert uses (expiring_subject names an intermediate when it " +
				"expires first). Each entry lists the monitors and locations that see it, each monitor's " +
				"tls_min_days_valid, certificates_in_use (above 1: its locations see different certificates), and " +
				"changed_at plus the previous certificate when this one replaced another. summary counts the whole " +
				"inventory before filters. A certificate is in use while a location the monitor runs at last saw it, within " +
				"max(24 h, 3 monitor intervals). Rows appear as checks run; types that record certificates: those " +
				"whose results carry a tls snapshot (HTTPS, SIP over TLS, TLS-wrapped TCP, gRPC, WSS, PostgreSQL, " +
				"MySQL, MongoDB, RabbitMQ and more).",
			Method: http.MethodGet, Route: "/inventory/certificates",
			Query: append([]param{
				{Name: "expiring_within_days", Type: "integer", Description: "Only certificates with at most this many days left (expired ones included), 0-3650."},
				{Name: "changed_within_days", Type: "integer", Description: "Only certificates that replaced another on one of their monitors within this many days, 0-3650."},
				{Name: "q", Description: "Case-insensitive match on subject, issuer, DNS name, fingerprint or monitor name."},
				{Name: "monitor_id", Description: "Only the certificates this monitor sees (the response names it in monitor); 404 when it is not one of the workspace's monitors."},
			}, paging...),
		},
		{
			Name:  "get_monitor_certificate_history",
			Title: "Get monitor certificate history",
			Description: "Every certificate one monitor has seen, in use first (current: the latest sighting of a " +
				"location the monitor runs at, within max(24 h, 3 monitor intervals)), then by last sighting: when each was first and last seen, by which locations, and its " +
				"expiry. Each monitor keeps the certificates in use plus its most recent earlier ones, up to " +
				"history_cap.",
			Method: http.MethodGet, Route: "/inventory/certificates/{monitor_id}/history",
			PathDocs: map[string]string{"monitor_id": "Monitor ID."},
		},
		{
			Name:  "list_domain_inventory",
			Title: "List domain inventory",
			Description: "The registration each domain monitor last saw, soonest expiry first: registrar, " +
				"expires_at with days_until_expiry at read time, the monitor's min_days_valid (absent: 30), statuses, " +
				"and previous_expires_at/expiry_changed_at when the expiry moved (a renewal). An undetermined expiry " +
				"has no expires_at and says why in unknown_reason; registered false means a registry reported the " +
				"name as not registered.",
			Method: http.MethodGet, Route: "/inventory/domains",
			Query: paging,
		},
	}
}
