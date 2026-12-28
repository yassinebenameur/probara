// Command upgradecheck is the data half of the upgrade test
// (scripts/e2e/upgrade-test.sh). `seed` fills an installation of a previous
// release and writes a manifest of what that release's API answered; `verify`
// reads the same objects back from the upgraded installation and compares.
//
// PROBARA_SECRETS_KEY must be the platform key both releases run with.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	_ "github.com/lib/pq"
)

const defaultWorkspaceID = "00000000-0000-0000-0000-000000000001"

// manifest is everything verify needs to know about the seeded installation.
type manifest struct {
	Release       string `json:"release"`
	AdminUser     string `json:"admin_user"`
	AdminPassword string `json:"admin_password"`
	EditorUser    string `json:"editor_user"`
	WorkspaceID   string `json:"workspace_id"`
	// Monitors lists every live monitor per workspace.
	Monitors map[string][]string `json:"monitors"`
	// ActiveMonitors are due when the upgraded scheduler starts.
	ActiveMonitors []string `json:"active_monitors"`
	DownAlertID    string   `json:"down_alert_id"`
	ChannelID      string   `json:"channel_id"`
	PageSlug       string   `json:"page_slug"`
	PageTexts      []string `json:"page_texts"`
	// SecretMarker is part of every seeded secret, so one search finds a leak.
	SecretMarker string       `json:"secret_marker"`
	Secrets      []secretRef  `json:"secrets"`
	Intervals    []interval   `json:"intervals"`
	CheckCounts  []checkCount `json:"check_counts"`
	Snapshots    []snapshot   `json:"snapshots"`
	SeededAt     time.Time    `json:"seeded_at"`
}

// secretRef locates one stored secret: Path is the key path inside the config
// column of table (monitors or alert_channels).
type secretRef struct {
	Table     string   `json:"table"`
	ID        string   `json:"id"`
	Path      []string `json:"path"`
	Plaintext string   `json:"plaintext"`
}

// interval is one monitor_state_intervals row; times are RFC 3339 in UTC.
type interval struct {
	MonitorID string `json:"monitor_id"`
	State     string `json:"state"`
	StartedAt string `json:"started_at"`
	EndedAt   string `json:"ended_at"`
}

type checkCount struct {
	MonitorID string `json:"monitor_id"`
	Total     int    `json:"total"`
	Success   int    `json:"success"`
}

// snapshot is one GET answer of the previous release. Ignore names the fields
// (at any depth) that legitimately move once the new services run.
type snapshot struct {
	Name   string   `json:"name"`
	Path   string   `json:"path"`
	Ignore []string `json:"ignore,omitempty"`
	Body   any      `json:"body"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "upgradecheck:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: upgradecheck seed|verify [flags]")
	}
	flags := flag.NewFlagSet(args[0], flag.ExitOnError)
	api := flags.String("api", "", "API base URL")
	postgres := flags.String("postgres", "", "Postgres URL")
	path := flags.String("manifest", "", "manifest file")
	release := flags.String("release", "", "seed: the release being seeded")
	statusPage := flags.String("status-page", "", "verify: status-page base URL")
	migrations := flags.String("migrations", "shared/db/migrations", "verify: migrations directory")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	db, err := sql.Open("postgres", *postgres)
	if err != nil {
		return err
	}
	defer db.Close()

	switch args[0] {
	case "seed":
		m, err := seed(ctx, newClient(*api), db, *release)
		if err != nil {
			return fmt.Errorf("seeding %s: %w", *release, err)
		}
		raw, err := json.MarshalIndent(m, "", " ")
		if err != nil {
			return err
		}
		return os.WriteFile(*path, raw, 0o600)
	case "verify":
		raw, err := os.ReadFile(*path)
		if err != nil {
			return err
		}
		var m manifest
		if err := json.Unmarshal(raw, &m); err != nil {
			return err
		}
		return verify(ctx, newClient(*api), db, &m, *statusPage, *migrations)
	}
	return fmt.Errorf("unknown command %q", args[0])
}
