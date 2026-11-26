package sqlitestore_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rshade/tsipam/internal/registry"
)

//nolint:gochecknoglobals // immutable fixtures
var (
	acmeCorp   = registry.SpaceRef{Tenant: "acme", Name: "corp"}
	globexCorp = registry.SpaceRef{Tenant: "globex", Name: "corp"}
)

// versionOne returns a populated database as a version 1 tsipam left it.
func versionOne(t *testing.T) string {
	t.Helper()
	script, err := os.ReadFile(filepath.Join("migrations", "0001_init.sql"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "tsipam.db")
	db := rawDB(t, path)
	mustExec(t, db, string(script))
	mustExec(t, db, "PRAGMA application_id = 1414744400; PRAGMA user_version = 1")
	mustExec(t, db, "INSERT INTO tailnets (id, key, created_at) VALUES (1, ?, '2026-01-01T00:00:00Z')", tailnet)
	mustExec(t, db, `INSERT INTO site_ids (tailnet_id, site_id, site, owner)
		VALUES (1, 7, 'hq-vpc', 'alice@example.com')`)
	mustExec(t, db, `INSERT INTO subnet_pools (tailnet_id, cidr, family, range_start, range_end, site, ticket)
		VALUES (1, '10.20.0.0/16', 4, ?, ?, 'hq-vpc', 'OPS-1')`, address(t, "10.20.0.0"), address(t, "10.20.255.255"))
	mustExec(t, db, `INSERT INTO service_addresses (tailnet_id, address, service)
		VALUES (1, '100.100.100.8', 'svc:dashboard')`)
	mustExec(t, db, "INSERT INTO udp_ports (tailnet_id, site, port, device) VALUES (1, 'hq-vpc', 41642, 'hq-fw01')")
	for _, event := range []struct{ action, kind, key, site, before, after string }{
		{"reserve", "site_id", "7", "", "", `{"target":"hq-vpc","owner":"alice@example.com"}`},
		{"allocate", "subnet_pool", "10.20.0.0/16", "", "", `{"target":"hq-vpc","ticket":"OPS-1"}`},
		{"release", "service_address", "100.100.100.9", "", `{"target":"svc:old"}`, ""},
		{"import", "udp_port", "41642", "hq-vpc", "", `{"target":"hq-fw01"}`},
	} {
		mustExec(t, db, `INSERT INTO events
			(tailnet_id, at, action, kind, key, site, before_value, after_value, actor)
			VALUES (1, '2026-01-02T03:04:05Z', ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''),
				'user:carol@example.com')`,
			event.action, event.kind, event.key, event.site, event.before, event.after)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// upgraded returns a populated version 1 database after its upgrade.
func upgraded(t *testing.T) string {
	t.Helper()
	path := versionOne(t)
	if _, err := listSiteIDs(t, open(t, path)); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestUpgradeKeepsReservationsAndHistory(t *testing.T) {
	t.Parallel()
	path := versionOne(t)
	ledger := registry.NewLedger(open(t, path), nil)

	events, err := ledger.History(t.Context(), tailnet, registry.HistoryFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	const at, actor = "2026-01-02T03:04:05Z", "user:carol@example.com"
	want := []registry.Event{
		{
			At: at, Actor: actor, Action: registry.ActionImport, Kind: registry.MapUDPPorts,
			Key: "41642", Site: "hq-vpc", After: &registry.EventValue{Target: "hq-fw01"},
		},
		{
			At: at, Actor: actor, Action: registry.ActionRelease, Kind: registry.MapServiceAddresses,
			Key: "100.100.100.9", Before: &registry.EventValue{Target: "svc:old"},
		},
		{
			At: at, Actor: actor, Action: registry.ActionAllocate, Kind: registry.MapSubnetPools, Key: "10.20.0.0/16",
			After: &registry.EventValue{Target: "hq-vpc", Ticket: "OPS-1"},
		},
		{
			At: at, Actor: actor, Action: registry.ActionReserve, Kind: registry.MapSiteIDs, Key: "7",
			After: &registry.EventValue{Target: "hq-vpc", Owner: "alice@example.com"},
		},
	}
	if !reflect.DeepEqual(events, want) {
		t.Errorf("history = %+v, want %+v", events, want)
	}
	allocations, err := ledger.LoadForPlanning(t.Context(), tailnet)
	if err != nil {
		t.Fatal(err)
	}
	if allocations.SiteIDs["7"].Owner != "alice@example.com" ||
		allocations.SubnetPools["10.20.0.0/16"] != (registry.PoolEntry{Site: "hq-vpc", Ticket: "OPS-1"}) ||
		allocations.ServiceAddresses["100.100.100.8"].Service != "svc:dashboard" {
		t.Errorf("allocations = %+v", allocations)
	}
	ports, err := ledger.ListUDPPorts(t.Context(), tailnet, "")
	if err != nil || len(ports) != 1 {
		t.Errorf("ports = %+v, %v", ports, err)
	}
	reserveSiteID(t, open(t, path), "8")
	var latest int
	if err = rawDB(t, path).QueryRowContext(t.Context(), "SELECT max(id) FROM events").Scan(&latest); err != nil {
		t.Fatal(err)
	}
	if latest != len(want)+1 {
		t.Errorf("the next event has id %d, want %d", latest, len(want)+1)
	}
}

// The upgrade rebuilds events, which drops the triggers that protect it.
func TestUpgradedDatabaseHasTheSchemaOfANewOne(t *testing.T) {
	t.Parallel()
	objects := func(path string) []string {
		rows, err := rawDB(t, path).QueryContext(t.Context(),
			"SELECT type || ' ' || name || ' on ' || tbl_name FROM sqlite_schema ORDER BY 1")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var names []string
		for rows.Next() {
			var name string
			if err = rows.Scan(&name); err != nil {
				t.Fatal(err)
			}
			names = append(names, name)
		}
		if err = rows.Err(); err != nil {
			t.Fatal(err)
		}
		return names
	}
	old, fresh := objects(upgraded(t)), objects(seeded(t))
	if !slices.Equal(old, fresh) {
		t.Errorf("upgraded schema = %v, want %v", old, fresh)
	}
	for _, want := range []string{
		"trigger events_no_update on events", "trigger events_no_delete on events",
		"trigger events_no_replace on events", "index events_by_tailnet on events", "index events_by_key on events",
	} {
		if !slices.Contains(old, want) {
			t.Errorf("the upgraded schema lacks %q", want)
		}
	}
}

// spaced adds two tenants, with an equally named space each, to a database.
func spaced(t *testing.T, path string) string {
	t.Helper()
	store := open(t, path)
	err := store.Update(t.Context(), tailnet, registry.TxOptions{}, func(tx registry.Tx) error {
		return errors.Join(
			tx.PutTenant("acme", registry.ReservationMetadata{Owner: "tenant-owner@example.com"}),
			tx.PutTenant("globex", registry.ReservationMetadata{}),
			tx.PutAddressSpace(acmeCorp, registry.ReservationMetadata{Owner: "space-owner@example.com"}),
			tx.PutAddressSpace(globexCorp, registry.ReservationMetadata{}),
			tx.PutSiteMapping(acmeCorp, "7", "Boston"),
			tx.PutSubnetPool(acmeCorp, "10.1.0.0/16", registry.PoolEntry{
				Site: "Cambridge", Owner: "pool-owner@example.com",
			}),
		)
	})
	if err != nil {
		t.Fatal(err)
	}
	return path
}

const (
	insertSpacePool = `INSERT INTO space_pools
		(tailnet_id, tenant, space, cidr, family, range_start, range_end, site) VALUES (1, ?, ?, ?, 4, ?, ?, ?)`
	insertMapping = "INSERT INTO space_sites (tailnet_id, site_id, tenant, space, site) VALUES (1, ?, ?, ?, ?)"
)

func TestOutOfBandSpaceWritesAreRejected(t *testing.T) {
	t.Parallel()
	low, high := address(t, "10.1.5.0"), address(t, "10.1.5.255")
	cases := []struct {
		name  string
		query string
		args  []any
		want  string
	}{
		{"tenant case variant", "INSERT INTO tenants (tailnet_id, name) VALUES (1, 'Acme')", nil, "UNIQUE"},
		{"tenant grammar", "INSERT INTO tenants (tailnet_id, name) VALUES (1, 'a:b')", nil, "CHECK"},
		{"reserved tenant variant", "INSERT INTO tenants (tailnet_id, name) VALUES (1, 'Default')", nil, "CHECK"},
		{
			"space case variant", "INSERT INTO address_spaces (tailnet_id, tenant, name) VALUES (1, 'acme', 'Corp')",
			nil, "UNIQUE",
		},
		{
			"space grammar", "INSERT INTO address_spaces (tailnet_id, tenant, name) VALUES (1, 'acme', '-x')",
			nil, "CHECK",
		},
		{
			"reserved space", "INSERT INTO address_spaces (tailnet_id, tenant, name) VALUES (1, 'acme', 'Tailnet')",
			nil, "CHECK",
		},
		{"second mapping by another tenant", insertMapping, []any{7, "globex", "corp", "Boston"}, "UNIQUE"},
		{"site ID above the range", insertMapping, []any{65536, "globex", "corp", "Boston"}, "CHECK"},
		{
			"cross-site overlap in a space", insertSpacePool,
			[]any{"acme", "corp", "10.1.5.0/24", low, high, "Chicago"}, "overlaps a pool",
		},
		{"unknown usage", "UPDATE space_pools SET usage = 'transit'", nil, "CHECK"},
		{"unknown default-space usage", "UPDATE subnet_pools SET usage = 'routed'", nil, "CHECK"},
		{
			"move into an overlap",
			`INSERT INTO address_spaces (tailnet_id, tenant, name) VALUES (1, 'acme', 'lab');
			INSERT INTO space_pools SELECT tailnet_id, tenant, 'lab', cidr, family, range_start, range_end, 'Chicago',
				NULL, NULL, NULL, NULL, NULL FROM space_pools;
			UPDATE space_pools SET space = 'corp', cidr = '10.1.0.0/17' WHERE space = 'lab'`,
			nil, "overlaps a pool",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := rawDB(t, spaced(t, upgraded(t))).ExecContext(t.Context(), tc.query, tc.args...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to say %q", err, tc.want)
			}
		})
	}
	path := spaced(t, upgraded(t))
	mustExec(t, rawDB(t, path), insertSpacePool, "globex", "corp", "10.1.5.0/24", low, high, "Chicago")
	db := rawDB(t, path)
	db.SetMaxOpenConns(1)
	mustExec(t, db, "PRAGMA foreign_keys = ON")
	if _, err := db.ExecContext(t.Context(), insertSpacePool, "acme", "absent", "10.9.0.0/16",
		address(t, "10.9.0.0"), address(t, "10.9.255.255"), "Boston"); err == nil {
		t.Error("with foreign keys on, a pool in an absent space was accepted")
	}
}

func TestInvalidRowsStayInTheirTenant(t *testing.T) {
	t.Parallel()
	low, high := address(t, "10.99.0.0"), address(t, "10.99.255.255")
	cases := []struct {
		name  string
		query string
		args  []any
		want  string
	}{
		{
			"orphan pool",
			insertSpacePool,
			[]any{"acme", "absent", "10.99.0.0/16", low, high, "Boston"},
			"does not exist",
		},
		{"orphan mapping", insertMapping, []any{9, "acme", "absent", "Boston"}, "does not exist"},
		{"pool range", insertSpacePool, []any{"acme", "corp", "10.98.0.0/16", low, high, "Boston"}, "does not match"},
		{
			"pool key",
			insertSpacePool,
			[]any{"acme", "corp", "10.99.0.1/16", low, high, "Boston"},
			"invalid subnet pool key",
		},
		{"pool site", "UPDATE space_pools SET site = ' Boston'", nil, "is not canonical"},
		{"mapping site", "UPDATE space_sites SET site = 'a' || char(27)", nil, "control characters"},
		{"tenant metadata", "UPDATE tenants SET reserved_at = 'yesterday' WHERE name = 'acme'", nil, "RFC 3339"},
		{
			"space metadata",
			"UPDATE address_spaces SET owner = 'a' || char(7) WHERE tenant = 'acme'",
			nil,
			"control characters",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := spaced(t, upgraded(t))
			mustExec(t, rawDB(t, path), tc.query, tc.args...)
			store := open(t, path)
			err := store.Update(t.Context(), tailnet, registry.TxOptions{}, func(tx registry.Tx) error {
				if _, _, readErr := tx.Tenant("acme"); readErr == nil || !strings.Contains(readErr.Error(), tc.want) {
					t.Errorf("acme error = %v, want it to say %q", readErr, tc.want)
				}
				if _, deleteErr := tx.DeleteSubnetPool(acmeCorp, "10.1.0.0/16"); deleteErr == nil {
					t.Error("a release in the invalid tenant succeeded")
				}
				if _, poolsErr := tx.SubnetPools(registry.SpaceRef{}); poolsErr != nil {
					t.Errorf("default space: %v", poolsErr)
				}
				return tx.PutSubnetPool(globexCorp, "10.5.0.0/16", registry.PoolEntry{Site: "Boston"})
			})
			if err != nil {
				t.Errorf("another tenant became unusable: %v", err)
			}
			opts := registry.TxOptions{Require: []registry.MapKind{registry.MapTenants}}
			if err = store.View(t.Context(), tailnet, opts, func(registry.Snapshot) error { return nil }); err == nil {
				t.Error("a Require of every tenant passed")
			}
			wantMappedSiteIDKept(t, store, "7")
		})
	}
}

// wantMappedSiteIDKept checks that a site ID an invalid tenant still maps cannot
// be released, so the mapping never points at an unreserved ID.
func wantMappedSiteIDKept(t *testing.T, store registry.Store, id string) {
	t.Helper()
	_, _, err := registry.NewLedger(store, nil).ReleaseSiteID(t.Context(), tailnet, id)
	if _, refused := errors.AsType[*registry.InUseError](err); !refused {
		t.Errorf("releasing mapped site ID %s: error = %v, want it refused as in use", id, err)
	}
	entries, err := listSiteIDs(t, store)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(entries, func(entry registry.SiteIDEntry) bool { return entry.ID == id }) {
		t.Errorf("site ID %s is no longer reserved", id)
	}
}

func TestOrphanOfAnAbsentTenantFailsAnAllTenantRead(t *testing.T) {
	t.Parallel()
	path := spaced(t, upgraded(t))
	mustExec(t, rawDB(t, path), "INSERT INTO address_spaces (tailnet_id, tenant, name) VALUES (1, 'ghost', 'corp')")
	opts := registry.TxOptions{Require: []registry.MapKind{registry.MapTenants}}
	err := open(t, path).View(t.Context(), tailnet, opts, func(registry.Snapshot) error { return nil })
	if err == nil || !strings.Contains(err.Error(), `tenant "ghost"`) {
		t.Errorf("error = %v, want the absent tenant named", err)
	}
}

func TestTenantIdentityValues(t *testing.T) {
	t.Parallel()
	path := spaced(t, upgraded(t))
	store := open(t, path)
	gone := registry.SpaceRef{Tenant: "initech", Name: "secret-lab"}
	if err := store.Update(t.Context(), tailnet, registry.TxOptions{}, func(tx registry.Tx) error {
		if err := errors.Join(
			tx.PutTenant("initech", registry.ReservationMetadata{}),
			tx.PutAddressSpace(gone, registry.ReservationMetadata{}),
			tx.PutSiteMapping(gone, "9", "Austin"),
		); err != nil {
			return err
		}
		_, mappingErr := tx.DeleteSiteMapping(gone, "9")
		_, spaceErr := tx.DeleteAddressSpace(gone)
		_, tenantErr := tx.DeleteTenant("initech")
		return errors.Join(mappingErr, spaceErr, tenantErr)
	}); err != nil {
		t.Fatal(err)
	}
	mustExec(t, rawDB(t, path), insertSpacePool,
		"ghost", "phantom", "10.99.0.1/16", address(t, "10.99.0.0"), address(t, "10.99.255.255"), "Nowhere")
	for _, rehearsing := range []bool{false, true} {
		got := store.IdentityValues(t.Context(), tailnet, rehearsing)
		for _, check := range []struct {
			kind   string
			values []string
			want   []string
		}{
			{"tenants", got.Tenants, []string{"acme", "globex", "ghost", "initech"}},
			{"spaces", got.Spaces, []string{"corp", "phantom", "secret-lab"}},
			{"sites", got.Sites, []string{"Boston", "Cambridge", "Nowhere", "Austin", "hq-vpc"}},
			{"CIDRs", got.CIDRs, []string{"10.1.0.0/16", "10.99.0.1/16", "10.20.0.0/16"}},
			{"owners", got.Owners, []string{
				"tenant-owner@example.com", "space-owner@example.com", "pool-owner@example.com", "alice@example.com",
			}},
		} {
			for _, want := range check.want {
				if !slices.Contains(check.values, want) {
					t.Errorf("rehearsing=%t: %s = %v, want %s included", rehearsing, check.kind, check.values, want)
				}
			}
		}
	}
}

// A rehearsal and a refused database are read without an upgrade.
func TestIdentityValuesOfAVersionOneDatabase(t *testing.T) {
	t.Parallel()
	path := versionOne(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	store := open(t, path)
	for _, rehearsing := range []bool{true, false} {
		got := store.IdentityValues(t.Context(), tailnet, rehearsing)
		if !slices.Contains(got.Sites, "hq-vpc") || !slices.Contains(got.Owners, "alice@example.com") ||
			!slices.Contains(got.Addresses, "100.100.100.9") || !slices.Contains(got.Actors, "user:carol@example.com") {
			t.Errorf("rehearsing=%t: identities = %+v", rehearsing, got)
		}
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(before, after) {
		t.Error("reading identities changed the database")
	}
}

func TestRehearsalOnAVersionOneDatabaseChangesNothing(t *testing.T) {
	t.Parallel()
	path := versionOne(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	store := open(t, path)
	if err = store.Update(t.Context(), tailnet, registry.TxOptions{DryRun: true}, func(tx registry.Tx) error {
		return errors.Join(
			tx.PutTenant("acme", registry.ReservationMetadata{}),
			tx.PutAddressSpace(acmeCorp, registry.ReservationMetadata{}),
			tx.PutSiteMapping(acmeCorp, "7", "Boston"),
		)
	}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(before, after) {
		t.Error("a rehearsal upgraded the database")
	}
}
