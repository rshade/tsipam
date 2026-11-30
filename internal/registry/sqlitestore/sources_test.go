package sqlitestore_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rshade/tsipam/internal/registry"
)

// versionTwo writes a database the way schema version 2 left it, with a tenant,
// a space, a mapping, and an event inside the space.
func versionTwo(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tsipam.db")
	db := rawDB(t, path)
	for _, name := range []string{"0001_init.sql", "0002_address_spaces.sql"} {
		script, err := os.ReadFile(filepath.Join("migrations", name))
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, db, string(script))
	}
	mustExec(t, db, "PRAGMA application_id = 1414744400; PRAGMA user_version = 2")
	mustExec(t, db, "INSERT INTO tailnets (id, key, created_at) VALUES (1, ?, '2026-01-01T00:00:00Z')", tailnet)
	mustExec(t, db, "INSERT INTO site_ids (tailnet_id, site_id, site) VALUES (1, 3, 'Boston')")
	mustExec(t, db, "INSERT INTO tenants (tailnet_id, name, owner) VALUES (1, 'acme', 'netops')")
	mustExec(t, db, "INSERT INTO address_spaces (tailnet_id, tenant, name) VALUES (1, 'acme', 'corp')")
	mustExec(t, db, `INSERT INTO space_sites (tailnet_id, site_id, tenant, space, site)
		VALUES (1, 3, 'acme', 'corp', 'Boston')`)
	mustExec(t, db, `INSERT INTO events (tailnet_id, at, action, kind, key, after_value, tenant, space)
		VALUES (1, '2026-01-02T03:04:05Z', 'map', 'site_mapping', '3', '{"target":"Boston"}', 'acme', 'corp')`)
	return path
}

func TestUpgradeFromVersionTwoKeepsSpacesAndHistory(t *testing.T) {
	t.Parallel()
	path := versionTwo(t)
	store := open(t, path)
	if err := store.View(t.Context(), tailnet, registry.TxOptions{}, func(snap registry.Snapshot) error {
		tenant, _, err := snap.Tenant("acme")
		space, exists := tenant.Spaces["corp"]
		if !exists || space.Sites["3"] != "Boston" || len(space.Sources) != 0 {
			t.Errorf("acme = %+v, want corp mapping 3 with no source", tenant)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	events, err := registry.NewLedger(store, nil).History(t.Context(), tailnet, registry.HistoryFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	want := registry.Event{
		At: "2026-01-02T03:04:05Z", Action: registry.ActionMap, Kind: registry.MapSiteMappings, Key: "3",
		Tenant: "acme", Space: "corp", After: &registry.EventValue{Target: "Boston"},
	}
	if len(events) != 1 || !reflect.DeepEqual(events[0], want) {
		t.Errorf("history = %+v, want %+v", events, want)
	}
	db := rawDB(t, path)
	for _, statement := range []string{"UPDATE events SET key = 'x'", "DELETE FROM events"} {
		if _, err = db.ExecContext(t.Context(), statement); err == nil {
			t.Errorf("%s was accepted on the upgraded history", statement)
		}
	}
}

func TestDatabaseRefusesOutOfBandSources(t *testing.T) {
	t.Parallel()
	path := spaced(t, upgraded(t))
	db := rawDB(t, path)
	const insert = `INSERT INTO space_sources (tailnet_id, tenant, space, name, type, settings) VALUES (1, ?, ?, ?, 'aws-vpc', ?)`
	mustExec(t, db, insert, "acme", "corp", "use1", `{"region":"us-east-1"}`)
	for _, refused := range []struct {
		name  string
		query string
		args  []any
	}{
		{"the tailnet space", insert, []any{"default", "tailnet", "use1", `{}`}},
		{"an absent space", insert, []any{"acme", "absent", "use1", `{}`}},
		{"a case variant", insert, []any{"acme", "corp", "USE1", `{}`}},
		{"a bad name", insert, []any{"acme", "corp", "a/b", `{}`}},
		{"settings that are not an object", insert, []any{"acme", "corp", "use2", `["x"]`}},
		{"a space it would orphan", "DELETE FROM address_spaces WHERE tenant = 'acme' AND name = 'corp'", nil},
	} {
		if _, err := db.ExecContext(t.Context(), refused.query, refused.args...); err == nil {
			t.Errorf("the database accepted %s", refused.name)
		}
	}
}

func TestSourcesSurviveARestartAndKeepTheirHistory(t *testing.T) {
	t.Parallel()
	path := spaced(t, upgraded(t))
	entry := registry.SourceEntry{Type: "aws-vpc", Settings: map[string]string{"region": "us-east-1"}}
	if err := open(t, path).Update(t.Context(), tailnet, registry.TxOptions{}, func(tx registry.Tx) error {
		return tx.PutSource(acmeCorp, "use1", entry)
	}); err != nil {
		t.Fatal(err)
	}
	store := open(t, path)
	if err := store.View(t.Context(), tailnet, registry.TxOptions{}, func(snap registry.Snapshot) error {
		tenant, _, err := snap.Tenant("acme")
		if got := tenant.Spaces["corp"].Sources["use1"]; !got.Equal(entry) {
			t.Errorf("source after a restart = %+v, want %+v", got, entry)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	identities := store.IdentityValues(t.Context(), tailnet, false)
	if !slices.Contains(identities.Sources, "use1") || !slices.Contains(identities.SettingValues, "us-east-1") {
		t.Errorf("identities = %+v, want the source and its setting value", identities)
	}
}

func TestInvalidStoredSourceStaysInItsTenant(t *testing.T) {
	t.Parallel()
	path := spaced(t, upgraded(t))
	mustExec(t, rawDB(t, path), `INSERT INTO space_sources (tailnet_id, tenant, space, name, type, settings)
		VALUES (1, 'acme', 'corp', 'use1', 'aws-vpc', '{"secret_access_key":"SECRETVALUE123"}')`)
	store := open(t, path)
	err := store.View(t.Context(), tailnet, registry.TxOptions{}, func(snap registry.Snapshot) error {
		_, _, tenantErr := snap.Tenant("acme")
		if tenantErr == nil {
			t.Error("a tenant with an invalid source was readable")
		} else if strings.Contains(tenantErr.Error(), "SECRETVALUE123") {
			t.Errorf("error %q contains a setting value", tenantErr)
		}
		_, _, otherErr := snap.Tenant("globex")
		return otherErr
	})
	if err != nil {
		t.Errorf("another tenant became unreadable: %v", err)
	}
}
