package sqlitestore

import (
	"cmp"
	"errors"
	"slices"

	"github.com/rshade/tsipam/internal/registry"
)

var (
	errAbsentTenant = errors.New("tenant does not exist")
	errAbsentSpace  = errors.New("address space does not exist")
	errTenantInUse  = errors.New("tenant has address spaces")
	errSpaceInUse   = errors.New("address space has pools, site mappings, or sources")
)

func (t *writeTx) PutTenant(name string, metadata registry.ReservationMetadata) error {
	tenant, exists, err := t.Tenant(name)
	if err != nil {
		return err
	}
	if err = t.writeTenant(name, metadata, exists); err != nil {
		return err
	}
	return t.record(registry.Event{
		Kind: registry.MapTenants, Key: name,
		Before: scopeValue(tenant.ReservationMetadata, exists), After: scopeValue(metadata, true),
	}, registry.ActionReserve)
}

func (t *writeTx) writeTenant(name string, metadata registry.ReservationMetadata, exists bool) error {
	query := `INSERT INTO tenants (owner, description, ticket, reserved_at, tailnet_id, name)
		VALUES (?, ?, ?, ?, ?, ?)`
	if exists {
		query = `UPDATE tenants SET owner = ?, description = ?, ticket = ?, reserved_at = ?
			WHERE tailnet_id = ? AND name = ?`
	}
	return t.exec(query, append(metadataArgs(metadata), t.tailnetID, name)...)
}

func (t *writeTx) DeleteTenant(name string) (bool, error) {
	tenant, exists, err := t.Tenant(name)
	if err != nil {
		return false, undetermined("tenant "+name, err)
	}
	if !exists {
		return false, nil
	}
	if len(tenant.Spaces) > 0 {
		return false, errTenantInUse
	}
	if err = t.exec(`DELETE FROM tenants WHERE tailnet_id = ? AND name = ?`, t.tailnetID, name); err != nil {
		return false, err
	}
	return t.recordRelease(registry.Event{
		Kind: registry.MapTenants, Key: name, Before: scopeValue(tenant.ReservationMetadata, true),
	})
}

func (t *writeTx) PutAddressSpace(ref registry.SpaceRef, metadata registry.ReservationMetadata) error {
	tenant, tenantExists, err := t.Tenant(ref.Tenant)
	if err != nil {
		return err
	}
	if !tenantExists {
		if ref.Tenant != registry.DefaultTenant {
			return errAbsentTenant
		}
		// The default tenant is implicit, so adding its row is no event.
		if err = t.writeTenant(ref.Tenant, registry.ReservationMetadata{}, false); err != nil {
			return err
		}
	}
	existing, exists := tenant.Spaces[ref.Name]
	query := `INSERT INTO address_spaces (owner, description, ticket, reserved_at, tailnet_id, tenant, name)
		VALUES (?, ?, ?, ?, ?, ?, ?)`
	if exists {
		query = `UPDATE address_spaces SET owner = ?, description = ?, ticket = ?, reserved_at = ?
			WHERE tailnet_id = ? AND tenant = ? AND name = ?`
	}
	if err = t.exec(query, append(metadataArgs(metadata), t.tailnetID, ref.Tenant, ref.Name)...); err != nil {
		return err
	}
	return t.record(registry.Event{
		Kind: registry.MapAddressSpaces, Key: ref.Name, Tenant: ref.EventTenant(),
		Before: scopeValue(existing.ReservationMetadata, exists), After: scopeValue(metadata, true),
	}, registry.ActionReserve)
}

func (t *writeTx) DeleteAddressSpace(ref registry.SpaceRef) (bool, error) {
	space, exists, err := t.space(ref)
	if err != nil {
		return false, undetermined("space "+ref.Name, err)
	}
	if !exists {
		return false, nil
	}
	if len(space.Pools) > 0 || len(space.Sites) > 0 || len(space.Sources) > 0 {
		return false, errSpaceInUse
	}
	if err = t.exec(`DELETE FROM address_spaces WHERE tailnet_id = ? AND tenant = ? AND name = ?`,
		t.tailnetID, ref.Tenant, ref.Name,
	); err != nil {
		return false, err
	}
	return t.recordRelease(registry.Event{
		Kind: registry.MapAddressSpaces, Key: ref.Name, Tenant: ref.EventTenant(),
		Before: scopeValue(space.ReservationMetadata, true),
	})
}

func (t *writeTx) PutSiteMapping(ref registry.SpaceRef, id, site string) error {
	space, exists, err := t.space(ref)
	if err != nil {
		return err
	}
	if !exists {
		return errAbsentSpace
	}
	prior, mapped := space.Sites[id]
	query := `INSERT INTO space_sites (site, tailnet_id, site_id, tenant, space) VALUES (?, ?, ?, ?, ?)`
	if mapped {
		query = `UPDATE space_sites SET site = ?
			WHERE tailnet_id = ? AND site_id = ? AND tenant = ? AND space = ?`
	}
	if err = t.exec(query, site, t.tailnetID, id, ref.Tenant, ref.Name); err != nil {
		return err
	}
	return t.record(registry.Event{
		Kind: registry.MapSiteMappings, Key: id, Tenant: ref.EventTenant(), Space: ref.Name,
		Before: deviceValue(prior, mapped), After: deviceValue(site, true),
	}, registry.ActionMap)
}

func (t *writeTx) DeleteSiteMapping(ref registry.SpaceRef, id string) (bool, error) {
	space, _, err := t.space(ref)
	if err != nil {
		return false, undetermined("site mapping "+id, err)
	}
	prior, mapped := space.Sites[id]
	if !mapped {
		return false, nil
	}
	if err = t.exec(`DELETE FROM space_sites WHERE tailnet_id = ? AND site_id = ?`, t.tailnetID, id); err != nil {
		return false, err
	}
	if err = t.record(registry.Event{
		Kind: registry.MapSiteMappings, Key: id, Tenant: ref.EventTenant(), Space: ref.Name,
		Before: deviceValue(prior, true),
	}, registry.ActionUnmap); err != nil {
		return false, err
	}
	return true, nil
}

func (t *writeTx) space(ref registry.SpaceRef) (registry.SpaceEntry, bool, error) {
	tenant, _, err := t.Tenant(ref.Tenant)
	if err != nil {
		return registry.SpaceEntry{}, false, err
	}
	space, exists := tenant.Spaces[ref.Name]
	return space, exists, nil
}

// poolTable is where the pools of one space are stored, and the columns and
// values that select that space.
type poolTable struct {
	name    string
	columns string
	where   string
	scope   []any
}

func (t *writeTx) poolTable(ref registry.SpaceRef) poolTable {
	if ref.IsDefault() {
		return poolTable{
			name: tableSubnetPools, columns: "tailnet_id", where: "tailnet_id = ?", scope: []any{t.tailnetID},
		}
	}
	return poolTable{
		name:    tableSpacePools,
		columns: "tailnet_id, tenant, space",
		where:   "tailnet_id = ? AND tenant = ? AND space = ?",
		scope:   []any{t.tailnetID, ref.Tenant, ref.Name},
	}
}

func (t *writeTx) PutSubnetPool(ref registry.SpaceRef, cidr string, entry registry.PoolEntry) error {
	entries, err := t.SubnetPools(ref)
	if err != nil {
		return err
	}
	if !ref.IsDefault() {
		if _, present, spaceErr := t.space(ref); spaceErr != nil || !present {
			return cmp.Or(spaceErr, errAbsentSpace)
		}
	}
	prior, exists := entries[cidr]
	table := t.poolTable(ref)
	args := slices.Concat(
		[]any{entry.Site, nullable(entry.Usage)}, metadataArgs(entry.ReservationMetadata), table.scope, []any{cidr},
	)
	query := `UPDATE ` + table.name + ` SET site = ?, usage = ?, owner = ?, description = ?, ticket = ?,
		reserved_at = ? WHERE ` + table.where + ` AND cidr = ?`
	if !exists {
		pool, rangeErr := rangeOf(cidr)
		if rangeErr != nil {
			return rangeErr
		}
		args = append(args, pool.family, pool.start, pool.end)
		query = `INSERT INTO ` + table.name + ` (site, usage, owner, description, ticket, reserved_at, ` +
			table.columns + `, cidr, family, range_start, range_end) VALUES (` + placeholders(len(args)) + `)`
	}
	if err = t.exec(query, args...); err != nil {
		return err
	}
	return t.record(registry.Event{
		Kind: registry.MapSubnetPools, Key: cidr, Tenant: ref.EventTenant(), Space: ref.Name,
		Before: poolValue(prior, exists), After: poolValue(entry, true),
	}, registry.ActionReserve)
}

func (t *writeTx) DeleteSubnetPool(ref registry.SpaceRef, cidr string) (bool, error) {
	entries, err := t.SubnetPools(ref)
	if err != nil {
		return false, undetermined("subnet CIDR "+cidr, err)
	}
	prior, exists := entries[cidr]
	if !exists {
		return false, nil
	}
	table := t.poolTable(ref)
	query := `DELETE FROM ` + table.name + ` WHERE ` + table.where + ` AND cidr = ?`
	if err = t.exec(query, append(table.scope, cidr)...); err != nil {
		return false, err
	}
	return t.recordRelease(registry.Event{
		Kind: registry.MapSubnetPools, Key: cidr, Tenant: ref.EventTenant(), Space: ref.Name,
		Before: poolValue(prior, true),
	})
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
