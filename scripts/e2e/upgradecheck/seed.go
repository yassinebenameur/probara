package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
)

const (
	adminUser      = "e2e-admin"
	adminPassword  = "E2e-upgrade-password-0123"
	editorUser     = "e2e-editor"
	editorPassword = "E2e-editor-password-0123"

	// An hourly interval keeps the newest seeded result fresh (three
	// intervals, S-F1) through the test, so a state that changes after the
	// upgrade is a defect and not the absence watchdog doing its job.
	intervalSeconds = 3600
)

type object = map[string]any

// seeder writes one installation through the previous release's own API; only
// what an API cannot create (the past) goes in as SQL, see history.
type seeder struct {
	api *client
	db  *sql.DB
	m   *manifest
}

func seed(ctx context.Context, api *client, db *sql.DB, release string) (*manifest, error) {
	marker := make([]byte, 6)
	if _, err := rand.Read(marker); err != nil {
		return nil, err
	}
	s := &seeder{api: api, db: db, m: &manifest{
		Release: release, AdminUser: adminUser, AdminPassword: adminPassword, EditorUser: editorUser,
		Monitors: map[string][]string{}, SecretMarker: hex.EncodeToString(marker), SeededAt: time.Now().UTC(),
	}}
	return s.m, s.run(ctx)
}

func (s *seeder) run(ctx context.Context) error {
	m := s.m
	adminID, err := s.api.create(ctx, "/api/v1/users/bootstrap/first", object{"username": adminUser, "password": adminPassword})
	if err != nil {
		return err
	}
	if err := s.api.login(ctx, adminUser, adminPassword); err != nil {
		return err
	}

	m.WorkspaceID, err = s.api.create(ctx, "/api/v1/tenants", object{"name": "E2E Upgrade"})
	if hasStatus(err, http.StatusNotFound, http.StatusMethodNotAllowed) {
		// Before 2.2.0 the API had no workspace management: operators
		// inserted the row, and so does this.
		err = s.db.QueryRowContext(ctx, `INSERT INTO tenants (name) VALUES ('E2E Upgrade') RETURNING id`).Scan(&m.WorkspaceID)
	}
	if err != nil {
		return err
	}
	editorID, err := s.api.create(ctx, "/api/v1/users", object{
		"username": editorUser, "email": "editor@e2e.example", "password": editorPassword,
		"memberships": []object{{"tenant_id": m.WorkspaceID, "role": "editor"}},
	})
	if err != nil {
		return err
	}

	// A loopback URL: the egress guard refuses it before anything is dialed,
	// so the alerter's delivery attempt never leaves the machine.
	hook, hmac := "https://127.0.0.1:9/hook/"+m.SecretMarker, "hmac-"+m.SecretMarker
	m.ChannelID, err = s.api.create(ctx, inWorkspace("/api/v1/alert-channels", m.WorkspaceID), object{
		"name": "E2E webhook", "type": "generic_webhook", "config": object{"url": hook, "hmac_secret": hmac},
	})
	if err != nil {
		return err
	}
	s.secret("alert_channels", m.ChannelID, hook, "url")
	s.secret("alert_channels", m.ChannelID, hmac, "hmac_secret")
	routed := object{"notification_mode": "custom", "notification_channels": []object{{"channel_id": m.ChannelID, "delay_seconds": 0}}}

	tcp, err := s.monitor(ctx, m.WorkspaceID, "E2E TCP", "tcp", object{"host": "tcp.e2e.example", "port": 443},
		object{"tags": []string{"e2e", "network"}})
	if err != nil {
		return err
	}
	web, err := s.monitor(ctx, m.WorkspaceID, "E2E HTTP", "http", object{
		"url": "https://web.e2e.example/health", "method": "GET", "expected_status": 200, "headers": object{"X-E2E": "upgrade"},
	}, object{"tags": []string{"e2e", "web"}, "depends_on_ids": []string{tcp}}, routed)
	if err != nil {
		return err
	}
	dns, err := s.monitor(ctx, m.WorkspaceID, "E2E DNS", "dns", object{"host": "e2e.example", "record_type": "A"})
	if err != nil {
		return err
	}
	postgresPassword, redisPassword, token := "pg-"+m.SecretMarker, "redis-"+m.SecretMarker, "Bearer ws-"+m.SecretMarker
	postgres, err := s.monitor(ctx, m.WorkspaceID, "E2E Postgres", "postgres", object{
		"host": "db.e2e.example", "port": 5432, "username": "probe", "database": "app", "ssl_mode": "disable", "password": postgresPassword,
	}, routed)
	if err != nil {
		return err
	}
	s.secret("monitors", postgres, postgresPassword, "password")
	redis, err := s.monitor(ctx, m.WorkspaceID, "E2E Redis", "redis", object{"host": "cache.e2e.example", "port": 6379, "password": redisPassword})
	if err != nil {
		return err
	}
	s.secret("monitors", redis, redisPassword, "password")
	websocket, err := s.monitor(ctx, m.WorkspaceID, "E2E WebSocket", "websocket", object{
		"url": "wss://ws.e2e.example/socket", "headers": object{"Authorization": token},
	})
	if err != nil {
		return err
	}
	s.secret("monitors", websocket, token, "headers", "Authorization")
	m.ActiveMonitors = append(m.ActiveMonitors, m.Monitors[m.WorkspaceID]...)
	group, err := s.monitor(ctx, m.WorkspaceID, "E2E Group", "group", object{"monitor_ids": []string{web, tcp, dns}},
		object{"member_alert_rollup": "group"})
	if err != nil {
		return err
	}
	ping, err := s.monitor(ctx, defaultWorkspaceID, "E2E Default ping", "ping", object{"host": "ping.e2e.example"})
	if err != nil {
		return err
	}
	m.ActiveMonitors = append(m.ActiveMonitors, ping)

	resolved, err := s.history(ctx, tcp, postgres, group, []string{web, dns, redis, websocket})
	if err != nil {
		return fmt.Errorf("history: %w", err)
	}

	m.PageSlug, m.PageTexts = "e2e-upgrade", []string{"E2E Upgrade Status", "Core services", "Public website", "E2E Postgres"}
	page, err := s.api.create(ctx, inWorkspace("/api/v1/status-pages", m.WorkspaceID), object{
		"slug": m.PageSlug, "title": "E2E Upgrade Status", "description": "Seeded by the upgrade test",
		"sections": []object{
			{"title": "Core services", "monitors": []object{{"monitor_id": web, "display_name": "Public website"}, {"monitor_id": postgres, "position": 1}}},
			{"title": "Everything", "position": 1, "monitors": []object{{"monitor_id": group}}},
		},
	})
	if err != nil {
		return err
	}
	sla, err := s.api.create(ctx, inWorkspace("/api/v1/slas", m.WorkspaceID), object{
		"name": "E2E SLA", "description": "Seeded by the upgrade test", "target_pct": 99.5,
		"aggregation": "serial", "period": "weekly", "timezone": "UTC", "monitor_ids": []string{tcp, web},
	})
	if err != nil {
		return err
	}
	year, week := lastWeek(m.SeededAt).ISOWeek()
	period := fmt.Sprintf("%04d-W%02d", year, week)
	report, err := s.api.create(ctx, inWorkspace("/api/v1/slas/"+sla+"/reports", m.WorkspaceID), object{"period": period})
	if err != nil {
		return err
	}

	// The upgraded scheduler dispatches the seeded monitors at once, which
	// moves these two; verify checks that they did move.
	dispatched := []string{"next_run_at", "updated_at"}
	signedIn := []string{"last_login_at", "updated_at"}
	reads := []snapshot{
		{Name: "workspaces", Path: "/api/v1/tenants"},
		// verify's own sign-ins touch both rows.
		{Name: "admin user", Path: "/api/v1/users/" + adminID, Ignore: signedIn},
		{Name: "editor user", Path: "/api/v1/users/" + editorID, Ignore: signedIn},
	}
	scoped := func(name, path string, ignore ...string) {
		reads = append(reads, snapshot{Name: name, Path: inWorkspace(path, m.WorkspaceID), Ignore: ignore})
	}
	// Its delivery health, which the refused delivery of verify's alerted
	// changes.
	scoped("alert channel", "/api/v1/alert-channels/"+m.ChannelID, "failing", "last_failed_at")
	for _, id := range m.Monitors[m.WorkspaceID] {
		scoped("monitor "+id, "/api/v1/monitors/"+id, dispatched...)
	}
	reads = append(reads, snapshot{Name: "default workspace monitor", Path: inWorkspace("/api/v1/monitors/"+ping, defaultWorkspaceID), Ignore: dispatched})
	scoped("group members", "/api/v1/monitors/"+group+"/members", dispatched...)
	scoped("dependencies of E2E HTTP", "/api/v1/monitors/"+web+"/dependencies")
	scoped("dependents of E2E TCP", "/api/v1/monitors/"+tcp+"/dependents")
	scoped("check results of E2E HTTP", "/api/v1/monitors/"+web+"/results?limit=50")
	scoped("check results of E2E Postgres", "/api/v1/monitors/"+postgres+"/results?limit=50")
	scoped("open alert", "/api/v1/alerts/"+m.DownAlertID)
	scoped("resolved alert", "/api/v1/alerts/"+resolved)
	scoped("status page", "/api/v1/status-pages/"+page)
	scoped("sla", "/api/v1/slas/"+sla)
	scoped("issued reports of the sla", "/api/v1/slas/"+sla+"/reports")
	scoped("issued sla report", "/api/v1/sla-reports/"+report)
	// Computed again from the seeded state intervals, not a stored copy.
	scoped("sla report computed from the timeline", "/api/v1/slas/"+sla+"/report?period="+period, "generated_at")
	for _, read := range reads {
		if read.Body, err = s.api.get(ctx, read.Path); err != nil {
			return err
		}
		m.Snapshots = append(m.Snapshots, read)
	}
	if m.Intervals, err = loadIntervals(ctx, s.db); err != nil {
		return err
	}
	m.CheckCounts, err = queryCounts(ctx, s.db, `
		SELECT monitor_id, COUNT(*), COUNT(*) FILTER (WHERE status = 'success') FROM check_results GROUP BY 1 ORDER BY 1`)
	return err
}

func (s *seeder) secret(table, id, plaintext string, path ...string) {
	s.m.Secrets = append(s.m.Secrets, secretRef{Table: table, ID: id, Path: path, Plaintext: plaintext})
}

func (s *seeder) monitor(ctx context.Context, workspace, name, kind string, config object, extra ...object) (string, error) {
	body := object{"name": name, "type": kind, "config": config, "interval_seconds": intervalSeconds, "timeout_seconds": 10}
	for _, fields := range extra {
		for key, value := range fields {
			body[key] = value
		}
	}
	id, err := s.api.create(ctx, inWorkspace("/api/v1/monitors", workspace), body)
	if err == nil {
		s.m.Monitors[workspace] = append(s.m.Monitors[workspace], id)
	}
	return id, err
}

// lastWeek is the start (Monday 00:00 UTC) of the last complete ISO week.
func lastWeek(now time.Time) time.Time {
	day := now.UTC().Truncate(24 * time.Hour)
	return day.AddDate(0, 0, -(int(day.Weekday())+6)%7-7)
}

// history writes what only time produces, the way the results ingest and
// the alerter of these releases leave it: check rows with their rollup marks,
// the state timeline, the matching state on the monitors and the group, and
// one resolved and one open alert.
// tcp had a two-hour outage in the last complete week; postgres is down now.
// It returns the resolved alert's id.
func (s *seeder) history(ctx context.Context, tcp, postgres, group string, healthy []string) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	exec := func(query string, args ...any) {
		if err == nil {
			_, err = tx.ExecContext(ctx, query, args...)
		}
	}

	now := s.m.SeededAt.Truncate(time.Second)
	begin := now.AddDate(0, 0, -17)
	outage := lastWeek(now).Add(51 * time.Hour)
	recovered := outage.Add(2 * time.Hour)
	failing := now.Add(-150 * time.Minute)

	check := func(monitor string, at time.Time, ok bool, message string) {
		status, code, detail := "success", any(nil), any(nil)
		if !ok {
			status, detail = "failure", message
		} else if monitor == healthy[0] {
			code = 200
		}
		exec(`INSERT INTO check_results (monitor_id, tenant_id, job_id, status, http_status, latency_ms, error_message, created_at, started_at, completed_at, ingested_at)
			VALUES ($1, $2, $3, $4, $5, 42, $6, $7, $7, $7, $7)`, monitor, s.m.WorkspaceID, uuid.New(), status, code, detail, at)
		exec(`INSERT INTO rollup_dirty (monitor_id, bucket_hour) VALUES ($1, date_trunc('hour', $2::timestamptz)) ON CONFLICT DO NOTHING`, monitor, at)
	}
	span := func(monitor, state string, from time.Time, to any) {
		exec(`INSERT INTO monitor_state_intervals (tenant_id, monitor_id, state, reason, started_at, ended_at) VALUES ($1, $2, $3, 'result', $4, $5)`,
			s.m.WorkspaceID, monitor, state, from, to)
	}

	for _, monitor := range append([]string{tcp, postgres}, healthy...) {
		// The API may have opened a timeline at creation; the history below
		// starts earlier.
		exec(`DELETE FROM monitor_state_intervals WHERE monitor_id = $1`, monitor)
		for hour := 0; hour < 48; hour++ {
			at := now.Add(-5*time.Minute - time.Duration(hour)*time.Hour)
			check(monitor, at, monitor != postgres || at.Before(failing), "dial tcp: connection refused")
		}
		state, since, failures := "up", begin, 0
		switch monitor {
		case tcp:
			since = recovered
			for at := outage; at.Before(recovered); at = at.Add(30 * time.Minute) {
				check(monitor, at, false, "dial tcp: i/o timeout")
			}
			span(monitor, "up", begin, outage)
			span(monitor, "down", outage, recovered)
		case postgres:
			state, since, failures = "down", failing, 3
			span(monitor, "up", begin, failing)
		}
		span(monitor, state, since, nil)
		exec(`UPDATE monitors SET created_at = $2, current_state = $3, consecutive_failures = $4, last_state_change_at = $5,
			last_result_at = $6, last_result_started_at = $6 WHERE id = $1`, monitor, begin, state, failures, since, now.Add(-5*time.Minute))
	}

	exec(`UPDATE monitors SET current_state = 'up', last_state_change_at = $2 WHERE id = $1`, group, begin)

	resolved := uuid.NewString()
	s.m.DownAlertID = uuid.NewString()
	alert := `INSERT INTO alerts (id, tenant_id, monitor_id, status, triggered_at, resolved_at, failure_count, last_error) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`
	exec(alert, resolved, s.m.WorkspaceID, tcp, "resolved", outage, recovered, 2, "dial tcp: i/o timeout")
	exec(alert, s.m.DownAlertID, s.m.WorkspaceID, postgres, "active", failing, nil, 3, "dial tcp: connection refused")
	if err != nil {
		return "", err
	}
	return resolved, tx.Commit()
}
