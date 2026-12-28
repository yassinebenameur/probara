package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yassinebenameur/probara/shared/secrets"
)

// waitLimit bounds each wait for a background job of the new services.
const waitLimit = 60 * time.Second

type verifier struct {
	api    *client
	db     *sql.DB
	m      *manifest
	failed int
	// answers collects every API answer for the secret-leak search.
	answers []string
}

func verify(ctx context.Context, api *client, db *sql.DB, m *manifest, statusPage, migrations string) error {
	v := &verifier{api: api, db: db, m: m}
	v.check("schema is at the newest migration and clean", v.schema(ctx, migrations))
	if err := api.login(ctx, m.AdminUser, m.AdminPassword); err != nil {
		v.check("sign in as the administrator "+m.Release+" created", err)
		return fmt.Errorf("cannot sign in, nothing else was checked")
	}
	v.check("sign in as the editor "+m.Release+" created", newClient(api.base).login(ctx, m.EditorUser, editorPassword))

	// First the new services' background work on the old rows, so that the
	// comparisons below also cover whatever it did to them.
	v.check("scheduler dispatched every seeded monitor", v.dispatched(ctx))
	v.check("scheduler rolled up every seeded check result", v.rolledUp(ctx))
	v.check("alerter took up the open alert and could use its channel", v.alerted(ctx))

	for _, snapshot := range m.Snapshots {
		v.check("read back "+snapshot.Name, v.readBack(ctx, snapshot))
	}
	v.check("state intervals unchanged", v.intervals(ctx))
	workspaces := make([]string, 0, len(m.Monitors))
	for workspace := range m.Monitors {
		workspaces = append(workspaces, workspace)
	}
	sort.Strings(workspaces)
	for _, workspace := range workspaces {
		v.check("workspace "+workspace+" lists exactly its own monitors", v.monitorList(ctx, workspace, m.Monitors[workspace]))
	}
	v.check("stored secrets are encrypted and decrypt to the seeded values", v.storedSecrets(ctx))
	v.check("public status page renders", v.statusPage(ctx, statusPage))
	v.check(fmt.Sprintf("no secret in any of %d answers", len(v.answers)), v.leaks())

	if v.failed > 0 {
		return fmt.Errorf("upgrading from %s: %d checks failed", m.Release, v.failed)
	}
	return nil
}

func (v *verifier) check(name string, err error) {
	if err == nil {
		fmt.Println("ok   ", name)
		return
	}
	v.failed++
	fmt.Printf("FAIL  %s:\n      %s\n", name, strings.ReplaceAll(err.Error(), "\n", "\n      "))
}

// until polls cond until it returns nil, and reports its last error on timeout.
func until(ctx context.Context, cond func() error) error {
	deadline := time.Now().Add(waitLimit)
	for {
		err := cond()
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("not within %s: %w", waitLimit, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (v *verifier) schema(ctx context.Context, dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	newest, name := 0, regexp.MustCompile(`^(\d+)_.*\.up\.sql$`)
	for _, entry := range entries {
		if match := name.FindStringSubmatch(entry.Name()); match != nil {
			if n, err := strconv.Atoi(match[1]); err == nil && n > newest {
				newest = n
			}
		}
	}
	var version int
	var dirty bool
	if err := v.db.QueryRowContext(ctx, `SELECT version, dirty FROM schema_migrations`).Scan(&version, &dirty); err != nil {
		return err
	}
	if version != newest || dirty {
		return fmt.Errorf("schema version %d (dirty: %t), newest migration in %s is %d", version, dirty, dir, newest)
	}
	return nil
}

func (v *verifier) dispatched(ctx context.Context) error {
	return until(ctx, func() error {
		rows, err := v.db.QueryContext(ctx, `SELECT id FROM monitors WHERE next_run_at > $1 ORDER BY id`, v.m.SeededAt.Add(intervalSeconds/2*time.Second))
		if err != nil {
			return err
		}
		defer rows.Close()
		scheduled := map[string]bool{}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			scheduled[id] = true
		}
		for _, id := range v.m.ActiveMonitors {
			if !scheduled[id] {
				return fmt.Errorf("monitor %s was not dispatched", id)
			}
		}
		return rows.Err()
	})
}

func (v *verifier) rolledUp(ctx context.Context) error {
	return until(ctx, func() error {
		got, err := queryCounts(ctx, v.db, `SELECT monitor_id, SUM(total_checks), SUM(success_checks) FROM monitor_hourly_rollups GROUP BY 1 ORDER BY 1`)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(got, v.m.CheckCounts) {
			return fmt.Errorf("hourly rollups hold %v, the seeded results are %v", got, v.m.CheckCounts)
		}
		return nil
	})
}

// alerted waits for the alerter's delivery attempt. The seeded URL is on
// loopback, so the attempt must fail in the egress guard, which only happens
// once the stored URL has been decrypted and parsed.
func (v *verifier) alerted(ctx context.Context) error {
	return until(ctx, func() error {
		answer, err := v.api.raw(ctx, http.MethodGet, inWorkspace("/api/v1/alerts/"+v.m.DownAlertID+"/deliveries", v.m.WorkspaceID), nil)
		if err != nil {
			return err
		}
		v.answers = append(v.answers, string(answer))
		var log struct {
			Items []struct {
				ChannelID string `json:"channel_id"`
				Reason    string `json:"reason"`
			} `json:"items"`
		}
		if err := json.Unmarshal(answer, &log); err != nil {
			return err
		}
		for _, delivery := range log.Items {
			if delivery.ChannelID == v.m.ChannelID && delivery.Reason == "egress_blocked" {
				return nil
			}
		}
		return fmt.Errorf("no delivery stopped by the egress guard: %s", truncate(string(answer), 600))
	})
}

func (v *verifier) readBack(ctx context.Context, want snapshot) error {
	answer, err := v.api.raw(ctx, http.MethodGet, want.Path, nil)
	if err != nil {
		return err
	}
	v.answers = append(v.answers, string(answer))
	var got any
	if err := json.Unmarshal(answer, &got); err != nil {
		return err
	}
	ignore := map[string]bool{}
	for _, field := range want.Ignore {
		ignore[field] = true
	}
	if changes := diff("$", want.Body, got, ignore); len(changes) > 0 {
		return fmt.Errorf("GET %s differs from what %s returned:\n%s", want.Path, v.m.Release, strings.Join(changes, "\n"))
	}
	return nil
}

func (v *verifier) intervals(ctx context.Context) error {
	got, err := loadIntervals(ctx, v.db)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(got, v.m.Intervals) {
		return fmt.Errorf("were %+v\nnow  %+v", v.m.Intervals, got)
	}
	return nil
}

func (v *verifier) monitorList(ctx context.Context, workspace string, want []string) error {
	answer, err := v.api.raw(ctx, http.MethodGet, inWorkspace("/api/v1/monitors?page_size=100", workspace), nil)
	if err != nil {
		return err
	}
	v.answers = append(v.answers, string(answer))
	var list struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(answer, &list); err != nil {
		return err
	}
	got := make([]string, 0, len(list.Items))
	for _, item := range list.Items {
		got = append(got, item.ID)
	}
	want = append([]string(nil), want...)
	sort.Strings(got)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		return fmt.Errorf("lists %v, seeded %v", got, want)
	}
	return nil
}

func (v *verifier) storedSecrets(ctx context.Context) error {
	keys, err := secrets.NewEnvKeyProvider()
	if err != nil {
		return err
	}
	encryptor := secrets.NewAESGCMEncryptor(keys)
	for _, secret := range v.m.Secrets {
		where := fmt.Sprintf("%s %s %s", secret.Table, secret.ID, strings.Join(secret.Path, "."))
		var raw []byte
		if err := v.db.QueryRowContext(ctx, `SELECT config FROM `+secret.Table+` WHERE id = $1`, secret.ID).Scan(&raw); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
		for _, key := range secret.Path {
			fields, _ := value.(map[string]any)
			value = fields[key]
		}
		stored, _ := value.(string)
		if !secrets.LooksLikeEnvelope(stored) {
			return fmt.Errorf("%s: not an encrypted value", where)
		}
		plaintext, err := encryptor.Decrypt(stored)
		if err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
		if plaintext != secret.Plaintext {
			return fmt.Errorf("%s: decrypts to another value", where)
		}
	}
	return nil
}

func (v *verifier) statusPage(ctx context.Context, base string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/public/status/"+v.m.PageSlug, nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	v.answers = append(v.answers, string(body))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: HTTP %d", req.URL, resp.StatusCode)
	}
	for _, text := range v.m.PageTexts {
		if !strings.Contains(string(body), text) {
			return fmt.Errorf("GET %s: %q is not on the page", req.URL, text)
		}
	}
	return nil
}

func (v *verifier) leaks() error {
	for _, answer := range v.answers {
		if at := strings.Index(answer, v.m.SecretMarker); at >= 0 {
			return fmt.Errorf("a seeded secret appears in: %s", truncate(answer[max(0, at-120):], 200))
		}
	}
	return nil
}

func loadIntervals(ctx context.Context, db *sql.DB) ([]interval, error) {
	rows, err := db.QueryContext(ctx, `SELECT monitor_id, state, started_at, ended_at FROM monitor_state_intervals ORDER BY monitor_id, started_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []interval
	for rows.Next() {
		var row interval
		var started time.Time
		var ended sql.NullTime
		if err := rows.Scan(&row.MonitorID, &row.State, &started, &ended); err != nil {
			return nil, err
		}
		row.StartedAt = started.UTC().Format(time.RFC3339Nano)
		if ended.Valid {
			row.EndedAt = ended.Time.UTC().Format(time.RFC3339Nano)
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func queryCounts(ctx context.Context, db *sql.DB, query string) ([]checkCount, error) {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []checkCount
	for rows.Next() {
		var row checkCount
		if err := rows.Scan(&row.MonitorID, &row.Total, &row.Success); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
