package storetest

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/rshade/tsipam/internal/registry"
)

const (
	transferV6     = "2001:db8::/48"
	transferHQ     = "hq"
	transferPool   = "10.0.0.0/24"
	transferRouter = "router-1"
)

func runTransfer(t *testing.T, newStore NewStore) {
	t.Helper()
	for _, testCase := range []struct {
		name string
		run  func(*testing.T, registry.Store)
	}{
		{"export of an empty registry", transferExportEmpty},
		{"export in list order", transferExportOrder},
		{"export of a missing registry", transferExportMissing},
		{"import round trip", transferRoundTrip},
		{"one conflict writes nothing", transferOneConflict},
		{"merge never deletes", transferMergeKeeps},
		{"a plan writes nothing", transferPlanWritesNothing},
		{"a refusal creates nothing", transferRefusalCreatesNothing},
		{"a tenant alone is not empty", transferTenantNotEmpty},
		{"metadata is copied, not stamped", transferMetadataCopied},
		{"external usage survives", transferExternalUsage},
		{"an emptied default space exports nothing", transferEmptiedDefault},
		{"a dangling mapping blocks export", transferDanglingMapping},
	} {
		t.Run("transfer/"+testCase.name, func(t *testing.T) {
			t.Parallel()
			testCase.run(t, newStore(t))
		})
	}
	t.Run("transfer/events of a merge", func(t *testing.T) {
		t.Parallel()
		transferEvents(t, newHistoryFixture(t, newStore))
	})
}

func transferLedger(store registry.Store) *registry.Ledger {
	return registry.NewLedger(store, nil)
}

// seedTransfer holds one reservation of every kind, inserted out of list order.
func seedTransfer(tx registry.Tx) error {
	owner := registry.ReservationMetadata{Owner: netops}
	return errors.Join(
		tx.PutSiteID("10", registry.Entry{Site: "ten"}),
		tx.PutSiteID("2", registry.Entry{Site: chicago, ReservationMetadata: owner}),
		tx.PutSiteID("3", registry.Entry{Site: boston}),
		tx.PutSubnetPool(registry.SpaceRef{}, transferV6, routed("v6")),
		tx.PutSubnetPool(registry.SpaceRef{}, transferPool, registry.PoolEntry{
			Site: transferHQ, Usage: registry.UsageExternal,
		}),
		tx.PutServiceAddress("100.64.0.10", registry.ServiceEntry{Service: "svc:web"}),
		tx.PutServiceAddress("100.64.0.9", registry.ServiceEntry{Service: "svc:db", ReservationMetadata: owner}),
		tx.PutUDPPort(transferHQ, "41641", transferRouter),
		tx.PutUDPPort(transferHQ, "5000", "router-2"),
		tx.PutTenant(globex, registry.ReservationMetadata{}),
		tx.PutTenant(acme, owner),
		tx.PutAddressSpace(acmeCorp, owner),
		tx.PutAddressSpace(globexCorp, registry.ReservationMetadata{}),
		tx.PutAddressSpace(defaultCorp, registry.ReservationMetadata{}),
		tx.PutSiteMapping(acmeCorp, "3", boston),
		tx.PutSource(acmeCorp, use1, eastSource()),
		tx.PutSubnetPool(acmeCorp, sharedCIDR, registry.PoolEntry{Site: boston, Usage: registry.UsageExternal}),
		tx.PutSubnetPool(globexCorp, sharedCIDR, routed(chicago)),
	)
}

func wantTransferContents() registry.Contents {
	owner := registry.ReservationMetadata{Owner: netops}
	return registry.Contents{
		SiteIDs: []registry.SiteIDEntry{
			{ID: "2", Site: chicago, ReservationMetadata: owner},
			{ID: "3", Site: boston},
			{ID: "10", Site: "ten"},
		},
		Tenants: []registry.TenantRecord{{Name: acme, ReservationMetadata: owner}, {Name: globex}},
		Spaces: []registry.SpaceRecord{
			{Space: defaultCorp}, {Space: acmeCorp, ReservationMetadata: owner}, {Space: globexCorp},
		},
		Sources:      []registry.SourceListing{{Space: acmeCorp, Name: use1, Entry: eastSource()}},
		SiteMappings: []registry.SiteMappingRecord{{Space: acmeCorp, SiteID: "3", Site: boston}},
		SubnetPools: []registry.SubnetPoolEntry{
			{CIDR: transferPool, Site: transferHQ, Usage: registry.UsageExternal},
			{CIDR: transferV6, Site: "v6"},
			{Space: acmeCorp, CIDR: sharedCIDR, Site: boston, Usage: registry.UsageExternal},
			{Space: globexCorp, CIDR: sharedCIDR, Site: chicago},
		},
		ServiceAddresses: []registry.ServiceAddressEntry{
			{Address: "100.64.0.9", Service: "svc:db", ReservationMetadata: owner},
			{Address: "100.64.0.10", Service: "svc:web"},
		},
		UDPPorts: []registry.UDPPortEntry{
			{Site: transferHQ, Port: "5000", Device: "router-2"},
			{Site: transferHQ, Port: "41641", Device: transferRouter},
		},
	}
}

// exportOf exports a registry, with empty slices as nil so stores may differ
// in which they return.
func exportOf(t *testing.T, store registry.Store) registry.Contents {
	t.Helper()
	contents, err := transferLedger(store).Export(context.Background(), contractTailnet)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	return nilEmpty(contents)
}

func nilEmpty(contents registry.Contents) registry.Contents {
	for _, field := range reflect.ValueOf(&contents).Elem().Fields() {
		if field.Len() == 0 {
			field.SetZero()
		}
	}
	return contents
}

func wantContents(t *testing.T, got, want registry.Contents) {
	t.Helper()
	if !reflect.DeepEqual(got, nilEmpty(want)) {
		t.Errorf("contents =\n%+v\nwant\n%+v", got, nilEmpty(want))
	}
}

func importInto(
	t *testing.T, store registry.Store, source registry.Contents, merge bool,
) (registry.ImportReport, error) {
	t.Helper()
	return transferLedger(store).Import(context.Background(), contractTailnet, source, merge)
}

func mustImport(t *testing.T, store registry.Store, source registry.Contents, merge bool) registry.ImportReport {
	t.Helper()
	report, err := importInto(t, store, source, merge)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	return report
}

// wantRefused returns the refusal's conflict count and first conflict.
func wantRefused(t *testing.T, err error, reason registry.ImportRefusal) (int, *registry.ImportEntry) {
	t.Helper()
	refused, ok := errors.AsType[*registry.ImportRefusedError](err)
	if !ok || refused.Reason != reason {
		t.Fatalf("error = %v, want an import refused for %s", err, reason)
	}
	return refused.Conflicts, refused.First
}

func transferExportEmpty(t *testing.T, store registry.Store) {
	t.Helper()
	update(t, store, func(registry.Tx) error { return nil })
	wantContents(t, exportOf(t, store), registry.Contents{})
}

func transferExportOrder(t *testing.T, store registry.Store) {
	t.Helper()
	update(t, store, seedTransfer)
	wantContents(t, exportOf(t, store), wantTransferContents())
}

func transferExportMissing(t *testing.T, store registry.Store) {
	t.Helper()
	_, err := transferLedger(store).Export(context.Background(), contractTailnet)
	if !errors.Is(err, registry.ErrNotFound) {
		t.Errorf("Export error = %v, want ErrNotFound", err)
	}
}

func transferRoundTrip(t *testing.T, store registry.Store) {
	t.Helper()
	report := mustImport(t, store, wantTransferContents(), false)
	if report.Mode != registry.ImportModeEmpty || report.Planned || report.Refusal != "" {
		t.Errorf("report = %+v, want an applied import into an empty registry", report)
	}
	if want := 18; report.Changed != want || len(report.Entries) != want {
		t.Errorf("changed = %d of %d entries, want %d of %d", report.Changed, len(report.Entries), want, want)
	}
	wantContents(t, exportOf(t, store), wantTransferContents())
	again := mustImport(t, store, wantTransferContents(), true)
	if again.Changed != 0 {
		t.Errorf("a repeated merge changed %d entries, want none", again.Changed)
	}
}

func transferOneConflict(t *testing.T, store registry.Store) {
	t.Helper()
	update(t, store, func(tx registry.Tx) error { return tx.PutSiteID("5", registry.Entry{Site: transferHQ}) })
	before := exportOf(t, store)
	var source registry.Contents
	for _, id := range []string{"20", "21", "22", "23", "24", "25", "26", "27", "28", "29", "5"} {
		source.SiteIDs = append(source.SiteIDs, registry.SiteIDEntry{ID: id, Site: "branch-" + id})
	}
	_, err := importInto(t, store, source, true)
	conflicts, first := wantRefused(t, err, registry.RefusalConflict)
	if conflicts != 1 || first == nil || first.Key != "5" {
		t.Errorf("refusal = %d conflicts, first %+v; want one, site ID 5", conflicts, first)
	}
	wantContents(t, exportOf(t, store), before)
}

func transferMergeKeeps(t *testing.T, store registry.Store) {
	t.Helper()
	update(t, store, func(tx registry.Tx) error { return tx.PutSiteID("9", registry.Entry{Site: "nine"}) })
	source := registry.Contents{SiteIDs: []registry.SiteIDEntry{{ID: "1", Site: transferHQ}}}
	if _, err := importInto(t, store, source, false); err == nil {
		t.Fatal("an import without merge into a non-empty registry was accepted")
	}
	mustImport(t, store, source, true)
	wantContents(t, exportOf(t, store), registry.Contents{SiteIDs: []registry.SiteIDEntry{
		{ID: "1", Site: transferHQ}, {ID: "9", Site: "nine"},
	}})
}

func transferPlanWritesNothing(t *testing.T, store registry.Store) {
	t.Helper()
	led := transferLedger(store)
	ctx := context.Background()
	report, err := led.PlanImport(ctx, contractTailnet, wantTransferContents(), false)
	if err != nil || !report.Planned || report.Changed != 18 || report.Refusal != "" {
		t.Fatalf("plan of a missing registry = %+v, %v; want 18 planned adds", report, err)
	}
	if _, err = led.Export(ctx, contractTailnet); !errors.Is(err, registry.ErrNotFound) {
		t.Errorf("after a plan, Export error = %v, want ErrNotFound", err)
	}
	update(t, store, seedTransfer)
	before := exportOf(t, store)
	report, err = led.PlanImport(ctx, contractTailnet, wantTransferContents(), false)
	if err != nil || report.Refusal != registry.RefusalNonEmptyTarget {
		t.Errorf("plan without merge = %+v, %v; want refused as a non-empty target", report, err)
	}
	wantContents(t, exportOf(t, store), before)
}

func transferRefusalCreatesNothing(t *testing.T, store registry.Store) {
	t.Helper()
	source := registry.Contents{SubnetPools: []registry.SubnetPoolEntry{
		{CIDR: sharedCIDR, Site: boston}, {CIDR: "10.1.2.0/24", Site: chicago},
	}}
	_, err := importInto(t, store, source, false)
	wantRefused(t, err, registry.RefusalConflict)
	_, err = transferLedger(store).Export(context.Background(), contractTailnet)
	if !errors.Is(err, registry.ErrNotFound) {
		t.Errorf("after a refusal, Export error = %v, want ErrNotFound", err)
	}
}

func transferTenantNotEmpty(t *testing.T, store registry.Store) {
	t.Helper()
	update(t, store, func(tx registry.Tx) error { return tx.PutTenant(acme, registry.ReservationMetadata{}) })
	source := registry.Contents{SiteIDs: []registry.SiteIDEntry{{ID: "1", Site: transferHQ}}}
	_, err := importInto(t, store, source, false)
	wantRefused(t, err, registry.RefusalNonEmptyTarget)
}

func transferMetadataCopied(t *testing.T, store registry.Store) {
	t.Helper()
	owner := registry.ReservationMetadata{Owner: netops}
	source := registry.Contents{
		SiteIDs:  []registry.SiteIDEntry{{ID: "1", Site: transferHQ, ReservationMetadata: owner}},
		Tenants:  []registry.TenantRecord{{Name: acme, ReservationMetadata: owner}},
		Spaces:   []registry.SpaceRecord{{Space: acmeCorp, ReservationMetadata: owner}},
		UDPPorts: []registry.UDPPortEntry{{Site: transferHQ, Port: "41641", Device: transferRouter}},
	}
	mustImport(t, store, source, false)
	wantContents(t, exportOf(t, store), source)
	stamped := registry.ReservationMetadata{Ticket: "NET-1", ReservedAt: "2026-01-02T03:04:05Z"}
	report := mustImport(t, store, registry.Contents{
		SiteIDs: []registry.SiteIDEntry{{ID: "1", Site: transferHQ, ReservationMetadata: stamped}},
	}, true)
	if len(report.Entries) != 1 || report.Entries[0].Action != registry.ImportUpdate {
		t.Fatalf("entries = %+v, want one update", report.Entries)
	}
	merged := registry.ReservationMetadata{Owner: netops, Ticket: "NET-1", ReservedAt: stamped.ReservedAt}
	if got := exportOf(t, store).SiteIDs[0].ReservationMetadata; got != merged {
		t.Errorf("metadata = %+v, want the merge %+v", got, merged)
	}
}

func transferExternalUsage(t *testing.T, store registry.Store) {
	t.Helper()
	external := registry.SubnetPoolEntry{
		Space: acmeCorp, CIDR: "10.50.0.0/16", Site: boston, Usage: registry.UsageExternal,
	}
	source := registry.Contents{
		Tenants:     []registry.TenantRecord{{Name: acme}},
		Spaces:      []registry.SpaceRecord{{Space: acmeCorp}},
		SubnetPools: []registry.SubnetPoolEntry{external},
	}
	mustImport(t, store, source, false)
	routedAgain := external
	routedAgain.Usage = ""
	report := mustImport(t, store, registry.Contents{SubnetPools: []registry.SubnetPoolEntry{routedAgain}}, true)
	if report.Changed != 0 {
		t.Errorf("a pool without usage changed an external one: %+v", report.Entries)
	}
	if got := exportOf(t, store).SubnetPools; len(got) != 1 || got[0].Usage != registry.UsageExternal {
		t.Errorf("pools = %+v, want the pool still external", got)
	}
}

// transferEvents checks that a merge records one import event per change, and
// that a plan, a refusal, and an unchanged entry record none.
func transferEvents(t *testing.T, f *historyFixture) {
	t.Helper()
	ctx := context.Background()
	f.reserveSiteID(ctx, t, "1", transferHQ, registry.ReservationMetadata{})
	before := len(f.history(t, registry.HistoryFilter{}))
	source := registry.Contents{
		SiteIDs: []registry.SiteIDEntry{{ID: "1", Site: transferHQ}, {ID: "2", Site: chicago}},
		Tenants: []registry.TenantRecord{{Name: acme}},
		Spaces:  []registry.SpaceRecord{{Space: acmeCorp}},
		Sources: []registry.SourceListing{{Space: acmeCorp, Name: use1, Entry: eastSource()}},
	}
	if _, err := f.ledger.PlanImport(ctx, contractTailnet, source, true); err != nil {
		t.Fatal(err)
	}
	conflicting := registry.Contents{SiteIDs: []registry.SiteIDEntry{{ID: "1", Site: boston}}}
	if _, err := f.ledger.Import(ctx, contractTailnet, conflicting, true); err == nil {
		t.Fatal("a conflicting import was accepted")
	}
	if got := len(f.history(t, registry.HistoryFilter{})); got != before {
		t.Fatalf("a plan and a refusal recorded %d events", got-before)
	}
	if _, err := f.ledger.Import(ctx, contractTailnet, source, true); err != nil {
		t.Fatal(err)
	}
	events := f.history(t, registry.HistoryFilter{})[:4]
	want := []struct {
		kind registry.MapKind
		key  string
	}{
		{registry.MapSources, use1},
		{registry.MapAddressSpaces, corp},
		{registry.MapTenants, acme},
		{registry.MapSiteIDs, "2"},
	}
	if got := len(f.history(t, registry.HistoryFilter{})) - before; got != len(want) {
		t.Errorf("the import recorded %d events, want %d", got, len(want))
	}
	for i, event := range events {
		if event.Action != registry.ActionImport || event.Kind != want[i].kind || event.Key != want[i].key {
			t.Errorf("event %d = %s %s %s, want import %s %s",
				i, event.Action, event.Kind, event.Key, want[i].kind, want[i].key)
		}
	}
}

// transferEmptiedDefault releases the last space of the default tenant, which a
// backend may keep as an empty tenant: that is no reservation.
func transferEmptiedDefault(t *testing.T, store registry.Store) {
	t.Helper()
	led := transferLedger(store)
	ctx := context.Background()
	if _, _, err := led.ReserveSpace(ctx, contractTailnet, defaultCorp, registry.ReservationMetadata{}); err != nil {
		t.Fatal(err)
	}
	if _, err := led.ReleaseSpace(ctx, contractTailnet, defaultCorp); err != nil {
		t.Fatal(err)
	}
	wantContents(t, exportOf(t, store), registry.Contents{})
	source := registry.Contents{Tenants: []registry.TenantRecord{{Name: registry.DefaultTenant}}}
	if report := mustImport(t, store, source, false); report.Changed != 0 || len(report.Entries) != 0 {
		t.Errorf("an implicit default tenant was imported: %+v", report)
	}
}

func transferDanglingMapping(t *testing.T, store registry.Store) {
	t.Helper()
	update(t, store, func(tx registry.Tx) error {
		return errors.Join(
			tx.PutTenant(acme, registry.ReservationMetadata{}),
			tx.PutAddressSpace(acmeCorp, registry.ReservationMetadata{}),
			tx.PutSiteMapping(acmeCorp, "7", boston),
		)
	})
	if _, err := transferLedger(store).Export(context.Background(), contractTailnet); err == nil {
		t.Error("Export of a mapping to an unreserved site ID succeeded")
	}
}
