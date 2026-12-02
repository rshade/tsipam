package hujsonstore_test

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/registry/hujsonstore"
	"github.com/rshade/tsipam/internal/registry/storetest"
)

// An export is never partial: one malformed tenant fails it, although the other
// tenants stay usable.
func TestMalformedTenantBlocksExport(t *testing.T) {
	t.Parallel()
	path := seedRegistry(t, `{"tenants": {
		"acme": {"addressSpaces": {"corp": {"subnetPools": {"10.0.0.1/8": "Boston"}}}},
		"globex": {"addressSpaces": {"corp": {"subnetPools": {"10.1.0.0/16": "Chicago"}}}},
	}}`)
	led := registry.NewLedger(hujsonstore.New(filepath.Dir(path), nil), nil)
	if contents, err := led.Export(regCtx(), registryTailnet); err == nil {
		t.Errorf("Export = %+v, want the malformed tenant to fail it", contents)
	}
	globex := registry.SpaceRef{Tenant: "globex", Name: "corp"}
	if pools, err := led.ListSubnetPools(regCtx(), registryTailnet, globex); err != nil || len(pools) != 1 {
		t.Errorf("globex pools = %v, %v; want the valid tenant readable", pools, err)
	}
}

// A malformed map fails an export, though no command that reads it ran.
func TestMalformedMapBlocksExport(t *testing.T) {
	t.Parallel()
	path := seedRegistry(t, `{"siteIDs": {"1": "hq"}, "udpPorts": []}`)
	led := registry.NewLedger(hujsonstore.New(filepath.Dir(path), nil), nil)
	if _, err := led.Export(regCtx(), registryTailnet); err == nil {
		t.Error("Export of a registry with a malformed udpPorts map succeeded")
	}
}

// A file may hold values only a lenient loader accepts. The export spells site
// names canonically, as every backend stores them, and copies metadata as
// given, so exporting what an import wrote reproduces the first export.
func TestHandEditedRegistryRoundTrips(t *testing.T) {
	t.Parallel()
	path := seedRegistry(t, `{
		"siteIDs": {"1": {"site": " hq ", "owner": " netops ", "reservedAt": "2026-01-02T03:04:05.123+01:00"}},
		"subnetPools": {"10.0.0.0/24": " hq "},
	}`)
	first, err := registry.NewLedger(hujsonstore.New(filepath.Dir(path), nil), nil).Export(regCtx(), registryTailnet)
	if err != nil {
		t.Fatal(err)
	}
	if first.SiteIDs[0].Site != "hq" || first.SubnetPools[0].Site != "hq" {
		t.Errorf("exported sites = %q, %q; want them canonical", first.SiteIDs[0].Site, first.SubnetPools[0].Site)
	}
	want := registry.ReservationMetadata{Owner: " netops ", ReservedAt: "2026-01-02T03:04:05.123+01:00"}
	if first.SiteIDs[0].ReservationMetadata != want {
		t.Errorf("exported metadata = %+v, want it as stored", first.SiteIDs[0].ReservationMetadata)
	}
	for name, store := range map[string]registry.Store{
		"memory": storetest.NewMemStore(),
		"file":   hujsonstore.New(t.TempDir(), nil),
	} {
		led := registry.NewLedger(store, nil)
		if _, err = led.Import(regCtx(), registryTailnet, first, false); err != nil {
			t.Fatalf("%s: Import: %v", name, err)
		}
		again, exportErr := led.Export(regCtx(), registryTailnet)
		if exportErr != nil || !reflect.DeepEqual(again, first) {
			t.Errorf("%s: second export = %+v, %v; want %+v", name, again, exportErr, first)
		}
		report, mergeErr := led.Import(regCtx(), registryTailnet, first, true)
		if mergeErr != nil || report.Changed != 0 {
			t.Errorf("%s: merging the export back changed %d entries, %v", name, report.Changed, mergeErr)
		}
	}
}
