package registry

import (
	"errors"
	"fmt"
	"maps"
	"slices"
)

// importOrder is the order a plan walks kinds in: every container before its
// contents.
func importOrder() []MapKind {
	return []MapKind{
		MapSiteIDs, MapTenants, MapAddressSpaces, MapSources, MapSiteMappings,
		MapSubnetPools, MapServiceAddresses, MapUDPPorts,
	}
}

// importPlan is a report and the writes that carry it out, in order.
type importPlan struct {
	report ImportReport
	writes []func(Tx) error
}

// refusal returns the error that refuses the plan, or nil.
func (p importPlan) refusal() error {
	if p.report.Refusal == "" {
		return nil
	}
	refused := &ImportRefusedError{Reason: p.report.Refusal, Conflicts: p.report.Conflicts()}
	for i := range p.report.Entries {
		if p.report.Entries[i].Action == ImportConflict {
			refused.First = &p.report.Entries[i]
			break
		}
	}
	return refused
}

// importPlanner classifies source entries against a state it updates with
// every entry it accepts, so each entry sees the ones before it.
type importPlanner struct {
	state importState
	plan  importPlan
}

// planImport decides every source entry against state, which it consumes. It
// returns an invalid-input error for a source entry no reserve would accept,
// and otherwise a plan whose report names any refusal.
func planImport(state importState, source Contents, merge bool) (importPlan, error) {
	planner := &importPlanner{state: state}
	planner.plan.report.Mode = ImportModeEmpty
	if merge {
		planner.plan.report.Mode = ImportModeMerge
	}
	nonEmpty := state.holdsReservations()
	err := errors.Join(
		each(source.SiteIDs, planner.siteID),
		each(source.Tenants, planner.tenant),
		each(source.Spaces, planner.space),
		each(source.Sources, planner.source),
		each(source.SiteMappings, planner.siteMapping),
		each(source.SubnetPools, planner.pool),
		each(source.ServiceAddresses, planner.serviceAddress),
		each(source.UDPPorts, planner.udpPort),
	)
	if err != nil {
		return importPlan{}, err
	}
	report := &planner.plan.report
	report.Counts = countActions(report.Entries)
	switch {
	case nonEmpty && !merge:
		report.Refusal = RefusalNonEmptyTarget
	case report.Conflicts() > 0:
		report.Refusal = RefusalConflict
	}
	return planner.plan, nil
}

// each stops at the first invalid entry: a source with one is not a plan.
func each[T any](entries []T, decide func(T) error) error {
	for _, entry := range entries {
		if err := decide(entry); err != nil {
			return err
		}
	}
	return nil
}

func countActions(entries []ImportEntry) []ImportKindCounts {
	order := importOrder()
	counts := make([]ImportKindCounts, len(order))
	for i, kind := range order {
		counts[i].Kind = kind
	}
	for _, entry := range entries {
		row := &counts[slices.Index(order, entry.Kind)]
		switch entry.Action {
		case ImportAdd:
			row.Add++
		case ImportUnchanged:
			row.Unchanged++
		case ImportUpdate:
			row.Update++
		case ImportConflict:
			row.Conflict++
		}
	}
	return counts
}

// invalidEntry names the source entry a normalization error came from.
func invalidEntry(kind MapKind, key string, err error) error {
	if invalid, ok := errors.AsType[*InvalidInputError](err); ok {
		err = invalid.Unwrap()
	}
	return invalidInput(fmt.Errorf("importing %s %s: %w", kind, key, err))
}

// caseVariant records a conflict for a name that differs from a sibling only in
// case, and reports whether it did.
func (p *importPlanner) caseVariant(row ImportEntry, kind, name string, siblings []string) bool {
	err := checkCaseVariant(kind, scopeState{name: name, siblings: siblings})
	if err == nil {
		return false
	}
	existing := ""
	if collision, ok := errors.AsType[*NameCollisionError](err); ok {
		existing = collision.Existing
	}
	p.conflict(row, existing, err)
	return true
}

// conflict records a refused entry, which changes nothing.
func (p *importPlanner) conflict(row ImportEntry, existing string, reason error) {
	row.Action, row.Existing, row.Reason = ImportConflict, existing, reason.Error()
	p.plan.report.Entries = append(p.plan.report.Entries, row)
}

// accept records an entry the import keeps. same says the target already holds
// it exactly; apply updates the state and write changes the store.
func (p *importPlanner) accept(
	row ImportEntry, exists, same bool, existing string, apply func(), write func(Tx) error,
) {
	switch {
	case !exists:
		row.Action = ImportAdd
	case same:
		row.Action, row.Existing = ImportUnchanged, existing
	default:
		row.Action, row.Existing = ImportUpdate, existing
	}
	p.plan.report.Entries = append(p.plan.report.Entries, row)
	if row.Action == ImportUnchanged {
		return
	}
	apply()
	p.plan.writes = append(p.plan.writes, write)
	p.plan.report.Changed++
}

//nolint:dupl // mirrors serviceAddress, as ReserveSiteID mirrors ReserveServiceAddress
func (p *importPlanner) siteID(entry SiteIDEntry) error {
	id, err := NormalizeSiteID(entry.ID)
	if err != nil {
		return invalidEntry(MapSiteIDs, entry.ID, err)
	}
	site, metadata, err := normalizeTargetFields(NormalizeSiteName, entry.Site, entry.ReservationMetadata)
	if err != nil {
		return invalidEntry(MapSiteIDs, id, err)
	}
	row := ImportEntry{Kind: MapSiteIDs, Key: id, Target: site}
	existing, exists := p.state.siteIDs[id]
	if exists && existing.Site != site {
		p.conflict(row, existing.Site, &SiteIDCollisionError{ID: id, Existing: existing.Site, Wanted: site})
		return nil
	}
	resolved := Entry{Site: site, ReservationMetadata: copiedMetadata(existing.ReservationMetadata, exists, metadata)}
	p.accept(row, exists, resolved == existing, existing.Site,
		func() { p.state.siteIDs[id] = resolved },
		func(tx Tx) error { return tx.PutSiteID(id, resolved) })
	return nil
}

func (p *importPlanner) tenant(entry TenantRecord) error {
	// A tenant record names its tenant: "" would read as the default one.
	if entry.Name == "" {
		return invalidInput(errors.New("importing tenant: tenant name must not be empty"))
	}
	name, err := NormalizeTenantName(entry.Name)
	if err == nil {
		err = copiedMetadataValid(entry.ReservationMetadata)
	}
	if err != nil {
		return invalidEntry(MapTenants, entry.Name, err)
	}
	if implicitTenant(name, entry.ReservationMetadata) {
		return nil
	}
	row := ImportEntry{Kind: MapTenants, Key: name}
	if p.caseVariant(row, kindTenant, name, slices.Sorted(maps.Keys(p.state.tenants))) {
		return nil
	}
	existing, exists := p.state.tenants[name]
	metadata := copiedMetadata(existing.ReservationMetadata, exists, entry.ReservationMetadata)
	p.accept(row, exists, metadata == existing.ReservationMetadata, "",
		func() {
			if !exists {
				existing.Spaces = map[string]SpaceEntry{}
			}
			existing.ReservationMetadata = metadata
			p.state.tenants[name] = existing
		},
		func(tx Tx) error { return tx.PutTenant(name, metadata) })
	return nil
}

func (p *importPlanner) space(entry SpaceRecord) error {
	ref, err := importSpaceRef(entry.Space)
	if err == nil {
		err = copiedMetadataValid(entry.ReservationMetadata)
	}
	if err != nil {
		return invalidEntry(MapAddressSpaces, entry.Space.Name, err)
	}
	row := ImportEntry{Kind: MapAddressSpaces, Key: ref.Name, Tenant: ref.EventTenant()}
	tenant, tenantExists := p.state.tenants[ref.Tenant]
	if !tenantExists && ref.Tenant != DefaultTenant {
		p.conflict(row, "", invalidInput(fmt.Errorf("tenant %q does not exist", ref.Tenant)))
		return nil
	}
	if p.caseVariant(row, kindSpace, ref.Name, slices.Sorted(maps.Keys(tenant.Spaces))) {
		return nil
	}
	existing, exists := tenant.Spaces[ref.Name]
	metadata := copiedMetadata(existing.ReservationMetadata, exists, entry.ReservationMetadata)
	p.accept(row, exists, metadata == existing.ReservationMetadata, "",
		func() {
			if !tenantExists {
				tenant.Spaces = map[string]SpaceEntry{}
			}
			if !exists {
				existing = cloneSpace(SpaceEntry{})
			}
			existing.ReservationMetadata = metadata
			tenant.Spaces[ref.Name] = existing
			p.state.tenants[ref.Tenant] = tenant
		},
		func(tx Tx) error { return tx.PutAddressSpace(ref, metadata) })
	return nil
}

func (p *importPlanner) source(entry SourceListing) error {
	ref, err := importSpaceRef(entry.Space)
	var name string
	if err == nil {
		name, err = NormalizeSourceName(entry.Name)
	}
	if err == nil {
		err = ValidateSource(entry.Entry)
	}
	if err != nil {
		return invalidEntry(MapSources, entry.Name, err)
	}
	declared := SourceEntry{Type: entry.Entry.Type, Settings: maps.Clone(entry.Entry.Settings)}
	if declared.Settings == nil {
		declared.Settings = map[string]string{}
	}
	row := ImportEntry{
		Kind: MapSources, Key: name, Target: declared.Type, Tenant: ref.EventTenant(), Space: ref.Name,
		Settings: maps.Clone(declared.Settings),
	}
	space, spaceExists := p.state.space(ref)
	if !spaceExists {
		p.conflict(row, "", absentSpace(ref))
		return nil
	}
	if p.caseVariant(row, "source", name, slices.Sorted(maps.Keys(space.Sources))) {
		return nil
	}
	existing, exists := space.Sources[name]
	if exists && !existing.Equal(declared) {
		p.conflict(row, existing.Type, &SourceCollisionError{Space: ref, Name: name})
		return nil
	}
	p.accept(row, exists, true, existing.Type,
		func() { space.Sources[name] = declared },
		func(tx Tx) error { return tx.PutSource(ref, name, declared) })
	return nil
}

func (p *importPlanner) siteMapping(entry SiteMappingRecord) error {
	ref, err := importSpaceRef(entry.Space)
	var id, site string
	if err == nil {
		id, err = NormalizeSiteID(entry.SiteID)
	}
	if err == nil {
		site, err = NormalizeSiteName(entry.Site)
	}
	if err != nil {
		return invalidEntry(MapSiteMappings, entry.SiteID, err)
	}
	row := ImportEntry{Kind: MapSiteMappings, Key: id, Target: site, Tenant: ref.EventTenant(), Space: ref.Name}
	space, spaceExists := p.state.space(ref)
	if !spaceExists {
		p.conflict(row, "", absentSpace(ref))
		return nil
	}
	if _, reserved := p.state.siteIDs[id]; !reserved {
		p.conflict(row, "", invalidInput(fmt.Errorf("site ID %s is not reserved", id)))
		return nil
	}
	owner, bound, mapped := p.state.mappingOwner(id)
	if mapped && (owner != ref || bound != site) {
		p.conflict(row, bound, &MappingCollisionError{ID: id, Space: owner, Site: bound})
		return nil
	}
	p.accept(row, mapped, true, bound,
		func() { space.Sites[id] = site },
		func(tx Tx) error { return tx.PutSiteMapping(ref, id, site) })
	return nil
}

func (p *importPlanner) pool(entry SubnetPoolEntry) error {
	ref, err := NormalizeSpaceRef(entry.Space.Tenant, entry.Space.Name)
	var cidr, site, usage string
	var metadata ReservationMetadata
	if err == nil {
		cidr, err = NormalizeSubnetCIDR(entry.CIDR)
	}
	if err == nil {
		site, usage, _, err = normalizePoolFields(entry.Site, entry.Usage, ReservationMetadata{})
	}
	if err == nil {
		metadata, err = entry.ReservationMetadata, copiedMetadataValid(entry.ReservationMetadata)
	}
	if err != nil {
		return invalidEntry(MapSubnetPools, entry.CIDR, err)
	}
	row := ImportEntry{Kind: MapSubnetPools, Key: cidr, Target: site, Tenant: ref.EventTenant(), Space: ref.Name}
	space, spaceExists := p.state.space(ref)
	if !spaceExists {
		p.conflict(row, "", absentSpace(ref))
		return nil
	}
	existing, exists := space.Pools[cidr]
	if conflictErr := checkSubnetPoolConflict(existing, exists, space.Pools, cidr, site); conflictErr != nil {
		existingSite := ""
		if collision, ok := errors.AsType[*SubnetPoolCollisionError](conflictErr); ok {
			existingSite = collision.ExistingSite
		}
		p.conflict(row, existingSite, conflictErr)
		return nil
	}
	resolved := PoolEntry{
		Site: site, ReservationMetadata: copiedMetadata(existing.ReservationMetadata, exists, metadata),
		Usage: existing.Usage,
	}
	switch usage {
	case "":
	case UsageRouted:
		resolved.Usage = ""
	default:
		resolved.Usage = usage
	}
	p.accept(row, exists, resolved == existing, existing.Site,
		func() { space.Pools[cidr] = resolved },
		func(tx Tx) error { return tx.PutSubnetPool(ref, cidr, resolved) })
	return nil
}

//nolint:dupl // mirrors siteID, as ReserveServiceAddress mirrors ReserveSiteID
func (p *importPlanner) serviceAddress(entry ServiceAddressEntry) error {
	address, err := NormalizeServiceAddress(entry.Address)
	if err != nil {
		return invalidEntry(MapServiceAddresses, entry.Address, err)
	}
	service, metadata, err := normalizeTargetFields(NormalizeServiceName, entry.Service, entry.ReservationMetadata)
	if err != nil {
		return invalidEntry(MapServiceAddresses, address, err)
	}
	row := ImportEntry{Kind: MapServiceAddresses, Key: address, Target: service}
	existing, exists := p.state.services[address]
	if exists && existing.Service != service {
		p.conflict(row, existing.Service, &ServiceAddressCollisionError{
			Address: address, Existing: existing.Service, Wanted: service,
		})
		return nil
	}
	resolved := ServiceEntry{
		Service: service, ReservationMetadata: copiedMetadata(existing.ReservationMetadata, exists, metadata),
	}
	p.accept(row, exists, resolved == existing, existing.Service,
		func() { p.state.services[address] = resolved },
		func(tx Tx) error { return tx.PutServiceAddress(address, resolved) })
	return nil
}

func (p *importPlanner) udpPort(entry UDPPortEntry) error {
	site, err := NormalizeSiteName(entry.Site)
	var port, device string
	if err == nil {
		port, err = NormalizePort(entry.Port)
	}
	if err == nil {
		device, err = NormalizeDeviceName(entry.Device)
	}
	if err != nil {
		return invalidEntry(MapUDPPorts, entry.Port, err)
	}
	row := ImportEntry{Kind: MapUDPPorts, Key: port, Target: device, Site: site}
	existing, exists := p.state.ports[site][port]
	if exists && existing != device {
		p.conflict(row, existing, &UDPPortCollisionError{Site: site, Port: port, Existing: existing, Wanted: device})
		return nil
	}
	p.accept(row, exists, true, existing,
		func() {
			if p.state.ports[site] == nil {
				p.state.ports[site] = map[string]string{}
			}
			p.state.ports[site][port] = device
		},
		func(tx Tx) error { return tx.PutUDPPort(site, port, device) })
	return nil
}

// copiedMetadata is the metadata an import stores: the source's own for a new
// entry, and the reserve merge for one the target holds. It never stamps
// ReservedAt.
func copiedMetadata(existing ReservationMetadata, exists bool, source ReservationMetadata) ReservationMetadata {
	if !exists {
		return source
	}
	return mergeMetadataInto(existing, source)
}

func normalizeTargetFields(
	normalize func(string) (string, error), target string, metadata ReservationMetadata,
) (string, ReservationMetadata, error) {
	target, err := normalize(target)
	if err != nil {
		return "", ReservationMetadata{}, err
	}
	return target, metadata, copiedMetadataValid(metadata)
}

// copiedMetadataValid checks metadata as a loader checks what it reads, without
// trimming it or rewriting its timestamp, so that an import stores it as given.
func copiedMetadataValid(metadata ReservationMetadata) error {
	if err := ValidateStoredReservationMetadata(metadata); err != nil {
		return invalidInput(err)
	}
	return nil
}

// importSpaceRef validates a named space of a source entry.
func importSpaceRef(ref SpaceRef) (SpaceRef, error) {
	ref, err := NormalizeSpaceRef(ref.Tenant, ref.Name)
	if err != nil {
		return SpaceRef{}, err
	}
	if err = namedSpace(ref); err != nil {
		return SpaceRef{}, err
	}
	return ref, nil
}

func absentSpace(ref SpaceRef) error {
	return invalidInput(fmt.Errorf("space %q does not exist in tenant %q", ref.Name, ref.Tenant))
}
