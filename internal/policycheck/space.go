package policycheck

import (
	"cmp"
	"errors"
	"net/netip"

	"github.com/rshade/tsipam/internal/addrplan"
	"github.com/rshade/tsipam/internal/registry"
)

// pool is one reservation under comparison. Named-space prefixes are
// normalized to IPv4 where they map to it; default-space prefixes keep their
// spelling because containment of native IPv6 prefixes depends on it.
type pool struct {
	space    registry.SpaceRef
	cidr     string
	prefix   netip.Prefix
	site     string
	external bool
	ipsets   []string
	mappings []addrplan.Mapping
	state    string
}

// space is a named address space: the site IDs it maps and its pools. vias
// holds the prefixes of every via route decoded to one of its site IDs.
type space struct {
	ref   registry.SpaceRef
	sites map[string]string
	pools []*pool
	vias  []netip.Prefix
}

func newPool(ref registry.SpaceRef, cidr string, entry registry.PoolEntry) (*pool, error) {
	prefix, err := netip.ParsePrefix(cidr)
	if err != nil {
		return nil, errors.New("registry subnet pool has an invalid CIDR")
	}
	if ref.IsDefault() {
		prefix = prefix.Masked()
	} else {
		prefix = addrplan.Normalize(prefix)
	}
	return &pool{space: ref, cidr: cidr, prefix: prefix, site: entry.Site, external: entry.External()}, nil
}

func (p *pool) ipv4() bool {
	return p.prefix.Addr().Is4()
}

func (p *pool) referenced() bool {
	return len(p.ipsets) > 0
}

func (p *pool) row() Reserved {
	return Reserved{
		CIDR:     p.cidr,
		Site:     p.site,
		State:    p.state,
		IPSets:   uniqueNames(p.ipsets),
		Tenant:   p.space.EventTenant(),
		Space:    p.space.Name,
		Mappings: sortMappings(p.mappings),
	}
}

// attach records a via route decoded to one of the site IDs of s. It references
// the pools of site that it overlaps, and returns the ones that contain it.
func (s *space) attach(name, site string, v4 netip.Prefix, mapping addrplan.Mapping) []*pool {
	s.vias = append(s.vias, v4)
	var containing []*pool
	for _, p := range s.pools {
		if !p.ipv4() || p.site != site {
			continue
		}
		if p.prefix.Overlaps(v4) {
			p.ipsets = append(p.ipsets, name)
		}
		if contains(p.prefix, v4) {
			p.mappings = append(p.mappings, mapping)
			containing = append(containing, p)
		}
	}
	return containing
}

// state classifies a pool of s. Only IPv4 pools of a site that a mapped ID
// reaches are compared; an external pool is compared only when a via route of
// the space overlaps it.
func (s *space) state(p *pool) string {
	switch {
	case !p.ipv4(), !addrplan.Reaches(s.sites, p.site):
		return External
	case p.external && !s.reached(p.prefix):
		return External
	case p.referenced():
		return Matched
	default:
		return ReservedButUnreferenced
	}
}

func (s *space) reached(prefix netip.Prefix) bool {
	for _, via := range s.vias {
		if via.Overlaps(prefix) {
			return true
		}
	}
	return false
}

func defaultState(p *pool) string {
	switch {
	case p.referenced():
		return Matched
	case p.external:
		return External
	default:
		return ReservedButUnreferenced
	}
}

// poolOrder sorts pools by space, then by address and prefix length. Pools
// whose prefixes normalize to the same value keep their spelling order.
func poolOrder(a, b *pool) int {
	return cmp.Or(
		compareSpaces(a.space, b.space),
		comparePrefixes(a.prefix, b.prefix),
		cmp.Compare(a.cidr, b.cidr),
	)
}

// compareSpaces orders named spaces by tenant, with the default tenant first
// (its EventTenant is ""), then by name. The default space is never compared
// with a named one: the report emits it on its own.
func compareSpaces(a, b registry.SpaceRef) int {
	return cmp.Or(
		cmp.Compare(a.EventTenant(), b.EventTenant()),
		cmp.Compare(a.Name, b.Name),
	)
}
