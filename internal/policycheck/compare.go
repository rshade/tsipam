package policycheck

import (
	"cmp"
	"net/netip"
	"slices"
	"strings"

	"github.com/rshade/tsacl/pkg/ipcalc"
	"github.com/rshade/tsacl/pkg/policycore/addrspace"

	"github.com/rshade/tsipam/internal/addrplan"
	"github.com/rshade/tsipam/internal/registry"
)

// Comparison states are the values the API allows in its state attributes.
const (
	Matched                 = "matched"
	AuthoredButUnreserved   = "authored_but_unreserved"
	ReservedButUnreferenced = "reserved_but_unreferenced"
	External                = "external"
)

// Authored is one effective CIDR in a named ipset. Tenant and Space name the
// space whose bound site a 4via6 prefix matched; they are empty otherwise.
type Authored struct {
	IPSet    string             `json:"ipset"`
	CIDR     string             `json:"cidr"`
	State    string             `json:"state"`
	Pools    []string           `json:"pools"`
	Tenant   string             `json:"tenant,omitempty"`
	Space    string             `json:"space,omitempty"`
	Mappings []addrplan.Mapping `json:"mappings,omitempty"`
}

// Reserved is one subnet pool and the sets referencing any of its addresses.
// Tenant and Space are empty for the default space; Mappings lists the 4via6
// identities that matched the pool.
type Reserved struct {
	CIDR     string             `json:"cidr"`
	Site     string             `json:"site"`
	State    string             `json:"state"`
	IPSets   []string           `json:"ipsets"`
	Tenant   string             `json:"tenant,omitempty"`
	Space    string             `json:"space,omitempty"`
	Mappings []addrplan.Mapping `json:"mappings,omitempty"`
}

// Report contains both directions, including matches, in deterministic order.
type Report struct {
	DriftCount int        `json:"drift_count"`
	Authored   []Authored `json:"authored"`
	Reserved   []Reserved `json:"reserved"`
}

// Compare resolves all ipset definitions and classifies them against every
// tenant's spaces and the default space. An authored CIDR requires one
// containing pool; a pool reference requires an overlap. Inputs are not
// modified.
func Compare(policy []byte, allocations registry.Allocations) (Report, error) {
	sets, err := resolve(policy)
	if err != nil {
		return Report{}, err
	}
	world, err := newComparison(allocations)
	if err != nil {
		return Report{}, err
	}
	report := Report{Authored: make([]Authored, 0)}
	for _, name := range sortedNames(sets) {
		for _, prefix := range sets[name] {
			entry, matchErr := world.match(name, prefix)
			if matchErr != nil {
				return Report{}, matchErr
			}
			report.Authored = append(report.Authored, entry)
		}
	}
	report.Reserved = world.reserved()
	for _, entry := range report.Authored {
		if entry.State != Matched {
			report.DriftCount++
		}
	}
	for _, entry := range report.Reserved {
		if entry.State != Matched && entry.State != External {
			report.DriftCount++
		}
	}
	return report, nil
}

// comparison holds the reservations under comparison and the 4via6 index that
// attributes via prefixes to the space that maps their site IDs.
type comparison struct {
	defaults []*pool
	spaces   []*space
	byRef    map[registry.SpaceRef]*space
	index    addrplan.Index[registry.SpaceRef]
}

func newComparison(allocations registry.Allocations) (*comparison, error) {
	world := &comparison{byRef: make(map[registry.SpaceRef]*space)}
	for cidr, entry := range allocations.SubnetPools {
		p, err := newPool(registry.SpaceRef{}, cidr, entry)
		if err != nil {
			return nil, err
		}
		world.defaults = append(world.defaults, p)
	}
	slices.SortFunc(world.defaults, poolOrder)
	for tenantName, tenant := range allocations.Tenants {
		for spaceName, entry := range tenant.Spaces {
			ref := registry.SpaceRef{Tenant: tenantName, Name: spaceName}
			sp := &space{ref: ref, sites: entry.Sites}
			for cidr, pool := range entry.Pools {
				p, err := newPool(ref, cidr, pool)
				if err != nil {
					return nil, err
				}
				sp.pools = append(sp.pools, p)
			}
			slices.SortFunc(sp.pools, poolOrder)
			world.spaces = append(world.spaces, sp)
			world.byRef[ref] = sp
		}
	}
	slices.SortFunc(world.spaces, func(a, b *space) int { return compareSpaces(a.ref, b.ref) })
	for _, sp := range world.spaces {
		world.index.Add(sp.ref, sp.sites)
	}
	return world, nil
}

// match classifies one authored CIDR against the default space and, for a via
// prefix whose site ID is mapped, against the bound site of its space.
func (c *comparison) match(name string, prefix netip.Prefix) (Authored, error) {
	entry := Authored{IPSet: name, CIDR: prefix.String(), State: AuthoredButUnreserved, Pools: make([]string, 0)}
	for _, p := range c.defaults {
		overlap, err := overlaps(prefix, p.prefix)
		if err != nil {
			return Authored{}, err
		}
		if overlap {
			p.ipsets = append(p.ipsets, name)
		}
		if contains(p.prefix, prefix) {
			entry.Pools = append(entry.Pools, p.cidr)
			entry.State = Matched
		}
	}
	owner, mapping, attributed := c.index.Attribute(prefix)
	if attributed {
		_, v4, _ := addrplan.Decode(prefix)
		sp := c.byRef[owner.Scope]
		containing := sp.attach(name, owner.Site, v4, mapping)
		for _, p := range containing {
			entry.Pools = append(entry.Pools, p.cidr)
		}
		if len(containing) > 0 {
			entry.State = Matched
			entry.Tenant = owner.Scope.EventTenant()
			entry.Space = owner.Scope.Name
			entry.Mappings = []addrplan.Mapping{mapping}
		}
	}
	slices.Sort(entry.Pools)
	return entry, nil
}

// reserved settles every pool's state and returns the rows in report order:
// the default space, then each named space by tenant and space name.
func (c *comparison) reserved() []Reserved {
	rows := make([]Reserved, 0, len(c.defaults))
	for _, p := range c.defaults {
		p.state = defaultState(p)
		rows = append(rows, p.row())
	}
	for _, sp := range c.spaces {
		for _, p := range sp.pools {
			p.state = sp.state(p)
		}
		for _, p := range sp.pools {
			rows = append(rows, p.row())
		}
	}
	return rows
}

func contains(pool, authored netip.Prefix) bool {
	if pool.Bits() <= authored.Bits() && pool.Contains(authored.Addr()) {
		return true
	}
	if unmapped, ok := ipcalc.Unmap4In6(pool); ok {
		pool = unmapped
	}
	if unmapped, ok := ipcalc.Unmap4In6(authored); ok {
		authored = unmapped
	}
	return pool.Bits() <= authored.Bits() && pool.Contains(authored.Addr())
}

func overlaps(a, b netip.Prefix) (bool, error) {
	return addrspace.Overlaps(a.String(), b.String())
}

// uniqueNames drops repeats of the set names that appended consecutively.
func uniqueNames(names []string) []string {
	out := slices.Compact(names)
	if out == nil {
		return make([]string, 0)
	}
	return out
}

func sortMappings(mappings []addrplan.Mapping) []addrplan.Mapping {
	slices.SortFunc(mappings, func(a, b addrplan.Mapping) int {
		return cmp.Or(
			cmp.Compare(len(a.SiteID), len(b.SiteID)),
			strings.Compare(a.SiteID, b.SiteID),
			strings.Compare(a.CIDR, b.CIDR),
		)
	})
	return slices.CompactFunc(mappings, func(a, b addrplan.Mapping) bool { return a.Label == b.Label })
}
