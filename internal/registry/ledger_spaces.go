package registry

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"

	"github.com/rshade/tsipam/internal/addrplan"
)

const (
	kindTenant = "tenant"
	kindSpace  = "space"
)

// TenantListing is one tenant returned by ListTenants.
type TenantListing struct {
	ReservationMetadata

	Name       string
	SpaceCount int
}

// SpaceListing is one space returned by ListSpaces.
type SpaceListing struct {
	ReservationMetadata

	Space     SpaceRef
	PoolCount int
	Mappings  []SiteMapping
}

// SiteMapping is one site ID a space maps. PoolCount counts the IPv4 pools of
// the site, so that a mapping that reaches none stands out.
type SiteMapping struct {
	SiteID    string
	Site      string
	PoolCount int
}

// ReserveTenant adds a tenant, creating the registry when it is absent.
func (l *Ledger) ReserveTenant(
	ctx context.Context, tailnet, name string, metadata ReservationMetadata,
) (string, ReservationMetadata, bool, error) {
	name, err := namedTenant(name)
	if err != nil {
		return "", ReservationMetadata{}, false, err
	}
	metadata, changed, err := l.reserveScope(ctx, tailnet, true, "reserving tenant "+name, kindTenant, metadata,
		func(tx Tx) (scopeState, error) {
			names, readErr := tx.Tenants()
			if readErr != nil {
				return scopeState{}, readErr
			}
			tenant, exists, readErr := tx.Tenant(name)
			return scopeState{
				name: name, siblings: names, existing: tenant.ReservationMetadata, exists: exists,
			}, readErr
		},
		func(tx Tx, resolved ReservationMetadata) error { return tx.PutTenant(name, resolved) },
	)
	if err != nil {
		return "", ReservationMetadata{}, false, err
	}
	return name, metadata, changed, nil
}

// ReserveSpace adds a space to its tenant. In the default tenant it creates the
// registry when it is absent.
func (l *Ledger) ReserveSpace(
	ctx context.Context, tailnet string, space SpaceRef, metadata ReservationMetadata,
) (ReservationMetadata, bool, error) {
	if err := namedSpace(space); err != nil {
		return ReservationMetadata{}, false, err
	}
	return l.reserveScope(
		ctx, tailnet, space.Tenant == DefaultTenant, "reserving space "+space.Name, kindSpace, metadata,
		func(tx Tx) (scopeState, error) {
			tenant, readErr := knownTenant(tx, space.Tenant)
			if readErr != nil {
				return scopeState{}, readErr
			}
			existing, exists := tenant.Spaces[space.Name]
			return scopeState{
				name: space.Name, siblings: slices.Sorted(maps.Keys(tenant.Spaces)),
				existing: existing.ReservationMetadata, exists: exists,
			}, nil
		},
		func(tx Tx, resolved ReservationMetadata) error { return tx.PutAddressSpace(space, resolved) },
	)
}

// scopeState is what a reserve finds at a tenant's or space's name.
type scopeState struct {
	name     string
	siblings []string
	existing ReservationMetadata
	exists   bool
}

func (l *Ledger) reserveScope(
	ctx context.Context,
	tailnet string,
	create bool,
	prefix, kind string,
	metadata ReservationMetadata,
	read func(Tx) (scopeState, error),
	put func(Tx, ReservationMetadata) error,
) (ReservationMetadata, bool, error) {
	metadata, err := normalizeMetadata(metadata)
	if err != nil {
		return ReservationMetadata{}, false, err
	}
	var (
		resolved ReservationMetadata
		changed  bool
		event    string
	)
	err = l.store.Update(l.after(ctx, &event), tailnet, TxOptions{
		CreateIfMissing: create, Action: ActionReserve, Now: l.now,
	}, func(tx Tx) error {
		state, readErr := read(tx)
		if readErr != nil {
			return readErr
		}
		if caseErr := checkCaseVariant(kind, state); caseErr != nil {
			return caseErr
		}
		resolved = resolveReservationMetadata(state.existing, state.exists, metadata, l.now)
		if state.exists && resolved == state.existing {
			event = kind + " already present"
			return nil
		}
		if putErr := put(tx, resolved); putErr != nil {
			return fmt.Errorf("%s: %w", prefix, putErr)
		}
		changed = true
		event = kind + " written"
		return nil
	})
	if err = wrapCommit(err, "%s: %w", prefix); err != nil {
		return ReservationMetadata{}, false, err
	}
	return resolved, changed, nil
}

func checkCaseVariant(kind string, state scopeState) error {
	for _, sibling := range state.siblings {
		if sibling != state.name && strings.EqualFold(sibling, state.name) {
			return &NameCollisionError{Kind: kind, Name: state.name, Existing: sibling}
		}
	}
	return nil
}

// ReleaseTenant removes a tenant that has no space. An absent one is a no-op.
func (l *Ledger) ReleaseTenant(ctx context.Context, tailnet, name string) (string, bool, error) {
	return l.ReleaseTenantMatching(ctx, tailnet, name, "")
}

// ReleaseTenantMatching is ReleaseTenant that refuses, with a StaleError, a
// stored tenant whose metadata fingerprint is not ifMatch.
func (l *Ledger) ReleaseTenantMatching(ctx context.Context, tailnet, name, ifMatch string) (string, bool, error) {
	name, err := namedTenant(name)
	if err != nil {
		return "", false, err
	}
	changed, err := l.release(ctx, tailnet, "releasing tenant "+name, kindTenant, func(tx Tx) (bool, error) {
		tenant, exists, readErr := tx.Tenant(name)
		if readErr != nil {
			return false, readErr
		}
		if exists {
			stored := TenantFingerprint(name, tenant.ReservationMetadata)
			if matchErr := matches(ifMatch, stored, fmt.Sprintf("tenant %q", name)); matchErr != nil {
				return false, matchErr
			}
		}
		if len(tenant.Spaces) > 0 {
			return false, &InUseError{
				Subject: fmt.Sprintf("tenant %q", name),
				Reason:  fmt.Sprintf("it has %d address space(s)", len(tenant.Spaces)),
			}
		}
		return tx.DeleteTenant(name)
	})
	if err != nil {
		return "", false, err
	}
	return name, changed, nil
}

// ReleaseSpace removes a space that holds no pool, maps no site ID, and
// declares no source. An absent one is a no-op.
func (l *Ledger) ReleaseSpace(ctx context.Context, tailnet string, space SpaceRef) (bool, error) {
	return l.ReleaseSpaceMatching(ctx, tailnet, space, "")
}

// ReleaseSpaceMatching is ReleaseSpace that refuses, with a StaleError, a
// stored space whose metadata fingerprint is not ifMatch.
func (l *Ledger) ReleaseSpaceMatching(
	ctx context.Context,
	tailnet string,
	space SpaceRef,
	ifMatch string,
) (bool, error) {
	if err := namedSpace(space); err != nil {
		return false, err
	}
	return l.release(ctx, tailnet, "releasing space "+space.Name, kindSpace, func(tx Tx) (bool, error) {
		if gone, goneErr := scopeGone(tx, space, ifMatch); gone || goneErr != nil {
			return false, goneErr
		}
		tenant, readErr := knownTenant(tx, space.Tenant)
		if readErr != nil {
			return false, readErr
		}
		entry, exists := tenant.Spaces[space.Name]
		if exists {
			stored := SpaceFingerprint(space, entry.ReservationMetadata)
			if matchErr := matches(ifMatch, stored, fmt.Sprintf("space %q", space.Name)); matchErr != nil {
				return false, matchErr
			}
		}
		if len(entry.Pools) > 0 || len(entry.Sites) > 0 || len(entry.Sources) > 0 {
			return false, &InUseError{Subject: fmt.Sprintf("space %q", space.Name), Reason: spaceInUseReason(entry)}
		}
		return tx.DeleteAddressSpace(space)
	})
}

// spaceInUseReason keeps the wording of a registry without sources unchanged.
func spaceInUseReason(entry SpaceEntry) string {
	if len(entry.Sources) == 0 {
		return fmt.Sprintf("it holds %d subnet pool(s) and maps %d site ID(s)", len(entry.Pools), len(entry.Sites))
	}
	return fmt.Sprintf(
		"it holds %d subnet pool(s), maps %d site ID(s), and declares %d source(s)",
		len(entry.Pools), len(entry.Sites), len(entry.Sources),
	)
}

// ListTenants returns the default tenant, then the others by name.
func (l *Ledger) ListTenants(ctx context.Context, tailnet string) ([]TenantListing, error) {
	var listings []TenantListing
	err := l.store.View(ctx, tailnet, TxOptions{}, func(snap Snapshot) error {
		names, readErr := snap.Tenants()
		if readErr != nil {
			return readErr
		}
		names = slices.DeleteFunc(names, func(name string) bool { return name == DefaultTenant })
		for _, name := range append([]string{DefaultTenant}, names...) {
			tenant, _, tenantErr := snap.Tenant(name)
			if tenantErr != nil {
				return tenantErr
			}
			listings = append(listings, TenantListing{
				Name: name, SpaceCount: len(tenant.Spaces), ReservationMetadata: tenant.ReservationMetadata,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return listings, nil
}

// ListSpaces returns the named spaces of one tenant by name.
func (l *Ledger) ListSpaces(ctx context.Context, tailnet, tenantName string) ([]SpaceListing, error) {
	tenantName, err := NormalizeTenantName(tenantName)
	if err != nil {
		return nil, err
	}
	listings := []SpaceListing{}
	err = l.store.View(ctx, tailnet, TxOptions{}, func(snap Snapshot) error {
		tenant, readErr := knownTenant(snap, tenantName)
		if readErr != nil {
			return readErr
		}
		for _, name := range slices.Sorted(maps.Keys(tenant.Spaces)) {
			space := tenant.Spaces[name]
			listings = append(listings, SpaceListing{
				Space: SpaceRef{Tenant: tenantName, Name: name}, PoolCount: len(space.Pools),
				Mappings: siteMappings(space), ReservationMetadata: space.ReservationMetadata,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return listings, nil
}

func siteMappings(space SpaceEntry) []SiteMapping {
	mappings := make([]SiteMapping, 0, len(space.Sites))
	for _, id := range addrplan.SortedIDs(space.Sites) {
		mapping := SiteMapping{SiteID: id, Site: space.Sites[id]}
		for cidr, pool := range space.Pools {
			prefix, err := netip.ParsePrefix(cidr)
			if err == nil && pool.Site == mapping.Site && addrplan.Normalize(prefix).Addr().Is4() {
				mapping.PoolCount++
			}
		}
		mappings = append(mappings, mapping)
	}
	return mappings
}

// MapSite binds a reserved site ID, or the one a via prefix encodes, to a site
// of a space. An empty site is the one the ID is reserved for.
func (l *Ledger) MapSite(
	ctx context.Context, tailnet string, space SpaceRef, idOrVia, site string,
) (string, string, bool, error) {
	if err := namedSpace(space); err != nil {
		return "", "", false, err
	}
	id, err := parseSiteIDOrVia(idOrVia)
	if err != nil {
		return "", "", false, err
	}
	if site != "" {
		if site, err = NormalizeSiteName(site); err != nil {
			return "", "", false, err
		}
	}
	var (
		changed bool
		event   string
	)
	err = l.store.Update(l.after(ctx, &event), tailnet, TxOptions{
		Require: []MapKind{MapSiteIDs, MapTenants}, Action: ActionMap, Now: l.now,
	}, func(tx Tx) error {
		var mapped bool
		var checkErr error
		if site, mapped, checkErr = checkMapping(tx, space, id, site); checkErr != nil {
			return checkErr
		}
		if mapped {
			event = "site mapping already present"
			return nil
		}
		if putErr := tx.PutSiteMapping(space, id, site); putErr != nil {
			return fmt.Errorf("mapping site ID %s: %w", id, putErr)
		}
		changed = true
		event = "site mapping written"
		return nil
	})
	if err = wrapCommit(err, "mapping site ID %s: %w", id); err != nil {
		return "", "", false, err
	}
	return id, site, changed, nil
}

// checkMapping decides a mapping request. It returns the site to bind, and
// whether that binding is already present.
func checkMapping(snap Snapshot, space SpaceRef, id, site string) (string, bool, error) {
	if err := knownSpace(snap, space); err != nil {
		return "", false, err
	}
	sites, err := snap.SiteIDs()
	if err != nil {
		return "", false, err
	}
	reserved, exists := sites[id]
	if !exists {
		return "", false, invalidInput(fmt.Errorf("site ID %s is not reserved", id))
	}
	site = cmp.Or(site, reserved.Site)
	owner, bound, mapped, err := mappingOwner(snap, id)
	if err != nil {
		return "", false, err
	}
	if mapped && (owner != space || bound != site) {
		return "", false, &MappingCollisionError{ID: id, Space: owner, Site: bound}
	}
	return site, mapped, nil
}

// UnmapSite removes the mapping of a site ID, or of the one a via prefix
// encodes. An ID the space does not map is a no-op.
func (l *Ledger) UnmapSite(
	ctx context.Context, tailnet string, space SpaceRef, idOrVia string,
) (string, bool, error) {
	return l.UnmapSiteMatching(ctx, tailnet, space, idOrVia, "")
}

// UnmapSiteMatching is UnmapSite that refuses, with a StaleError, a stored
// mapping whose fingerprint is not ifMatch.
func (l *Ledger) UnmapSiteMatching(
	ctx context.Context, tailnet string, space SpaceRef, idOrVia, ifMatch string,
) (string, bool, error) {
	if err := namedSpace(space); err != nil {
		return "", false, err
	}
	id, err := parseSiteIDOrVia(idOrVia)
	if err != nil {
		return "", false, err
	}
	changed, err := l.remove(ctx, tailnet, ActionUnmap, "unmapping site ID "+id, "site mapping",
		func(tx Tx) (bool, error) {
			if gone, goneErr := scopeGone(tx, space, ifMatch); gone || goneErr != nil {
				return false, goneErr
			}
			if knownErr := knownSpace(tx, space); knownErr != nil {
				return false, knownErr
			}
			if matchErr := matchMapping(tx, space, id, ifMatch); matchErr != nil {
				return false, matchErr
			}
			return tx.DeleteSiteMapping(space, id)
		})
	if err != nil {
		return "", false, err
	}
	return id, changed, nil
}

// mappingOwner returns the space that maps a site ID, and the bound site.
func mappingOwner(snap Snapshot, id string) (SpaceRef, string, bool, error) {
	names, err := snap.Tenants()
	if err != nil {
		return SpaceRef{}, "", false, err
	}
	for _, name := range names {
		tenant, _, tenantErr := snap.Tenant(name)
		if tenantErr != nil {
			return SpaceRef{}, "", false, tenantErr
		}
		if spaceName, site, mapped := tenant.mapping(id); mapped {
			return SpaceRef{Tenant: name, Name: spaceName}, site, true, nil
		}
	}
	return SpaceRef{}, "", false, nil
}

func (e TenantEntry) mapping(id string) (string, string, bool) {
	for name, space := range e.Spaces {
		if site, mapped := space.Sites[id]; mapped {
			return name, site, true
		}
	}
	return "", "", false
}

// refuseMappedSiteID refuses to release a site ID that a tenant maps. An
// invalid tenant blocks only the IDs it still claims, so that a release never
// leaves it a mapping to nothing; an unreadable tenant map blocks nothing.
func refuseMappedSiteID(snap Snapshot, id string) error {
	names, err := snap.Tenants()
	if err != nil {
		return nil //nolint:nilerr // an unreadable tenant map does not block other maps
	}
	for _, name := range names {
		tenant, _, tenantErr := snap.Tenant(name)
		if tenantErr != nil {
			if invalid, ok := errors.AsType[*InvalidTenantError](tenantErr); ok {
				if space, claimed := invalid.ClaimingSpace(id); claimed {
					return &InUseError{
						Subject: "site ID " + id,
						Reason:  fmt.Sprintf("space %q of tenant %q maps it", space, name),
					}
				}
			}
			continue
		}
		if space, _, mapped := tenant.mapping(id); mapped {
			return &InUseError{
				Subject: "site ID " + id,
				Reason:  fmt.Sprintf("space %q of tenant %q maps it", space, name),
			}
		}
	}
	return nil
}

// parseSiteIDOrVia reads a decimal site ID, or the one a via prefix encodes. A
// policy writes the ID in hexadecimal, so a bare value is never read as that.
func parseSiteIDOrVia(value string) (string, error) {
	value = strings.TrimSpace(value)
	if !strings.ContainsAny(value, ":/") {
		return NormalizeSiteID(value)
	}
	prefix, err := netip.ParsePrefix(value)
	if err != nil {
		return "", invalidInput(fmt.Errorf("%q is not a site ID or a valid prefix: %w", value, err))
	}
	id, _, ok := addrplan.Decode(prefix)
	if !ok {
		return "", invalidInput(fmt.Errorf("%q is not a 4via6 prefix that encodes a site ID", value))
	}
	return id, nil
}

func namedTenant(name string) (string, error) {
	if name == "" {
		return "", invalidInput(errors.New("tenant name must not be empty"))
	}
	name, err := NormalizeTenantName(name)
	if err == nil && name == DefaultTenant {
		err = invalidInput(fmt.Errorf("tenant %q is implicit; it cannot be reserved or released", DefaultTenant))
	}
	return name, err
}

func namedSpace(space SpaceRef) error {
	if space.IsDefault() {
		return invalidInput(fmt.Errorf(
			"space %q is implicit; it cannot be reserved, released, or mapped", DefaultSpace,
		))
	}
	return nil
}

// knownTenant reads a tenant that exists. The default tenant always does.
func knownTenant(snap Snapshot, name string) (TenantEntry, error) {
	tenant, exists, err := snap.Tenant(name)
	if err != nil {
		return TenantEntry{}, err
	}
	if !exists && name != DefaultTenant {
		return TenantEntry{}, invalidInput(fmt.Errorf("tenant %q does not exist", name))
	}
	return tenant, nil
}

// knownSpace refuses a space that does not exist. It never creates one.
func knownSpace(snap Snapshot, space SpaceRef) error {
	if space.IsDefault() {
		return nil
	}
	tenant, err := knownTenant(snap, space.Tenant)
	if err != nil {
		return err
	}
	if _, exists := tenant.Spaces[space.Name]; !exists {
		return invalidInput(fmt.Errorf("space %q does not exist in tenant %q", space.Name, space.Tenant))
	}
	return nil
}
