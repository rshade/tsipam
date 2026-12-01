package storetest

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/rshade/tsipam/internal/registry"
)

const (
	acme       = "acme"
	globex     = "globex"
	nobody     = "nobody"
	corp       = "corp"
	boston     = "Boston"
	chicago    = "Chicago"
	netops     = "netops"
	unknown    = "unknown"
	sharedCIDR = "10.1.0.0/16"
	otherCIDR  = "10.2.0.0/16"
)

//nolint:gochecknoglobals // immutable fixtures shared by the space cases
var (
	acmeCorp    = registry.SpaceRef{Tenant: acme, Name: corp}
	acmeLab     = registry.SpaceRef{Tenant: acme, Name: "lab"}
	globexCorp  = registry.SpaceRef{Tenant: globex, Name: corp}
	defaultCorp = registry.SpaceRef{Tenant: registry.DefaultTenant, Name: corp}
)

func routed(site string) registry.PoolEntry {
	return registry.PoolEntry{Site: site}
}

func update(t *testing.T, store registry.Store, fn func(registry.Tx) error) {
	t.Helper()
	opts := registry.TxOptions{CreateIfMissing: true}
	if err := store.Update(context.Background(), contractTailnet, opts, fn); err != nil {
		t.Fatalf("Update: %v", err)
	}
}

func refusedUpdate(t *testing.T, store registry.Store, what string, fn func(registry.Tx) error) {
	t.Helper()
	opts := registry.TxOptions{CreateIfMissing: true}
	if err := store.Update(context.Background(), contractTailnet, opts, fn); err == nil {
		t.Errorf("%s was accepted", what)
	}
}

func view(t *testing.T, store registry.Store, fn func(registry.Snapshot) error) {
	t.Helper()
	opts := registry.TxOptions{Require: []registry.MapKind{registry.MapTenants}}
	if err := store.View(context.Background(), contractTailnet, opts, fn); err != nil {
		t.Fatalf("View: %v", err)
	}
}

// tenants reads every stored tenant, with empty maps normalized to nil so
// stores may differ in which they return.
func tenants(t *testing.T, store registry.Store) map[string]registry.TenantEntry {
	t.Helper()
	out := map[string]registry.TenantEntry{}
	view(t, store, func(snap registry.Snapshot) error {
		names, err := snap.Tenants()
		if err != nil {
			return err
		}
		if !slices.IsSorted(names) {
			t.Errorf("Tenants() = %v, want sorted", names)
		}
		for _, name := range names {
			tenant, exists, tenantErr := snap.Tenant(name)
			if tenantErr != nil {
				return tenantErr
			}
			if !exists {
				t.Errorf("Tenants() lists %q, but Tenant reports it absent", name)
			}
			out[name] = normalized(tenant)
		}
		return nil
	})
	return out
}

func normalized(tenant registry.TenantEntry) registry.TenantEntry {
	spaces := tenant.Spaces
	tenant.Spaces = nil
	for name, space := range spaces {
		if len(space.Sites) == 0 {
			space.Sites = nil
		}
		if len(space.Pools) == 0 {
			space.Pools = nil
		}
		if len(space.Sources) == 0 {
			space.Sources = nil
		}
		if tenant.Spaces == nil {
			tenant.Spaces = map[string]registry.SpaceEntry{}
		}
		tenant.Spaces[name] = space
	}
	return tenant
}

func poolSites(t *testing.T, store registry.Store, ref registry.SpaceRef) map[string]string {
	t.Helper()
	out := map[string]string{}
	view(t, store, func(snap registry.Snapshot) error {
		pools, err := snap.SubnetPools(ref)
		for cidr, entry := range pools {
			out[cidr] = entry.Site
		}
		return err
	})
	return out
}

// seedSpaces reserves two tenants with an equally named space each, and a
// second space for acme.
func seedSpaces(t *testing.T, store registry.Store) {
	t.Helper()
	update(t, store, func(tx registry.Tx) error {
		return errors.Join(
			tx.PutTenant(acme, registry.ReservationMetadata{}),
			tx.PutTenant(globex, registry.ReservationMetadata{}),
			tx.PutAddressSpace(acmeCorp, registry.ReservationMetadata{}),
			tx.PutAddressSpace(acmeLab, registry.ReservationMetadata{}),
			tx.PutAddressSpace(globexCorp, registry.ReservationMetadata{}),
		)
	})
}

func runSpaces(t *testing.T, newStore NewStore) {
	t.Helper()
	for _, testCase := range []struct {
		name string
		run  func(*testing.T, registry.Store)
	}{
		{"round trip", spacesRoundTrip},
		{"no tenants", spacesNone},
		{"default tenant is implicit", spacesDefaultTenant},
		{"equal CIDRs stay apart", spacesEqualCIDRs},
		{"metadata keeps contents", spacesMetadata},
		{"containers must exist", spacesContainment},
		{"a site ID maps once", spacesSiteIDOnce},
		{"deletes", spacesDeletes},
		{"read your writes", spacesReadYourWrites},
		{"rollback", spacesRollback},
		{"rehearsal", spacesRehearsal},
	} {
		t.Run("spaces/"+testCase.name, func(t *testing.T) {
			t.Parallel()
			testCase.run(t, newStore(t))
		})
	}
}

func spacesRoundTrip(t *testing.T, store registry.Store) {
	t.Helper()
	metadata := registry.ReservationMetadata{Owner: netops, Description: "d", Ticket: "T-1"}
	external := registry.PoolEntry{
		Site: chicago, ReservationMetadata: metadata, Usage: registry.UsageExternal,
	}
	update(t, store, func(tx registry.Tx) error {
		return errors.Join(
			tx.PutTenant(acme, metadata),
			tx.PutAddressSpace(acmeCorp, metadata),
			tx.PutSiteMapping(acmeCorp, "3", boston),
			tx.PutSiteMapping(acmeCorp, "4", chicago),
			tx.PutSubnetPool(acmeCorp, sharedCIDR, routed(boston)),
			tx.PutSubnetPool(acmeCorp, otherCIDR, external),
			tx.PutSubnetPool(registry.SpaceRef{}, "10.9.0.0/16", external),
		)
	})
	want := map[string]registry.TenantEntry{acme: {
		ReservationMetadata: metadata,
		Spaces: map[string]registry.SpaceEntry{corp: {
			ReservationMetadata: metadata,
			Sites:               map[string]string{"3": boston, "4": chicago},
			Pools:               map[string]registry.PoolEntry{sharedCIDR: routed(boston), otherCIDR: external},
		}},
	}}
	if got := tenants(t, store); !reflect.DeepEqual(got, want) {
		t.Errorf("tenants = %+v, want %+v", got, want)
	}
	view(t, store, func(snap registry.Snapshot) error {
		pools, err := snap.SubnetPools(registry.SpaceRef{})
		if pools["10.9.0.0/16"] != external {
			t.Errorf("default-space pool = %+v, want %+v", pools["10.9.0.0/16"], external)
		}
		return err
	})
}

func spacesNone(t *testing.T, store registry.Store) {
	t.Helper()
	seedSiteID(t, store)
	if got := tenants(t, store); len(got) != 0 {
		t.Errorf("tenants = %+v, want none", got)
	}
	if got := poolSites(t, store, acmeCorp); len(got) != 0 {
		t.Errorf("pools of an absent space = %v, want none", got)
	}
	view(t, store, func(snap registry.Snapshot) error {
		_, exists, err := snap.Tenant(acme)
		if exists {
			t.Error("an absent tenant was reported present")
		}
		return err
	})
}

func spacesDefaultTenant(t *testing.T, store registry.Store) {
	t.Helper()
	update(t, store, func(tx registry.Tx) error {
		return errors.Join(
			tx.PutAddressSpace(defaultCorp, registry.ReservationMetadata{}),
			tx.PutSubnetPool(defaultCorp, sharedCIDR, routed(boston)),
		)
	})
	got := tenants(t, store)
	if len(got) != 1 || len(got[registry.DefaultTenant].Spaces) != 1 {
		t.Errorf("tenants = %+v, want one space of the default tenant", got)
	}
	if pools := poolSites(t, store, registry.SpaceRef{}); len(pools) != 0 {
		t.Errorf("default-space pools = %v, want none", pools)
	}
}

func spacesEqualCIDRs(t *testing.T, store registry.Store) {
	t.Helper()
	seedSpaces(t, store)
	refs := map[string]registry.SpaceRef{
		"tailnet-site": {}, "corp-site": acmeCorp, "lab-site": acmeLab, "globex-site": globexCorp,
	}
	update(t, store, func(tx registry.Tx) error {
		for site, ref := range refs {
			if err := tx.PutSubnetPool(ref, sharedCIDR, routed(site)); err != nil {
				return err
			}
		}
		return nil
	})
	for site, ref := range refs {
		if got := poolSites(t, store, ref); !reflect.DeepEqual(got, map[string]string{sharedCIDR: site}) {
			t.Errorf("pools of %+v = %v, want only %s", ref, got, site)
		}
	}
	update(t, store, func(tx registry.Tx) error {
		removed, err := tx.DeleteSubnetPool(acmeCorp, sharedCIDR)
		if !removed {
			t.Error("the pool was not removed")
		}
		return err
	})
	for site, ref := range refs {
		want := 1
		if ref == acmeCorp {
			want = 0
		}
		if got := poolSites(t, store, ref); len(got) != want {
			t.Errorf("after the delete, pools of %s = %v, want %d", site, got, want)
		}
	}
}

func spacesMetadata(t *testing.T, store registry.Store) {
	t.Helper()
	seedSpaces(t, store)
	update(t, store, func(tx registry.Tx) error {
		return errors.Join(
			tx.PutSiteMapping(acmeCorp, "3", boston),
			tx.PutSubnetPool(acmeCorp, sharedCIDR, routed(boston)),
		)
	})
	first := registry.ReservationMetadata{Owner: netops, Ticket: "T-1"}
	second := registry.ReservationMetadata{Owner: "bob", Description: "new"}
	for _, metadata := range []registry.ReservationMetadata{first, second, {}} {
		update(t, store, func(tx registry.Tx) error {
			return errors.Join(tx.PutTenant(acme, metadata), tx.PutAddressSpace(acmeCorp, metadata))
		})
		got := tenants(t, store)[acme]
		space := got.Spaces[corp]
		if got.ReservationMetadata != metadata || space.ReservationMetadata != metadata {
			t.Errorf("metadata = %+v and %+v, want %+v", got.ReservationMetadata, space.ReservationMetadata, metadata)
		}
		if space.Sites["3"] != boston || len(space.Pools) != 1 || len(got.Spaces) != 2 {
			t.Errorf("contents after a metadata change = %+v", got)
		}
	}
}

func spacesContainment(t *testing.T, store registry.Store) {
	t.Helper()
	seedSpaces(t, store)
	absent := registry.SpaceRef{Tenant: nobody, Name: corp}
	unreserved := registry.SpaceRef{Tenant: acme, Name: unknown}
	refusedUpdate(t, store, "a space of an absent tenant", func(tx registry.Tx) error {
		return tx.PutAddressSpace(absent, registry.ReservationMetadata{})
	})
	for _, ref := range []registry.SpaceRef{absent, unreserved} {
		refusedUpdate(t, store, "a pool of an absent space", func(tx registry.Tx) error {
			return tx.PutSubnetPool(ref, sharedCIDR, routed(boston))
		})
		refusedUpdate(t, store, "a mapping of an absent space", func(tx registry.Tx) error {
			return tx.PutSiteMapping(ref, "3", boston)
		})
	}
	if got := tenants(t, store); len(got) != 2 || len(got[acme].Spaces) != 2 {
		t.Errorf("tenants = %+v, want them unchanged", got)
	}
}

func spacesSiteIDOnce(t *testing.T, store registry.Store) {
	t.Helper()
	seedSpaces(t, store)
	update(t, store, func(tx registry.Tx) error {
		return errors.Join(
			tx.PutSiteMapping(acmeCorp, "3", boston),
			tx.PutSiteMapping(acmeCorp, "5", boston),
		)
	})
	for _, ref := range []registry.SpaceRef{acmeLab, globexCorp} {
		refusedUpdate(t, store, "a second mapping of a site ID", func(tx registry.Tx) error {
			return tx.PutSiteMapping(ref, "3", boston)
		})
	}
	got := tenants(t, store)
	want := map[string]string{"3": boston, "5": boston}
	if !reflect.DeepEqual(got[acme].Spaces[corp].Sites, want) || got[globex].Spaces[corp].Sites != nil {
		t.Errorf("tenants = %+v, want only acme corp mapped", got)
	}
	update(t, store, func(tx registry.Tx) error { return tx.PutSiteMapping(acmeCorp, "3", "Cambridge") })
	if site := tenants(t, store)[acme].Spaces[corp].Sites["3"]; site != "Cambridge" {
		t.Errorf("site = %q, want the mapping replaced", site)
	}
}

func spacesDeletes(t *testing.T, store registry.Store) {
	t.Helper()
	seedSpaces(t, store)
	update(t, store, func(tx registry.Tx) error {
		return errors.Join(
			tx.PutSiteMapping(acmeCorp, "3", boston),
			tx.PutSubnetPool(acmeLab, sharedCIDR, routed(boston)),
		)
	})
	for _, ref := range []registry.SpaceRef{acmeCorp, acmeLab} {
		refusedUpdate(t, store, "deleting a space in use", func(tx registry.Tx) error {
			_, err := tx.DeleteAddressSpace(ref)
			return err
		})
	}
	refusedUpdate(t, store, "deleting a tenant in use", func(tx registry.Tx) error {
		_, err := tx.DeleteTenant(acme)
		return err
	})
	assertRemoved(t, store, "absent", false, func(tx registry.Tx) []func() (bool, error) {
		return []func() (bool, error){
			func() (bool, error) { return tx.DeleteTenant(nobody) },
			func() (bool, error) { return tx.DeleteAddressSpace(registry.SpaceRef{Tenant: acme, Name: unknown}) },
			func() (bool, error) { return tx.DeleteAddressSpace(registry.SpaceRef{Tenant: nobody, Name: corp}) },
			func() (bool, error) { return tx.DeleteSiteMapping(acmeCorp, "9") },
			func() (bool, error) { return tx.DeleteSiteMapping(acmeLab, "3") },
			func() (bool, error) { return tx.DeleteSubnetPool(acmeLab, otherCIDR) },
			func() (bool, error) {
				return tx.DeleteSubnetPool(registry.SpaceRef{Tenant: nobody, Name: corp}, sharedCIDR)
			},
		}
	})
	assertRemoved(t, store, "present", true, func(tx registry.Tx) []func() (bool, error) {
		return []func() (bool, error){
			func() (bool, error) { return tx.DeleteSiteMapping(acmeCorp, "3") },
			func() (bool, error) { return tx.DeleteSubnetPool(acmeLab, sharedCIDR) },
			func() (bool, error) { return tx.DeleteAddressSpace(acmeCorp) },
			func() (bool, error) { return tx.DeleteAddressSpace(acmeLab) },
			func() (bool, error) { return tx.DeleteTenant(acme) },
		}
	})
	got := tenants(t, store)
	if _, exists := got[acme]; exists || len(got[globex].Spaces) != 1 {
		t.Errorf("tenants = %+v, want only globex", got)
	}
}

func assertRemoved(
	t *testing.T, store registry.Store, what string, want bool, deletes func(registry.Tx) []func() (bool, error),
) {
	t.Helper()
	update(t, store, func(tx registry.Tx) error {
		for index, run := range deletes(tx) {
			removed, err := run()
			if err != nil {
				return err
			}
			if removed != want {
				t.Errorf("%s delete %d reported removed=%t", what, index, removed)
			}
		}
		return nil
	})
}

func spacesReadYourWrites(t *testing.T, store registry.Store) {
	t.Helper()
	update(t, store, func(tx registry.Tx) error {
		if err := errors.Join(
			tx.PutTenant(acme, registry.ReservationMetadata{Owner: netops}),
			tx.PutAddressSpace(acmeCorp, registry.ReservationMetadata{}),
			tx.PutSiteMapping(acmeCorp, "3", boston),
			tx.PutSubnetPool(acmeCorp, sharedCIDR, routed(boston)),
		); err != nil {
			return err
		}
		tenant, exists, err := tx.Tenant(acme)
		if err != nil {
			return err
		}
		space := tenant.Spaces[corp]
		if !exists || tenant.Owner != netops || space.Sites["3"] != boston ||
			space.Pools[sharedCIDR].Site != boston {
			return errors.New("a write was not visible")
		}
		if removed, delErr := tx.DeleteSiteMapping(acmeCorp, "3"); delErr != nil || !removed {
			return errors.New("delete of a written mapping failed")
		}
		return nil
	})
	if got := tenants(t, store)[acme].Spaces[corp]; got.Sites != nil || len(got.Pools) != 1 {
		t.Errorf("space = %+v, want the pool and no mapping", got)
	}
}

func mutateSpaces(tx registry.Tx) error {
	_, deleteErr := tx.DeleteSubnetPool(acmeCorp, sharedCIDR)
	return errors.Join(
		deleteErr,
		tx.PutTenant("initech", registry.ReservationMetadata{}),
		tx.PutAddressSpace(acmeCorp, registry.ReservationMetadata{Owner: "changed"}),
		tx.PutSiteMapping(acmeCorp, "4", chicago),
		tx.PutSubnetPool(acmeCorp, "10.3.0.0/16", routed(boston)),
		tx.PutSource(acmeCorp, use1, eastSource()),
	)
}

func spacesRollback(t *testing.T, store registry.Store) {
	t.Helper()
	seedSpaces(t, store)
	update(t, store, func(tx registry.Tx) error { return tx.PutSubnetPool(acmeCorp, sharedCIDR, routed(boston)) })
	before := tenants(t, store)
	boom := errors.New("boom")
	err := store.Update(context.Background(), contractTailnet, registry.TxOptions{}, func(tx registry.Tx) error {
		return errors.Join(mutateSpaces(tx), boom)
	})
	if !errors.Is(err, boom) || err.Error() != boom.Error() {
		t.Fatalf("Update error = %v, want only boom", err)
	}
	if got := tenants(t, store); !reflect.DeepEqual(got, before) {
		t.Errorf("tenants = %+v, want %+v", got, before)
	}
}

func spacesRehearsal(t *testing.T, store registry.Store) {
	t.Helper()
	seedSpaces(t, store)
	update(t, store, func(tx registry.Tx) error { return tx.PutSubnetPool(acmeCorp, sharedCIDR, routed(boston)) })
	before := tenants(t, store)
	opts := registry.TxOptions{DryRun: true}
	if err := store.Update(context.Background(), contractTailnet, opts, func(tx registry.Tx) error {
		if err := mutateSpaces(tx); err != nil {
			return err
		}
		tenant, _, err := tx.Tenant(acme)
		if tenant.Spaces[corp].Sites["4"] != chicago {
			t.Error("the rehearsal did not see its own mapping")
		}
		if !tenant.Spaces[corp].Sources[use1].Equal(eastSource()) {
			t.Error("the rehearsal did not see its own source")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got := tenants(t, store); !reflect.DeepEqual(got, before) {
		t.Errorf("tenants = %+v, want %+v", got, before)
	}
}
