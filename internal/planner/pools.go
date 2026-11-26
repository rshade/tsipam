package planner

import (
	"maps"
	"net/netip"
	"slices"

	"github.com/rshade/tsipam/internal/addrplan"
	"github.com/rshade/tsipam/internal/registry"
)

// live is one advertised route as a space sees it. In the default space it is
// the route itself. In a named space it is the IPv4 prefix that a via route
// encodes, bound to the site that the via route's site ID maps there.
type live struct {
	prefix netip.Prefix
	route  netip.Prefix
	site   string
	owners []string
	// mapping is the 4via6 identity of an attributed route, nil otherwise.
	mapping *addrplan.Mapping
	// defaultRoute is a route to 0.0.0.0/0 or ::/0, or a via route whose
	// embedded prefix is /0. It never conflicts with external space.
	defaultRoute bool
	// reportUncovered is false for an attributed route in the default space,
	// which belongs to a named space and is never unreserved there.
	reportUncovered bool
}

type evidenceSet struct {
	owners   []string
	routes   []string
	mappings []addrplan.Mapping
}

func (e *evidenceSet) add(item live) {
	e.owners = append(e.owners, item.owners...)
	e.routes = append(e.routes, item.route.String())
	if item.mapping != nil {
		e.mappings = append(e.mappings, *item.mapping)
	}
}

func (e *evidenceSet) entry(kind, state, key, expected string, ref registry.SpaceRef) Entry {
	return Entry{
		Kind: kind, State: state, Key: key, Expected: expected,
		Observed: e.owners, Routes: e.routes, Mappings: e.mappings,
		Tenant: ref.EventTenant(), Space: ref.Name,
	}
}

type namedSpace struct {
	ref   registry.SpaceRef
	entry registry.SpaceEntry
}

func compareSubnetPools(reg registry.Allocations, routes map[netip.Prefix][]string) []Entry {
	spaces := namedSpaces(reg.Tenants)
	var index addrplan.Index[registry.SpaceRef]
	for _, space := range spaces {
		index.Add(space.ref, space.entry.Sites)
	}
	defaultLives, named := spaceLives(routes, &index)
	entries := comparePlane(registry.SpaceRef{}, reg.SubnetPools, nil, defaultLives)
	for _, space := range spaces {
		entries = append(entries, comparePlane(space.ref, space.entry.Pools, space.entry.Sites, named[space.ref])...)
	}
	return entries
}

func namedSpaces(tenants map[string]registry.TenantEntry) []namedSpace {
	var spaces []namedSpace
	for _, tenantName := range slices.Sorted(maps.Keys(tenants)) {
		tenantSpaces := tenants[tenantName].Spaces
		for _, spaceName := range slices.Sorted(maps.Keys(tenantSpaces)) {
			spaces = append(spaces, namedSpace{
				ref:   registry.SpaceRef{Tenant: tenantName, Name: spaceName},
				entry: tenantSpaces[spaceName],
			})
		}
	}
	return spaces
}

// spaceLives sorts the advertised routes into the planes they are compared in.
// The default space sees every route. A named space sees the decoded IPv4
// prefixes of the via routes whose site IDs it maps.
func spaceLives(
	routes map[netip.Prefix][]string,
	index *addrplan.Index[registry.SpaceRef],
) ([]live, map[registry.SpaceRef][]live) {
	var defaultLives []live
	named := make(map[registry.SpaceRef][]live)
	for route, owners := range routes {
		owner, mapping, attributed := index.Attribute(route)
		if !attributed {
			defaultLives = append(defaultLives, live{
				prefix: route, route: route, owners: owners,
				defaultRoute: isDefaultRoute(route), reportUncovered: true,
			})
			continue
		}
		_, v4, _ := addrplan.Decode(route)
		v4 = addrplan.Normalize(v4)
		defaultLives = append(defaultLives, live{
			prefix: route, route: route, owners: owners, mapping: &mapping,
			defaultRoute: v4.Bits() == 0,
		})
		named[owner.Scope] = append(named[owner.Scope], live{
			prefix: v4, route: route, site: owner.Site, owners: owners, mapping: &mapping,
			defaultRoute: v4.Bits() == 0, reportUncovered: true,
		})
	}
	return defaultLives, named
}

func isDefaultRoute(route netip.Prefix) bool {
	if route.Bits() == 0 {
		return true
	}
	_, v4, ok := addrplan.Decode(route)
	return ok && v4.Bits() == 0
}

// plane is one space's pools compared with the routes that space sees.
type plane struct {
	ref        registry.SpaceRef
	sites      map[string]string
	lives      []live
	covered    []bool
	conflicted []bool
}

// comparePlane compares the pools of one space with the routes that space sees.
// sites is nil in the default space, where a pool is not tied to a site.
func comparePlane(
	ref registry.SpaceRef, pools map[string]registry.PoolEntry, sites map[string]string, lives []live,
) []Entry {
	current := &plane{
		ref: ref, sites: sites, lives: lives,
		covered: make([]bool, len(lives)), conflicted: make([]bool, len(lives)),
	}
	entries := make([]Entry, 0, len(pools)+len(lives))
	for key, pool := range pools {
		prefix := addrplan.Normalize(netip.MustParsePrefix(key))
		if current.external(pool, prefix) {
			entries = append(entries, current.externalEntry(key, pool, prefix))
			continue
		}
		entries = append(entries, current.routedEntry(key, pool, prefix))
	}
	return append(entries, current.uncoveredEntries()...)
}

func (p *plane) named() bool {
	return !p.ref.IsDefault()
}

// external reports whether a pool is kept out of the tailnet's routes: its usage
// is external, or it is IPv6 or unreachable in a named space.
func (p *plane) external(pool registry.PoolEntry, prefix netip.Prefix) bool {
	if pool.External() {
		return true
	}
	return p.named() && (prefix.Addr().Is6() || !addrplan.Reaches(p.sites, pool.Site))
}

// externalEntry is conflict when a live prefix overlaps an externally used pool.
// An unreachable pool that is not used externally never conflicts.
func (p *plane) externalEntry(key string, pool registry.PoolEntry, prefix netip.Prefix) Entry {
	var conflicts evidenceSet
	if pool.External() {
		for index, item := range p.lives {
			if item.defaultRoute || !overlaps(prefix, item.prefix) {
				continue
			}
			p.conflicted[index] = true
			conflicts.add(item)
		}
	}
	state := External
	if len(conflicts.routes) > 0 {
		state = Conflict
	}
	return conflicts.entry(KindSubnetPool, state, key, pool.Site, p.ref)
}

func (p *plane) routedEntry(key string, pool registry.PoolEntry, prefix netip.Prefix) Entry {
	var matches evidenceSet
	for index, item := range p.lives {
		if !contains(prefix, item.prefix) || (p.named() && item.site != pool.Site) {
			continue
		}
		p.covered[index] = true
		matches.add(item)
	}
	state := ReservedOnly
	if len(matches.routes) > 0 {
		state = Matched
	}
	return matches.entry(KindSubnetPool, state, key, pool.Site, p.ref)
}

func (p *plane) uncoveredEntries() []Entry {
	uncovered := make(map[netip.Prefix]evidenceSet)
	for index, item := range p.lives {
		if p.covered[index] || p.conflicted[index] || !item.reportUncovered {
			continue
		}
		set := uncovered[item.prefix]
		set.add(item)
		uncovered[item.prefix] = set
	}
	entries := make([]Entry, 0, len(uncovered))
	for prefix, set := range uncovered {
		entries = append(entries, set.entry(KindSubnetPool, LiveOnly, prefix.String(), "", p.ref))
	}
	return entries
}

func sameFamily(left, right netip.Prefix) bool {
	return left.Addr().BitLen() == right.Addr().BitLen()
}

// contains reports whether pool holds all of prefix.
func contains(pool, prefix netip.Prefix) bool {
	return sameFamily(pool, prefix) && pool.Bits() <= prefix.Bits() && pool.Contains(prefix.Addr())
}

// overlaps reports whether either prefix holds the other. CIDR blocks either nest
// or are disjoint, so one shared address is enough.
func overlaps(left, right netip.Prefix) bool {
	return sameFamily(left, right) && (left.Contains(right.Addr()) || right.Contains(left.Addr()))
}
