package storetest

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/rshade/tsipam/internal/registry"
)

// historySpaces makes one change of each kind, in a named tenant and in the
// default one, and expects exactly one event for each.
func historySpaces(t *testing.T, f *historyFixture) {
	t.Helper()
	owner := registry.ReservationMetadata{Owner: netops}
	external := registry.PoolEntry{Site: boston, Usage: registry.UsageExternal}
	update(t, f.store, func(tx registry.Tx) error {
		if err := errors.Join(
			tx.PutTenant(acme, registry.ReservationMetadata{}),
			tx.PutTenant(acme, owner),
			tx.PutAddressSpace(acmeCorp, owner),
			tx.PutSiteMapping(acmeCorp, "3", boston),
			tx.PutSource(acmeCorp, use1, eastSource()),
			tx.PutSubnetPool(acmeCorp, sharedCIDR, routed(boston)),
			tx.PutSubnetPool(acmeCorp, sharedCIDR, external),
			tx.PutAddressSpace(defaultCorp, registry.ReservationMetadata{}),
			tx.PutSubnetPool(defaultCorp, sharedCIDR, routed(boston)),
			tx.PutSubnetPool(registry.SpaceRef{}, sharedCIDR, external),
		); err != nil {
			return err
		}
		_, poolErr := tx.DeleteSubnetPool(acmeCorp, sharedCIDR)
		_, mappingErr := tx.DeleteSiteMapping(acmeCorp, "3")
		_, sourceErr := tx.DeleteSource(acmeCorp, use1)
		_, spaceErr := tx.DeleteAddressSpace(acmeCorp)
		_, tenantErr := tx.DeleteTenant(acme)
		return errors.Join(poolErr, mappingErr, sourceErr, spaceErr, tenantErr)
	})
	none := &registry.EventValue{}
	owned := &registry.EventValue{ReservationMetadata: owner}
	site := &registry.EventValue{Target: boston}
	outside := &registry.EventValue{Target: boston, Usage: registry.UsageExternal}
	source := &registry.EventValue{Target: awsVPC, Settings: eastSource().Settings}
	const (
		pool     = registry.MapSubnetPools
		tenant   = registry.MapTenants
		space    = registry.MapAddressSpaces
		mapping  = registry.MapSiteMappings
		declared = registry.MapSources
	)
	want := []registry.Event{
		{Action: registry.ActionReserve, Kind: tenant, Key: acme, After: none},
		{Action: registry.ActionReserve, Kind: tenant, Key: acme, Before: none, After: owned},
		{Action: registry.ActionReserve, Kind: space, Key: corp, Tenant: acme, After: owned},
		{Action: registry.ActionMap, Kind: mapping, Key: "3", Tenant: acme, Space: corp, After: site},
		{Action: registry.ActionReserve, Kind: declared, Key: use1, Tenant: acme, Space: corp, After: source},
		{Action: registry.ActionReserve, Kind: pool, Key: sharedCIDR, Tenant: acme, Space: corp, After: site},
		{
			Action: registry.ActionReserve, Kind: pool, Key: sharedCIDR, Tenant: acme, Space: corp,
			Before: site, After: outside,
		},
		{Action: registry.ActionReserve, Kind: space, Key: corp, After: none},
		{Action: registry.ActionReserve, Kind: pool, Key: sharedCIDR, Space: corp, After: site},
		{Action: registry.ActionReserve, Kind: pool, Key: sharedCIDR, After: outside},
		{Action: registry.ActionRelease, Kind: pool, Key: sharedCIDR, Tenant: acme, Space: corp, Before: outside},
		{Action: registry.ActionUnmap, Kind: mapping, Key: "3", Tenant: acme, Space: corp, Before: site},
		{Action: registry.ActionRelease, Kind: declared, Key: use1, Tenant: acme, Space: corp, Before: source},
		{Action: registry.ActionRelease, Kind: space, Key: corp, Tenant: acme, Before: owned},
		{Action: registry.ActionRelease, Kind: tenant, Key: acme, Before: owned},
	}
	got := f.history(t, registry.HistoryFilter{})
	slices.Reverse(got)
	for index := range got {
		got[index].At = ""
	}
	if len(got) != len(want) {
		t.Fatalf("history has %d events, want %d: %+v", len(got), len(want), got)
	}
	for index := range want {
		if !reflect.DeepEqual(got[index], want[index]) {
			t.Errorf("event %d = %+v, want %+v", index, got[index], want[index])
		}
	}
	for _, filter := range []registry.HistoryFilter{
		{Kind: tenant}, {Kind: space}, {Kind: mapping}, {Kind: pool}, {Key: sharedCIDR},
	} {
		count := 0
		for _, event := range want {
			if (filter.Kind == 0 || event.Kind == filter.Kind) && (filter.Key == "" || event.Key == filter.Key) {
				count++
			}
		}
		if events := f.history(t, filter); len(events) != count {
			t.Errorf("%+v: %d events, want those of every space: %d", filter, len(events), count)
		}
	}
}

func historySpacesUnchanged(t *testing.T, f *historyFixture) {
	t.Helper()
	seedSpaces(t, f.store)
	before := len(f.history(t, registry.HistoryFilter{}))
	update(t, f.store, func(tx registry.Tx) error {
		_, poolErr := tx.DeleteSubnetPool(acmeCorp, sharedCIDR)
		_, mappingErr := tx.DeleteSiteMapping(acmeCorp, "3")
		_, spaceErr := tx.DeleteAddressSpace(registry.SpaceRef{Tenant: acme, Name: unknown})
		_, tenantErr := tx.DeleteTenant(nobody)
		return errors.Join(poolErr, mappingErr, spaceErr, tenantErr)
	})
	boom := errors.New("boom")
	for _, opts := range []registry.TxOptions{{}, {DryRun: true}} {
		err := f.store.Update(context.Background(), contractTailnet, opts, func(tx registry.Tx) error {
			if err := mutateSpaces(tx); err != nil || opts.DryRun {
				return err
			}
			return boom
		})
		if err != nil && !errors.Is(err, boom) {
			t.Fatal(err)
		}
	}
	if after := len(f.history(t, registry.HistoryFilter{})); after != before {
		t.Errorf("history grew from %d to %d events", before, after)
	}
}
