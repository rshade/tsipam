package registry

import (
	"context"
	"fmt"
	"maps"
	"slices"
)

// SourceListing is one declaration returned by ListSources.
type SourceListing struct {
	Space SpaceRef
	Name  string
	Entry SourceEntry
}

// SourceCollisionError reports a source name already declared in its space
// with another type or other settings. It names no setting value.
type SourceCollisionError struct {
	Space SpaceRef
	Name  string
}

func (e *SourceCollisionError) Error() string {
	return fmt.Sprintf(
		"source %q is already declared in space %q of tenant %q with another type or other settings",
		e.Name, e.Space.Name, e.Space.Tenant,
	)
}

// SourcesChangedError reports a space whose source declarations or site
// mapping changed between the read of its sources and the write that used it.
type SourcesChangedError struct {
	Space SpaceRef
}

func (e *SourcesChangedError) Error() string {
	return fmt.Sprintf(
		"the sources or site mapping of space %q in tenant %q changed while they were read; try again",
		e.Space.Name, e.Space.Tenant,
	)
}

// SpaceSources returns a named space's source declarations and site mapping,
// for a caller that collects its sources before it writes. The default space
// declares none.
func (l *Ledger) SpaceSources(
	ctx context.Context, tailnet string, space SpaceRef,
) (map[string]SourceEntry, map[string]string, error) {
	if space.IsDefault() {
		return nil, nil, nil
	}
	var declared map[string]SourceEntry
	var sites map[string]string
	err := l.store.View(ctx, tailnet, TxOptions{}, func(snap Snapshot) error {
		if err := knownSpace(snap, space); err != nil {
			return err
		}
		tenant, _, err := snap.Tenant(space.Tenant)
		entry := tenant.Spaces[space.Name]
		declared, sites = CloneSources(entry.Sources), maps.Clone(entry.Sites)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return declared, sites, nil
}

// AddSource declares a source on a named space. It validates the declaration
// against the plugin descriptors and contacts nothing. An exact repeat is
// unchanged; the same name with another type or other settings is a
// SourceCollisionError.
func (l *Ledger) AddSource(
	ctx context.Context, tailnet string, space SpaceRef, name string, entry SourceEntry,
) (bool, error) {
	if space.IsDefault() {
		return false, invalidInput(fmt.Errorf("space %q declares no sources; name a space of a tenant", DefaultSpace))
	}
	name, err := NormalizeSourceName(name)
	if err != nil {
		return false, err
	}
	if err = ValidateSource(entry); err != nil {
		return false, err
	}
	entry.Settings = maps.Clone(entry.Settings)
	if entry.Settings == nil {
		entry.Settings = map[string]string{}
	}
	var (
		changed bool
		event   string
	)
	// Only the target tenant must be valid: a source is scoped to its space.
	opts := TxOptions{Action: ActionReserve, Now: l.now}
	err = l.store.Update(l.after(ctx, &event), tailnet, opts, func(tx Tx) error {
		if checkErr := knownSpace(tx, space); checkErr != nil {
			return checkErr
		}
		tenant, _, readErr := tx.Tenant(space.Tenant)
		if readErr != nil {
			return readErr
		}
		declared := tenant.Spaces[space.Name].Sources
		if variantErr := checkCaseVariant("source", scopeState{
			name: name, siblings: slices.Collect(maps.Keys(declared)),
		}); variantErr != nil {
			return variantErr
		}
		if existing, found := declared[name]; found {
			if !existing.Equal(entry) {
				return &SourceCollisionError{Space: space, Name: name}
			}
			event = "source already declared"
			return nil
		}
		if putErr := tx.PutSource(space, name, entry); putErr != nil {
			return fmt.Errorf("declaring source %s: %w", name, putErr)
		}
		changed = true
		event = "source declared"
		return nil
	})
	if err = wrapCommit(err, "declaring source %s: %w", name); err != nil {
		return false, err
	}
	return changed, nil
}

// RemoveSource removes a declaration. An absent one is a no-op, and the
// space's pools are unaffected.
func (l *Ledger) RemoveSource(ctx context.Context, tailnet string, space SpaceRef, name string) (bool, error) {
	return l.RemoveSourceMatching(ctx, tailnet, space, name, "")
}

// RemoveSourceMatching is RemoveSource that refuses, with a StaleError, a
// stored declaration whose fingerprint is not ifMatch.
func (l *Ledger) RemoveSourceMatching(
	ctx context.Context, tailnet string, space SpaceRef, name, ifMatch string,
) (bool, error) {
	if space.IsDefault() {
		return false, invalidInput(fmt.Errorf("space %q declares no sources; name a space of a tenant", DefaultSpace))
	}
	name, err := NormalizeSourceName(name)
	if err != nil {
		return false, err
	}
	return l.release(ctx, tailnet, "removing source "+name, "source", func(tx Tx) (bool, error) {
		if gone, goneErr := scopeGone(tx, space, ifMatch); gone || goneErr != nil {
			return false, goneErr
		}
		if checkErr := knownSpace(tx, space); checkErr != nil {
			return false, checkErr
		}
		if matchErr := matchSource(tx, space, name, ifMatch); matchErr != nil {
			return false, matchErr
		}
		return tx.DeleteSource(space, name)
	})
}

// ListSources returns declarations ordered by tenant (the default first), then
// space, then name. An empty tenant lists every tenant; an empty space lists
// every space of the tenants listed. It reads nothing but the registry.
func (l *Ledger) ListSources(ctx context.Context, tailnet, tenantName, spaceName string) ([]SourceListing, error) {
	if tenantName != "" {
		canonical, err := NormalizeTenantName(tenantName)
		if err != nil {
			return nil, err
		}
		tenantName = canonical
	}
	listings := []SourceListing{}
	// Only a listing of every tenant needs every tenant valid; one tenant's
	// sources read through any other tenant's fault, as its spaces do.
	var opts TxOptions
	if tenantName == "" {
		opts.Require = []MapKind{MapTenants}
	}
	err := l.store.View(ctx, tailnet, opts, func(snap Snapshot) error {
		tenants, readErr := listedTenants(snap, tenantName)
		if readErr != nil {
			return readErr
		}
		for _, name := range tenants {
			tenant, tenantErr := knownTenant(snap, name)
			if tenantErr != nil {
				return tenantErr
			}
			declared, spaceErr := tenantSources(name, tenant, spaceName)
			if spaceErr != nil {
				return spaceErr
			}
			listings = append(listings, declared...)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return listings, nil
}

// listedTenants is the one tenant named, or every tenant with the default first.
func listedTenants(snap Snapshot, tenantName string) ([]string, error) {
	if tenantName != "" {
		return []string{tenantName}, nil
	}
	names, err := snap.Tenants()
	if err != nil {
		return nil, err
	}
	return defaultFirst(names), nil
}

// tenantSources lists one tenant's declarations, of one space when spaceName is
// set, which must then exist.
func tenantSources(tenantName string, tenant TenantEntry, spaceName string) ([]SourceListing, error) {
	spaces := slices.Sorted(maps.Keys(tenant.Spaces))
	if spaceName != "" {
		if _, exists := tenant.Spaces[spaceName]; !exists {
			return nil, invalidInput(fmt.Errorf("space %q does not exist in tenant %q", spaceName, tenantName))
		}
		spaces = []string{spaceName}
	}
	var listings []SourceListing
	for _, spaceKey := range spaces {
		declared := tenant.Spaces[spaceKey].Sources
		for _, name := range slices.Sorted(maps.Keys(declared)) {
			entry := declared[name]
			entry.Settings = maps.Clone(entry.Settings)
			listings = append(listings, SourceListing{
				Space: SpaceRef{Tenant: tenantName, Name: spaceKey}, Name: name, Entry: entry,
			})
		}
	}
	return listings, nil
}

func defaultFirst(names []string) []string {
	out := make([]string, 0, len(names)+1)
	out = append(out, DefaultTenant)
	for _, name := range names {
		if name != DefaultTenant {
			out = append(out, name)
		}
	}
	return out
}
