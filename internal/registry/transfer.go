package registry

import (
	"fmt"
	"maps"
	"slices"

	"github.com/rshade/tsipam/internal/addrplan"
)

// TenantRecord is one stored tenant, without its spaces.
type TenantRecord struct {
	ReservationMetadata

	Name string
}

// SpaceRecord is one stored named address space, without its contents.
type SpaceRecord struct {
	ReservationMetadata

	Space SpaceRef
}

// SiteMappingRecord is one site ID a named space maps to a site.
type SiteMappingRecord struct {
	Space  SpaceRef
	SiteID string
	Site   string
}

// Contents is every reservation of one registry. Each slice is in the
// order the list commands sort that kind, so equal registries have equal
// contents whichever store holds them.
type Contents struct {
	SiteIDs          []SiteIDEntry
	Tenants          []TenantRecord
	Spaces           []SpaceRecord
	Sources          []SourceListing
	SiteMappings     []SiteMappingRecord
	SubnetPools      []SubnetPoolEntry
	ServiceAddresses []ServiceAddressEntry
	UDPPorts         []UDPPortEntry
}

// importState is a registry's reservations as plain maps, which an import plan
// updates as it accepts entries. Every space has non-nil inner maps.
type importState struct {
	siteIDs  map[string]Entry
	pools    map[string]PoolEntry
	services map[string]ServiceEntry
	ports    map[string]map[string]string
	tenants  map[string]TenantEntry
}

func emptyImportState() importState {
	return importState{
		siteIDs:  map[string]Entry{},
		pools:    map[string]PoolEntry{},
		services: map[string]ServiceEntry{},
		ports:    map[string]map[string]string{},
		tenants:  map[string]TenantEntry{},
	}
}

// transferMaps are the maps an export or import needs valid: all of them.
func transferMaps() []MapKind {
	return []MapKind{MapSiteIDs, MapSubnetPools, MapServiceAddresses, MapUDPPorts, MapTenants}
}

// readState copies every map of snap, so that planning never writes through
// to a store's own maps.
func readState(snap Snapshot) (importState, error) {
	state := emptyImportState()
	siteIDs, err := snap.SiteIDs()
	if err != nil {
		return importState{}, err
	}
	pools, err := snap.SubnetPools(SpaceRef{})
	if err != nil {
		return importState{}, err
	}
	services, err := snap.ServiceAddresses()
	if err != nil {
		return importState{}, err
	}
	ports, err := snap.UDPPorts()
	if err != nil {
		return importState{}, err
	}
	names, err := snap.Tenants()
	if err != nil {
		return importState{}, err
	}
	maps.Copy(state.siteIDs, siteIDs)
	maps.Copy(state.pools, pools)
	maps.Copy(state.services, services)
	for site, sitePorts := range ports {
		state.ports[site] = maps.Clone(sitePorts)
	}
	for _, name := range names {
		tenant, _, tenantErr := snap.Tenant(name)
		if tenantErr != nil {
			return importState{}, tenantErr
		}
		state.tenants[name] = cloneTenant(tenant)
	}
	return state, nil
}

// ContentsOf lists every reservation snap holds, in list order. It is how a
// caller that holds a snapshot of a document, rather than a registry, reads it.
func ContentsOf(snap Snapshot) (Contents, error) {
	state, err := readState(snap)
	if err != nil {
		return Contents{}, err
	}
	return state.contents(), nil
}

func cloneTenant(tenant TenantEntry) TenantEntry {
	spaces := make(map[string]SpaceEntry, len(tenant.Spaces))
	for name, space := range tenant.Spaces {
		spaces[name] = cloneSpace(space)
	}
	tenant.Spaces = spaces
	return tenant
}

func cloneSpace(space SpaceEntry) SpaceEntry {
	space.Sites = maps.Clone(space.Sites)
	if space.Sites == nil {
		space.Sites = map[string]string{}
	}
	space.Pools = maps.Clone(space.Pools)
	if space.Pools == nil {
		space.Pools = map[string]PoolEntry{}
	}
	space.Sources = CloneSources(space.Sources)
	return space
}

// holdsReservations reports whether the registry holds anything an import
// without merge would have to merge into. An empty default tenant, which a
// backend may keep after its last space is released, is nothing.
func (s importState) holdsReservations() bool {
	if len(s.siteIDs) > 0 || len(s.pools) > 0 || len(s.services) > 0 {
		return true
	}
	for _, sitePorts := range s.ports {
		if len(sitePorts) > 0 {
			return true
		}
	}
	for name, tenant := range s.tenants {
		if len(tenant.Spaces) > 0 || !implicitTenant(name, tenant.ReservationMetadata) {
			return true
		}
	}
	return false
}

// implicitTenant reports the default tenant without metadata, which no
// command reserves: a backend creates it with its first named space. Export and
// import leave it implicit, so that it is never a reservation of its own.
func implicitTenant(name string, metadata ReservationMetadata) bool {
	return name == DefaultTenant && metadata.isZero()
}

// space returns a stored named space, or the default space's pools.
func (s importState) space(ref SpaceRef) (SpaceEntry, bool) {
	if ref.IsDefault() {
		return SpaceEntry{Pools: s.pools}, true
	}
	space, exists := s.tenants[ref.Tenant].Spaces[ref.Name]
	return space, exists
}

// mappingOwner returns the space that maps a site ID, and the bound site.
func (s importState) mappingOwner(id string) (SpaceRef, string, bool) {
	for _, name := range slices.Sorted(maps.Keys(s.tenants)) {
		if spaceName, site, mapped := s.tenants[name].mapping(id); mapped {
			return SpaceRef{Tenant: name, Name: spaceName}, site, true
		}
	}
	return SpaceRef{}, "", false
}

// tenantOrder is the list order of tenants: the default one first, then the
// others by name.
func (s importState) tenantOrder() []string {
	names := slices.Sorted(maps.Keys(s.tenants))
	if index := slices.Index(names, DefaultTenant); index > 0 {
		names = slices.Insert(slices.Delete(names, index, index+1), 0, DefaultTenant)
	}
	return names
}

// contents lists the state in list order.
func (s importState) contents() Contents {
	out := Contents{SiteIDs: siteIDEntries(s.siteIDs)}
	out.SubnetPools = appendPools(out.SubnetPools, SpaceRef{}, s.pools)
	for _, name := range s.tenantOrder() {
		tenant := s.tenants[name]
		if !implicitTenant(name, tenant.ReservationMetadata) {
			out.Tenants = append(out.Tenants, TenantRecord{Name: name, ReservationMetadata: tenant.ReservationMetadata})
		}
		for _, spaceName := range slices.Sorted(maps.Keys(tenant.Spaces)) {
			ref := SpaceRef{Tenant: name, Name: spaceName}
			space := tenant.Spaces[spaceName]
			out.Spaces = append(out.Spaces, SpaceRecord{Space: ref, ReservationMetadata: space.ReservationMetadata})
			for _, sourceName := range slices.Sorted(maps.Keys(space.Sources)) {
				entry := space.Sources[sourceName]
				entry.Settings = maps.Clone(entry.Settings)
				out.Sources = append(out.Sources, SourceListing{Space: ref, Name: sourceName, Entry: entry})
			}
			for _, id := range addrplan.SortedIDs(space.Sites) {
				out.SiteMappings = append(out.SiteMappings, SiteMappingRecord{
					Space: ref, SiteID: id, Site: space.Sites[id],
				})
			}
			out.SubnetPools = appendPools(out.SubnetPools, ref, space.Pools)
		}
	}
	out.ServiceAddresses = serviceAddressEntries(s.services)
	out.UDPPorts = udpPortEntries(s.ports, "")
	return out
}

func appendPools(out []SubnetPoolEntry, ref SpaceRef, pools map[string]PoolEntry) []SubnetPoolEntry {
	for _, sorted := range sortedSubnetPoolEntries(pools) {
		entry := pools[sorted.CIDR]
		out = append(out, SubnetPoolEntry{
			Space: ref, CIDR: sorted.CIDR, Site: entry.Site, Usage: entry.Usage,
			ReservationMetadata: entry.ReservationMetadata,
		})
	}
	return out
}

// ImportAction is what an import does, or would do, with one source entry.
type ImportAction string

const (
	// ImportAdd writes an entry whose key the target does not hold.
	ImportAdd ImportAction = "add"
	// ImportUnchanged skips an entry the target already holds as given.
	ImportUnchanged ImportAction = "unchanged"
	// ImportUpdate merges new metadata into an entry the target holds.
	ImportUpdate ImportAction = "update"
	// ImportConflict is an entry the reserve rules would refuse.
	ImportConflict ImportAction = "conflict"
)

// ImportMode says whether an import requires an empty target.
type ImportMode string

const (
	// ImportModeEmpty refuses a target that holds any reservation.
	ImportModeEmpty ImportMode = "empty"
	// ImportModeMerge adds to a target and never deletes from it.
	ImportModeMerge ImportMode = "merge"
)

// ImportRefusal is why an import is refused as a whole.
type ImportRefusal string

const (
	// RefusalNonEmptyTarget is an import without merge into a target that
	// holds reservations.
	RefusalNonEmptyTarget ImportRefusal = "non_empty_target"
	// RefusalConflict is an import with at least one conflicting entry.
	RefusalConflict ImportRefusal = "conflict"
	// RefusalUnknownKeys is a source document with top-level keys the format
	// does not know. Only a caller that reads documents can decide it.
	RefusalUnknownKeys ImportRefusal = "unknown_keys"
)

// ImportEntry is one source entry and what an import does with it. Tenant and
// Space place the entry as an [Event] does.
type ImportEntry struct {
	Kind   MapKind
	Key    string
	Target string
	// Site is set for UDP ports only.
	Site   string
	Tenant string
	Space  string
	// Settings is set for a source only, whose Target is its type.
	Settings map[string]string
	Action   ImportAction
	// Existing is what the target holds that the entry was compared with.
	Existing string
	// Reason says why a conflict is one.
	Reason string
}

// ImportKindCounts counts the actions of one kind.
type ImportKindCounts struct {
	Kind      MapKind
	Add       int
	Unchanged int
	Update    int
	Conflict  int
}

// ImportReport is the outcome of an import or of its plan.
type ImportReport struct {
	Mode ImportMode
	// Planned is set when nothing was written because only a plan was asked.
	Planned bool
	// Changed counts the entries added or updated, or that a plan would add or
	// update.
	Changed int
	// Counts has one row per kind, in planning order.
	Counts []ImportKindCounts
	// Entries are in planning order.
	Entries []ImportEntry
	Refusal ImportRefusal
}

// Conflicts counts the conflicting entries.
func (r ImportReport) Conflicts() int {
	conflicts := 0
	for _, entry := range r.Entries {
		if entry.Action == ImportConflict {
			conflicts++
		}
	}
	return conflicts
}

// ImportRefusedError refuses a whole import. Nothing was written.
type ImportRefusedError struct {
	Reason    ImportRefusal
	Conflicts int
	// First is the first conflicting entry, when there is one.
	First *ImportEntry
}

func (e *ImportRefusedError) Error() string {
	switch {
	case e.Reason == RefusalNonEmptyTarget:
		return "import refused: the target registry already holds reservations; only a merge may add to it"
	case e.Reason == RefusalUnknownKeys:
		return "import refused: the source document holds top-level keys this version does not know"
	case e.First != nil:
		return fmt.Sprintf(
			"import refused: %d conflicting %s; first: %s %s: %s",
			e.Conflicts, plural(e.Conflicts, "entry", "entries"), e.First.Kind, e.First.Key, e.First.Reason,
		)
	default:
		return fmt.Sprintf("import refused: %s", e.Reason)
	}
}

func plural(count int, one, many string) string {
	if count == 1 {
		return one
	}
	return many
}
