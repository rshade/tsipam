package storetest

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/rshade/tsipam/internal/registry"
)

var (
	errAbsentTenant = errors.New("tenant does not exist")
	errAbsentSpace  = errors.New("address space does not exist")
	errTenantInUse  = errors.New("tenant has address spaces")
	errSpaceInUse   = errors.New("address space has pools, site mappings, or sources")
	errDefaultSpace = errors.New("the default space declares no sources")
)

func clonePools(in map[string]registry.PoolEntry) map[string]registry.PoolEntry {
	out := make(map[string]registry.PoolEntry, len(in))
	maps.Copy(out, in)
	return out
}

func cloneTenants(in map[string]registry.TenantEntry) map[string]registry.TenantEntry {
	out := make(map[string]registry.TenantEntry, len(in))
	for name, tenant := range in {
		spaces := make(map[string]registry.SpaceEntry, len(tenant.Spaces))
		for spaceName, space := range tenant.Spaces {
			space.Sites = cloneStrings(space.Sites)
			space.Pools = clonePools(space.Pools)
			space.Sources = registry.CloneSources(space.Sources)
			spaces[spaceName] = space
		}
		tenant.Spaces = spaces
		out[name] = tenant
	}
	return out
}

func (t *memTx) Tenants() ([]string, error) {
	return slices.Sorted(maps.Keys(t.reg.tenants)), nil
}

func (t *memTx) Tenant(name string) (registry.TenantEntry, bool, error) {
	tenant, exists := t.reg.tenants[name]
	return tenant, exists, nil
}

func (t *memTx) space(ref registry.SpaceRef) (registry.SpaceEntry, bool) {
	space, exists := t.reg.tenants[ref.Tenant].Spaces[ref.Name]
	return space, exists
}

func (t *memTx) pools(ref registry.SpaceRef) (map[string]registry.PoolEntry, bool) {
	if ref.IsDefault() {
		return t.reg.subnetPools, true
	}
	space, exists := t.space(ref)
	return space.Pools, exists
}

func (t *memTx) PutTenant(name string, metadata registry.ReservationMetadata) error {
	tenant, exists := t.reg.tenants[name]
	before := scopeValue(tenant.ReservationMetadata, exists)
	if !exists {
		tenant.Spaces = map[string]registry.SpaceEntry{}
	}
	tenant.ReservationMetadata = metadata
	t.reg.tenants[name] = tenant
	t.record(registry.Event{
		Kind: registry.MapTenants, Key: name, Before: before, After: scopeValue(metadata, true),
	}, registry.ActionReserve)
	return nil
}

func (t *memTx) DeleteTenant(name string) (bool, error) {
	tenant, exists := t.reg.tenants[name]
	if !exists {
		return false, nil
	}
	if len(tenant.Spaces) > 0 {
		return false, errTenantInUse
	}
	delete(t.reg.tenants, name)
	t.record(registry.Event{
		Kind: registry.MapTenants, Key: name, Before: scopeValue(tenant.ReservationMetadata, true),
	}, registry.ActionRelease)
	return true, nil
}

func (t *memTx) PutAddressSpace(ref registry.SpaceRef, metadata registry.ReservationMetadata) error {
	tenant, exists := t.reg.tenants[ref.Tenant]
	if !exists {
		if ref.Tenant != registry.DefaultTenant {
			return errAbsentTenant
		}
		tenant.Spaces = map[string]registry.SpaceEntry{}
		t.reg.tenants[ref.Tenant] = tenant
	}
	space, exists := tenant.Spaces[ref.Name]
	before := scopeValue(space.ReservationMetadata, exists)
	if !exists {
		space.Sites = map[string]string{}
		space.Pools = map[string]registry.PoolEntry{}
		space.Sources = map[string]registry.SourceEntry{}
	}
	space.ReservationMetadata = metadata
	tenant.Spaces[ref.Name] = space
	t.record(registry.Event{
		Kind: registry.MapAddressSpaces, Key: ref.Name, Tenant: ref.EventTenant(),
		Before: before, After: scopeValue(metadata, true),
	}, registry.ActionReserve)
	return nil
}

func (t *memTx) DeleteAddressSpace(ref registry.SpaceRef) (bool, error) {
	space, exists := t.space(ref)
	if !exists {
		return false, nil
	}
	if len(space.Pools) > 0 || len(space.Sites) > 0 || len(space.Sources) > 0 {
		return false, errSpaceInUse
	}
	delete(t.reg.tenants[ref.Tenant].Spaces, ref.Name)
	t.record(registry.Event{
		Kind: registry.MapAddressSpaces, Key: ref.Name, Tenant: ref.EventTenant(),
		Before: scopeValue(space.ReservationMetadata, true),
	}, registry.ActionRelease)
	return true, nil
}

func (t *memTx) PutSiteMapping(ref registry.SpaceRef, id, site string) error {
	space, exists := t.space(ref)
	if !exists {
		return errAbsentSpace
	}
	for tenantName, tenant := range t.reg.tenants {
		for spaceName, other := range tenant.Spaces {
			owner := registry.SpaceRef{Tenant: tenantName, Name: spaceName}
			if _, mapped := other.Sites[id]; mapped && owner != ref {
				return fmt.Errorf("site ID %s is already mapped", id)
			}
		}
	}
	prior, existed := space.Sites[id]
	space.Sites[id] = site
	t.record(registry.Event{
		Kind: registry.MapSiteMappings, Key: id, Tenant: ref.EventTenant(), Space: ref.Name,
		Before: deviceValue(prior, existed), After: deviceValue(site, true),
	}, registry.ActionMap)
	return nil
}

func (t *memTx) DeleteSiteMapping(ref registry.SpaceRef, id string) (bool, error) {
	space, _ := t.space(ref)
	prior, exists := space.Sites[id]
	if !exists {
		return false, nil
	}
	delete(space.Sites, id)
	t.record(registry.Event{
		Kind: registry.MapSiteMappings, Key: id, Tenant: ref.EventTenant(), Space: ref.Name,
		Before: deviceValue(prior, true),
	}, registry.ActionUnmap)
	return true, nil
}

func (t *memTx) PutSource(ref registry.SpaceRef, name string, entry registry.SourceEntry) error {
	if ref.IsDefault() {
		return errDefaultSpace
	}
	space, exists := t.space(ref)
	if !exists {
		return errAbsentSpace
	}
	prior, existed := space.Sources[name]
	entry.Settings = maps.Clone(entry.Settings)
	space.Sources[name] = entry
	t.record(registry.Event{
		Kind: registry.MapSources, Key: name, Tenant: ref.EventTenant(), Space: ref.Name,
		Before: sourceValue(prior, existed), After: sourceValue(entry, true),
	}, registry.ActionReserve)
	return nil
}

func (t *memTx) DeleteSource(ref registry.SpaceRef, name string) (bool, error) {
	space, _ := t.space(ref)
	prior, exists := space.Sources[name]
	if !exists {
		return false, nil
	}
	delete(space.Sources, name)
	t.record(registry.Event{
		Kind: registry.MapSources, Key: name, Tenant: ref.EventTenant(), Space: ref.Name,
		Before: sourceValue(prior, true),
	}, registry.ActionRelease)
	return true, nil
}

func sourceValue(entry registry.SourceEntry, exists bool) *registry.EventValue {
	if !exists {
		return nil
	}
	return &registry.EventValue{Target: entry.Type, Settings: maps.Clone(entry.Settings)}
}

func scopeValue(metadata registry.ReservationMetadata, exists bool) *registry.EventValue {
	if !exists {
		return nil
	}
	return &registry.EventValue{ReservationMetadata: metadata}
}

func poolValue(entry registry.PoolEntry, exists bool) *registry.EventValue {
	value := entryValue(entry.Entry, exists)
	if value != nil {
		value.Usage = entry.Usage
	}
	return value
}

func addTenantIdentities(tenants map[string]registry.TenantEntry, out *registry.Identities) {
	for tenantName, tenant := range tenants {
		out.Tenants = append(out.Tenants, tenantName)
		out.Owners = append(out.Owners, tenant.Owner)
		for spaceName, space := range tenant.Spaces {
			out.Spaces = append(out.Spaces, spaceName)
			out.Owners = append(out.Owners, space.Owner)
			for _, site := range space.Sites {
				out.Sites = append(out.Sites, site)
			}
			addPoolIdentities(space.Pools, out)
			for sourceName, source := range space.Sources {
				out.Sources = append(out.Sources, sourceName)
				out.SettingValues = append(out.SettingValues,
					registry.IdentitySettingValues(source.Type, source.Settings)...)
			}
		}
	}
}

func addPoolIdentities(pools map[string]registry.PoolEntry, out *registry.Identities) {
	for cidr, entry := range pools {
		out.CIDRs = append(out.CIDRs, cidr)
		out.Sites = append(out.Sites, entry.Site)
		out.Owners = append(out.Owners, entry.Owner)
	}
}
