//go:build !unit

package scheduler

import (
	"context"
	"sort"
	"testing"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/yassinebenameur/probara/shared/certinventory"
	"github.com/yassinebenameur/probara/shared/monitorstate"
	"github.com/yassinebenameur/probara/shared/testutil"
)

// The locations a monitor runs at are decided by attachMonitorLocations
// (dispatch) and, from shared/monitorstate.SelectedLocationJoinSQL, by the
// quorum input (LoadFreshLocationCounts) and the certificate inventory
// (certinventory.AssignedLocationsSQL). This pins the copies together.
func TestSelectedLocationsMatchDispatch(t *testing.T) {
	ctx := context.Background()
	dbClient, cleanup := testutil.SetupPostgresDB(ctx, t)
	t.Cleanup(cleanup)

	tenantID := testutil.InsertTenant(ctx, t, dbClient, "")
	location := func(name, state string) uuid.UUID {
		id := uuid.New()
		if _, err := dbClient.ExecContext(ctx, `
			INSERT INTO locations (id, tenant_id, name, slug, enabled, deleted_at)
			VALUES ($1, $2, $3, $3, $4 <> 'disabled', CASE WHEN $4 = 'deleted' THEN NOW() END)`,
			id, tenantID, name, state); err != nil {
			t.Fatalf("insert location %s: %v", name, err)
		}
		return id
	}
	east, west := location("east", "enabled"), location("west", "enabled")
	off, gone := location("off", "disabled"), location("gone", "deleted")

	cases := []struct {
		name     string
		selected []uuid.UUID
		want     []uuid.UUID // nil: the default fleet
	}{
		{"explicit locations", []uuid.UUID{east, west}, []uuid.UUID{east, west}},
		{"none selected", nil, nil},
		{"all selected disabled", []uuid.UUID{off}, nil},
		{"a deleted location", []uuid.UUID{east, gone}, []uuid.UUID{east}},
	}
	s := &Scheduler{db: dbClient}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			monitorID := testutil.InsertHTTPMonitor(ctx, t, dbClient, tenantID, tc.name)
			for _, l := range tc.selected {
				if _, err := dbClient.ExecContext(ctx,
					`INSERT INTO monitor_locations (monitor_id, location_id) VALUES ($1, $2)`, monitorID, l); err != nil {
					t.Fatalf("select location: %v", err)
				}
			}

			tx, err := dbClient.BeginTx(ctx, nil)
			if err != nil {
				t.Fatalf("begin: %v", err)
			}
			defer tx.Rollback()
			monitors := []Monitor{{ID: monitorID}}
			if err := s.attachMonitorLocations(ctx, tx, monitors); err != nil {
				t.Fatalf("attachMonitorLocations: %v", err)
			}
			dispatched := sortedIDs(monitors[0].LocationIDs)
			if want := sortedIDs(tc.want); !equalIDs(dispatched, want) {
				t.Fatalf("dispatch = %v, want %v", dispatched, want)
			}

			// The inventory's expression: the same locations, or the default
			// fleet exactly when dispatch publishes to it.
			var raw []string
			if err := dbClient.QueryRowContext(ctx,
				`SELECT `+certinventory.AssignedLocationsSQL("$1::uuid"), monitorID).Scan(pq.Array(&raw)); err != nil {
				t.Fatalf("AssignedLocationsSQL: %v", err)
			}
			var assigned []uuid.UUID
			for _, s := range raw {
				assigned = append(assigned, uuid.MustParse(s))
			}
			wantAssigned := dispatched
			if len(wantAssigned) == 0 {
				wantAssigned = []uuid.UUID{certinventory.DefaultFleet}
			}
			if got := sortedIDs(assigned); !equalIDs(got, wantAssigned) {
				t.Fatalf("AssignedLocationsSQL = %v, want %v", got, wantAssigned)
			}

			// The quorum input counts the same selected locations.
			fresh, err := monitorstate.LoadFreshLocationCounts(ctx, dbClient, monitorID, 60)
			if err != nil {
				t.Fatalf("LoadFreshLocationCounts: %v", err)
			}
			if fresh.Counts.Selected != len(dispatched) {
				t.Fatalf("quorum selected = %d, dispatch = %d", fresh.Counts.Selected, len(dispatched))
			}
		})
	}
}

func sortedIDs(ids []uuid.UUID) []uuid.UUID {
	out := append([]uuid.UUID(nil), ids...)
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}

func equalIDs(a, b []uuid.UUID) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
