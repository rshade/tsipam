package sqlitestore

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/rshade/tsipam/internal/registry"
)

// Tenants includes a tenant that only an orphan row names, so that a caller who
// reads every tenant meets the orphan.
func (s *snapshot) Tenants() ([]string, error) {
	var names []string
	err := s.each(`SELECT name FROM tenants WHERE tailnet_id = ?1
		UNION SELECT tenant FROM address_spaces WHERE tailnet_id = ?1
		UNION SELECT tenant FROM space_sites WHERE tailnet_id = ?1
		UNION SELECT tenant FROM space_pools WHERE tailnet_id = ?1
		UNION SELECT tenant FROM space_sources WHERE tailnet_id = ?1
		ORDER BY 1`, func(rows *sql.Rows) error {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		if err := registry.ValidateStoredTenantName(name); err != nil {
			return invalidKey("tenant", name, err)
		}
		names = append(names, name)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return names, nil
}

func (s *snapshot) Tenant(name string) (registry.TenantEntry, bool, error) {
	tenant, exists, err := s.loadTenant(name)
	if err != nil {
		return registry.TenantEntry{}, false, &registry.InvalidTenantError{
			Err:    fmt.Errorf("tenant %q: %w", name, err),
			Claims: s.claimedSiteIDs(name),
		}
	}
	return tenant, exists, nil
}

// claimedSiteIDs reads, as far as it can, the site IDs the spaces of a tenant
// that failed to load map, so that releasing one is still refused. An ID that
// does not normalize is skipped: only a readable ID can be released. A failed
// read keeps the claims read so far; the tenant's own error is the one reported.
func (s *snapshot) claimedSiteIDs(tenant string) map[string][]string {
	claims := map[string][]string{}
	const query = `SELECT space, site_id FROM space_sites WHERE tailnet_id = ? AND tenant = ?`
	_ = s.each(query, func(rows *sql.Rows) error {
		var (
			space string
			key   int64
		)
		if err := rows.Scan(&space, &key); err != nil {
			return err
		}
		if id, err := registry.NormalizeSiteID(strconv.FormatInt(key, 10)); err == nil {
			claims[space] = append(claims[space], id)
		}
		return nil
	}, tenant)
	return claims
}

func (s *snapshot) loadTenant(name string) (registry.TenantEntry, bool, error) {
	tenant := registry.TenantEntry{Spaces: map[string]registry.SpaceEntry{}}
	exists := false
	err := s.each(`SELECT owner, description, ticket, reserved_at
		FROM tenants WHERE tailnet_id = ? AND name = ?`, func(rows *sql.Rows) error {
		exists = true
		var metadata nullMetadata
		if err := rows.Scan(metadata.targets()...); err != nil {
			return err
		}
		tenant.ReservationMetadata = metadata.value()
		return validateMetadata(tenant.ReservationMetadata)
	}, name)
	if err != nil {
		return tenant, false, err
	}
	for _, load := range []func(string, map[string]registry.SpaceEntry) error{
		s.loadSpaces, s.loadSpaceSites, s.loadSpacePools, s.loadSpaceSources,
	} {
		if err = load(name, tenant.Spaces); err != nil {
			return tenant, false, err
		}
	}
	if !exists && len(tenant.Spaces) > 0 {
		return tenant, false, errors.New("an address space names a tenant that does not exist")
	}
	return tenant, exists, nil
}

func (s *snapshot) loadSpaces(tenant string, spaces map[string]registry.SpaceEntry) error {
	return s.each(`SELECT name, owner, description, ticket, reserved_at
		FROM address_spaces WHERE tailnet_id = ? AND tenant = ?`, func(rows *sql.Rows) error {
		var (
			name     string
			metadata nullMetadata
		)
		if err := rows.Scan(append([]any{&name}, metadata.targets()...)...); err != nil {
			return err
		}
		if err := registry.ValidateStoredSpaceName(name); err != nil {
			return invalidKey("space", name, err)
		}
		entry := registry.SpaceEntry{
			ReservationMetadata: metadata.value(),
			Sites:               map[string]string{},
			Pools:               map[string]registry.PoolEntry{},
			Sources:             map[string]registry.SourceEntry{},
		}
		if err := validateMetadata(entry.ReservationMetadata); err != nil {
			return fmt.Errorf("space %q: %w", name, err)
		}
		spaces[name] = entry
		return nil
	}, tenant)
}

func (s *snapshot) loadSpaceSites(tenant string, spaces map[string]registry.SpaceEntry) error {
	return s.each(`SELECT space, site_id, site
		FROM space_sites WHERE tailnet_id = ? AND tenant = ?`, func(rows *sql.Rows) error {
		var (
			space, site string
			key         int64
		)
		if err := rows.Scan(&space, &key, &site); err != nil {
			return err
		}
		id, err := registry.NormalizeSiteID(strconv.FormatInt(key, 10))
		if err != nil {
			return invalidKey("site ID", strconv.FormatInt(key, 10), err)
		}
		entry, exists := spaces[space]
		if !exists {
			return fmt.Errorf("site ID %s is mapped in space %q, which does not exist", id, space)
		}
		if err = validateLabel(site, registry.NormalizeSiteName); err != nil {
			return fmt.Errorf("space %q: site ID %s: %w", space, id, err)
		}
		entry.Sites[id] = site
		return nil
	}, tenant)
}

func (s *snapshot) loadSpacePools(tenant string, spaces map[string]registry.SpaceEntry) error {
	return s.each(`SELECT space, `+poolColumns+`
		FROM space_pools WHERE tailnet_id = ? AND tenant = ?`, func(rows *sql.Rows) error {
		var space string
		cidr, pool, err := scanPool(rows, &space)
		if err != nil {
			return fmt.Errorf("space %q: %w", space, err)
		}
		entry, exists := spaces[space]
		if !exists {
			return fmt.Errorf("subnet CIDR %s is in space %q, which does not exist", cidr, space)
		}
		entry.Pools[cidr] = pool
		return nil
	}, tenant)
}

func (s *snapshot) spacePools(ref registry.SpaceRef) (map[string]registry.PoolEntry, error) {
	tenant, _, err := s.Tenant(ref.Tenant)
	if err != nil {
		return nil, err
	}
	return tenant.Spaces[ref.Name].Pools, nil
}

func (s *snapshot) allTenants() error {
	names, err := s.Tenants()
	if err != nil {
		return err
	}
	for _, name := range names {
		if _, _, err = s.Tenant(name); err != nil {
			return err
		}
	}
	return nil
}
