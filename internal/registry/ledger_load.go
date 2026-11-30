package registry

import (
	"context"
	"fmt"
	"maps"
	"slices"
)

// LoadForPlanning reads the maps plan and check compare. It does not create
// a missing registry. UDP-port validation stays isolated from this read. A space
// that maps a site ID which is not reserved is an error: its routes could not be
// told from drift.
func (l *Ledger) LoadForPlanning(ctx context.Context, tailnet string) (Allocations, error) {
	var out Allocations
	err := l.store.View(ctx, tailnet, TxOptions{Require: []MapKind{
		MapSiteIDs, MapSubnetPools, MapServiceAddresses, MapTenants,
	}}, func(snap Snapshot) error {
		var readErr error
		if out.SiteIDs, readErr = snap.SiteIDs(); readErr != nil {
			return readErr
		}
		if out.ServiceAddresses, readErr = snap.ServiceAddresses(); readErr != nil {
			return readErr
		}
		if readErr = loadPools(snap, &out); readErr != nil {
			return readErr
		}
		return checkMappings(out)
	})
	if err != nil {
		return Allocations{}, err
	}
	return out, nil
}

// LoadPools reads the subnet pools of every space. It reads no site-ID map, so
// a malformed one does not block it.
func (l *Ledger) LoadPools(ctx context.Context, tailnet string) (Allocations, error) {
	var out Allocations
	err := l.store.View(ctx, tailnet, TxOptions{Require: []MapKind{
		MapSubnetPools, MapTenants,
	}}, func(snap Snapshot) error {
		return loadPools(snap, &out)
	})
	if err != nil {
		return Allocations{}, err
	}
	return out, nil
}

func loadPools(snap Snapshot, out *Allocations) error {
	var err error
	if out.SubnetPools, err = snap.SubnetPools(SpaceRef{}); err != nil {
		return err
	}
	names, err := snap.Tenants()
	if err != nil {
		return err
	}
	out.Tenants = make(map[string]TenantEntry, len(names))
	for _, name := range names {
		tenant, _, tenantErr := snap.Tenant(name)
		if tenantErr != nil {
			return tenantErr
		}
		out.Tenants[name] = tenant
	}
	return nil
}

func checkMappings(allocations Allocations) error {
	for _, tenantName := range slices.Sorted(maps.Keys(allocations.Tenants)) {
		spaces := allocations.Tenants[tenantName].Spaces
		for _, spaceName := range slices.Sorted(maps.Keys(spaces)) {
			for id := range spaces[spaceName].Sites {
				if _, reserved := allocations.SiteIDs[id]; !reserved {
					return fmt.Errorf(
						"space %q of tenant %q maps site ID %s, which is not reserved", spaceName, tenantName, id,
					)
				}
			}
		}
	}
	return nil
}
