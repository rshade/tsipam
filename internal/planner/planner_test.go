package planner_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rshade/tsipam/internal/devices"
	"github.com/rshade/tsipam/internal/planner"
	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/registry/hujsonstore"
)

//nolint:gochecknoglobals // test flags must be registered at package scope
var updateGolden = flag.Bool("update", false, "update planner golden reports")

func TestCompareAllocations(t *testing.T) {
	t.Parallel()
	assertFixtureGolden(t, "allocations")
}

func TestCompareSpaceFixtures(t *testing.T) {
	t.Parallel()
	for _, stem := range []string{"tenants", "two-sites", "external", "attribution", "sources", "sources-mapped"} {
		t.Run(stem, func(t *testing.T) {
			t.Parallel()
			assertFixtureGolden(t, stem)
		})
	}
}

func assertFixtureGolden(t *testing.T, stem string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", stem+".registry.hujson"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err = os.WriteFile(hujsonstore.Path(dir, "example.ts.net"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	reg, err := registry.NewLedger(hujsonstore.New(dir, nil), nil).LoadForPlanning(
		context.Background(), "example.ts.net",
	)
	if err != nil {
		t.Fatal(err)
	}
	inventory, err := os.ReadFile(filepath.Join("testdata", stem+".inventory.json"))
	if err != nil {
		t.Fatal(err)
	}
	var live devices.Snapshot
	//nolint:musttag // this offline fixture uses internal Go field names, not the public wire contract
	if err = json.Unmarshal(inventory, &live); err != nil {
		t.Fatal(err)
	}
	observed := fixtureObservations(t, stem)
	got, err := planner.CompareOrigins(reg, planner.Origins{Tailnet: live, Sources: observed})
	if err != nil {
		t.Fatal(err)
	}
	assertReportGolden(t, stem, got)
	slices.Reverse(live.Devices)
	slices.Reverse(live.Services)
	for _, observations := range observed {
		slices.Reverse(observations)
	}
	reordered, err := planner.CompareOrigins(reg, planner.Origins{Tailnet: live, Sources: observed})
	if err != nil {
		t.Fatal(err)
	}
	assertReportGolden(t, stem, reordered)
}

// fixtureObservations reads <stem>.sources.json, which maps tenant/space to the
// observations of its sources. A fixture without one declares no sources.
func fixtureObservations(t *testing.T, stem string) map[registry.SpaceRef][]planner.SourceObservation {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", stem+".sources.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var bySpace map[string][]planner.SourceObservation
	//nolint:musttag // this offline fixture uses internal Go field names, not the public wire contract
	if err = json.Unmarshal(raw, &bySpace); err != nil {
		t.Fatal(err)
	}
	out := make(map[registry.SpaceRef][]planner.SourceObservation, len(bySpace))
	for key, observations := range bySpace {
		tenant, space, _ := strings.Cut(key, "/")
		out[registry.SpaceRef{Tenant: tenant, Name: space}] = observations
	}
	return out
}

func assertReportGolden(t *testing.T, stem string, report planner.Report) {
	t.Helper()
	//nolint:musttag // the golden intentionally captures every internal report field; CLI JSON has separate types
	got, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	path := filepath.Join("testdata", stem+".report.golden.json")
	if *updateGolden {
		if err = os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("comparison report differs from golden:\ngot: %s\nwant: %s", got, want)
	}
}

func TestComparePoolContainment(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, pool, route string
		matched           bool
	}{
		{"exact", "10.0.0.0/24", "10.0.0.0/24", true},
		{"host bits masked", "10.0.0.0/24", "10.0.0.42/24", true},
		{"narrower route", "10.0.0.0/16", "10.0.4.0/24", true},
		{"broader route", "10.0.0.0/24", "10.0.0.0/16", false},
		{"default route", "10.0.0.0/8", "0.0.0.0/0", false},
		{"different family", "10.0.0.0/8", "2001:db8::/32", false},
		{"IPv6 containment", "2001:db8::/32", "2001:db8:1::/48", true},
		{"mapped live route", "10.0.0.0/16", "::ffff:10.0.4.0/120", true},
		{"mapped reservation", "::ffff:10.0.0.0/112", "10.0.4.0/24", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reg := registry.Allocations{SubnetPools: map[string]registry.PoolEntry{
				tc.pool: {Entry: registry.Entry{Site: "site"}},
			}}
			live := devices.Snapshot{Devices: []devices.Device{{Name: "router", AdvertisedRoutes: []string{tc.route}}}}
			got, err := planner.Compare(reg, live)
			if err != nil {
				t.Fatal(err)
			}
			if tc.matched {
				if len(got.Entries) != 1 || got.Entries[0].State != planner.Matched || got.DriftCount != 0 {
					t.Fatalf("contained route should match: %#v", got)
				}
			} else if got.DriftCount != 2 || len(got.Entries) != 2 {
				t.Fatalf("uncovered route and unused pool should both drift: %#v", got)
			}
		})
	}
}

func TestCompareLiveSiteIDAndServiceConflict(t *testing.T) {
	t.Parallel()
	reg := registry.Allocations{ServiceAddresses: map[string]registry.ServiceEntry{
		"100.100.100.1": {Service: "svc:one"},
	}}
	live := devices.Snapshot{
		Devices: []devices.Device{{Name: "router", AdvertisedRoutes: []string{"fd7a:115c:a1e0:b1a:0:ffff:a00:0/120"}}},
		Services: []devices.Service{
			{Name: "one", Addresses: []string{"100.100.100.1"}},
			{Name: "two", Addresses: []string{"100.100.100.1"}},
		},
	}
	got, err := planner.Compare(reg, live)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Entries) != 3 || got.DriftCount != 3 || got.Entries[0].Key != "65535" ||
		got.Entries[0].State != planner.LiveOnly || got.Entries[2].State != planner.Conflict || len(got.Entries[2].Observed) != 2 {
		t.Fatalf("unreserved site, route and conflicting service = %#v", got)
	}
}

func TestCompareRejectsMalformedLiveData(t *testing.T) {
	t.Parallel()
	cases := map[string]devices.Snapshot{
		"unnamed device": {Devices: []devices.Device{{AdvertisedRoutes: []string{"10.0.0.0/24"}}}},
		"bad route": {
			Devices: []devices.Device{{Name: "private-router", AdvertisedRoutes: []string{"private-invalid"}}},
		},
		"broad via prefix": {
			Devices: []devices.Device{{Name: "router", AdvertisedRoutes: []string{"fd7a:115c:a1e0:b1a::/64"}}},
		},
		"oversized site ID": {
			Devices: []devices.Device{{Name: "router", AdvertisedRoutes: []string{"fd7a:115c:a1e0:b1a:1:0:a00:0/120"}}},
		},
		"bad service": {Services: []devices.Service{{Name: ""}}},
		"bad address": {Services: []devices.Service{{Name: "svc:one", Addresses: []string{"invalid"}}}},
		"mapped service": {
			Services: []devices.Service{{Name: "svc:one", Addresses: []string{"::ffff:100.100.100.1"}}},
		},
		"zoned address": {Services: []devices.Service{{Name: "svc:one", Addresses: []string{"fe80::1%eth0"}}}},
	}
	for name, live := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := planner.Compare(registry.Allocations{}, live)
			if err == nil || len(got.Entries) != 0 {
				t.Fatalf("malformed inventory produced report %#v, error %v", got, err)
			}
		})
	}
}

func TestDriftCountCountsEveryEntryThatIsNotMatchedOrExternal(t *testing.T) {
	t.Parallel()
	branch := registry.PoolEntry{Site: "branch"}
	plant := registry.PoolEntry{Site: "plant", Usage: registry.UsageExternal}
	cases := []struct {
		name  string
		reg   registry.Allocations
		live  devices.Snapshot
		drift int
	}{
		{
			name: "matched pool",
			reg:  registry.Allocations{SubnetPools: map[string]registry.PoolEntry{"10.0.0.0/16": branch}},
			live: devices.Snapshot{
				Devices: []devices.Device{{Name: "router", AdvertisedRoutes: []string{"10.0.1.0/24"}}},
			},
			drift: 0,
		},
		{
			name:  "external pool no route overlaps",
			reg:   registry.Allocations{SubnetPools: map[string]registry.PoolEntry{"10.50.0.0/16": plant}},
			drift: 0,
		},
		{
			name: "conflicting external pool",
			reg:  registry.Allocations{SubnetPools: map[string]registry.PoolEntry{"10.50.0.0/16": plant}},
			live: devices.Snapshot{
				Devices: []devices.Device{{Name: "router", AdvertisedRoutes: []string{"10.50.3.0/24"}}},
			},
			drift: 1,
		},
		{
			name: "external-looking pool with unmapped site in a named space",
			reg: registry.Allocations{
				Tenants: map[string]registry.TenantEntry{"acme": {Spaces: map[string]registry.SpaceEntry{
					"corp": {
						Pools: map[string]registry.PoolEntry{"10.0.0.0/8": {Entry: registry.Entry{Site: "plant"}}},
					},
				}}},
			},
			drift: 0,
		},
		{
			name: "IPv6 pool of a mapped site in a named space is external",
			reg: registry.Allocations{
				Tenants: map[string]registry.TenantEntry{"acme": {Spaces: map[string]registry.SpaceEntry{
					"corp": {
						Sites: map[string]string{"6": "Ocean"},
						Pools: map[string]registry.PoolEntry{"2001:db8:60::/48": {Site: "Ocean"}},
					},
				}}},
			},
			drift: 0,
		},
		{
			name:  "reserved but unadvertised pool",
			reg:   registry.Allocations{SubnetPools: map[string]registry.PoolEntry{"10.0.0.0/16": branch}},
			drift: 1,
		},
		{
			name: "unreserved route",
			live: devices.Snapshot{
				Devices: []devices.Device{{Name: "router", AdvertisedRoutes: []string{"198.51.100.0/24"}}},
			},
			drift: 1,
		},
		{
			name: "matched and external beside one drifting pool",
			reg: registry.Allocations{SubnetPools: map[string]registry.PoolEntry{
				"10.0.0.0/16": branch, "10.50.0.0/16": plant, "192.0.2.0/24": branch,
			}},
			live: devices.Snapshot{
				Devices: []devices.Device{{Name: "router", AdvertisedRoutes: []string{"10.0.1.0/24"}}},
			},
			drift: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := planner.Compare(tc.reg, tc.live)
			if err != nil {
				t.Fatal(err)
			}
			if got.DriftCount != tc.drift {
				t.Fatalf("DriftCount = %d, want %d: %#v", got.DriftCount, tc.drift, got.Entries)
			}
		})
	}
}

func TestCompareEmpty(t *testing.T) {
	t.Parallel()
	got, err := planner.Compare(registry.Allocations{}, devices.Snapshot{})
	if err != nil || got.DriftCount != 0 || got.Entries == nil || len(got.Entries) != 0 {
		t.Fatalf("empty comparison = %#v, %v; want non-nil empty entries", got, err)
	}
}

func loadFixture(t *testing.T, stem string) registry.Allocations {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", stem+".registry.hujson"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err = os.WriteFile(hujsonstore.Path(dir, "example.ts.net"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	reg, err := registry.NewLedger(hujsonstore.New(dir, nil), nil).LoadForPlanning(t.Context(), "example.ts.net")
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func TestOnlyComparesTheChosenOriginsAndSaysWhatItLeftOut(t *testing.T) {
	t.Parallel()
	reg := loadFixture(t, "sources")
	acmeProd := registry.SpaceRef{Tenant: "acme", Name: "prod"}
	for name, check := range map[string]struct {
		only     planner.Selection
		sources  map[registry.SpaceRef][]planner.SourceObservation
		excluded []string
		origins  []string
	}{
		"the tailnet": {
			only:     planner.Selection{Tailnet: true},
			excluded: []string{"sources:acme/prod", "udp_port"},
		},
		"one space": {
			only:     planner.Selection{Spaces: map[registry.SpaceRef]bool{acmeProd: true}},
			sources:  fixtureObservations(t, "sources"),
			excluded: []string{"tailnet", "udp_port"},
			origins:  []string{planner.OriginSources},
		},
	} {
		report, err := planner.CompareOrigins(reg, planner.Origins{Sources: check.sources, Only: &check.only})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !slices.Equal(report.Excluded, check.excluded) {
			t.Errorf("%s: excluded = %v, want %v", name, report.Excluded, check.excluded)
		}
		var origins []string
		for _, entry := range report.Entries {
			if !slices.Contains(origins, entry.Origin) {
				origins = append(origins, entry.Origin)
			}
		}
		if !slices.Equal(origins, check.origins) {
			t.Errorf("%s: entry origins = %q, want %q", name, origins, check.origins)
		}
	}
}

func TestUnreadSourcesFailTheComparison(t *testing.T) {
	t.Parallel()
	reg := loadFixture(t, "sources")
	if _, err := planner.Compare(reg, devices.Snapshot{}); err == nil {
		t.Error("a tailnet-only comparison of a registry with sources passed")
	}
	empty := map[registry.SpaceRef][]planner.SourceObservation{{Tenant: "acme", Name: "prod"}: nil}
	report, err := planner.CompareOrigins(reg, planner.Origins{Sources: empty})
	if err != nil {
		t.Fatalf("an empty network was refused: %v", err)
	}
	if report.DriftCount != 4 {
		t.Errorf("drift = %d, want every routed pool of acme/prod unused", report.DriftCount)
	}
}
