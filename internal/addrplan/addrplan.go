// Package addrplan relates 4via6 prefixes to the site IDs an address space
// maps. It holds no state and reads none: callers pass the mappings, as site ID
// to site.
package addrplan

import (
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strconv"

	"github.com/rshade/tsacl/pkg/ipcalc"
	"github.com/rshade/tsacl/pkg/policycore/addrspace"
)

// Mapping is the 4via6 identity of an IPv4 prefix at one site.
type Mapping struct {
	// Label is tsipam's notation, 4via6:<site ID>:<site>:<CIDR>.
	Label  string `json:"label"`
	SiteID string `json:"site_id"`
	Site   string `json:"site"`
	CIDR   string `json:"cidr"`
	// Route is the via prefix that encodes the site ID and CIDR.
	Route string `json:"route"`
}

// Label formats a 4via6 label. A site may hold a colon, but the site ID and an
// IPv4 CIDR cannot, so the label still parses.
func Label(siteID, site, cidr string) string {
	return fmt.Sprintf("4via6:%s:%s:%s", siteID, site, cidr)
}

// Decode returns the decimal site ID and IPv4 prefix a via prefix encodes.
func Decode(via netip.Prefix) (string, netip.Prefix, bool) {
	siteID, v4, ok := addrspace.UnmapVia(via)
	if !ok {
		return "", netip.Prefix{}, false
	}
	return strconv.FormatUint(uint64(siteID), 10), v4, true
}

// PoolMappings returns the identities of a pool of site, one for each site ID
// bound to it, ordered by ID. An IPv6 pool has none.
func PoolMappings(sites map[string]string, site string, pool netip.Prefix) []Mapping {
	pool = Normalize(pool)
	var out []Mapping
	for _, id := range SortedIDs(sites) {
		if sites[id] != site {
			continue
		}
		if mapping, ok := mappingOf(id, site, pool); ok {
			out = append(out, mapping)
		}
	}
	return out
}

func mappingOf(id, site string, v4 netip.Prefix) (Mapping, bool) {
	number, err := strconv.ParseUint(id, 10, 32)
	if err != nil {
		return Mapping{}, false
	}
	route, ok := addrspace.MapVia(uint32(number), v4)
	if !ok {
		return Mapping{}, false
	}
	return Mapping{
		Label: Label(id, site, v4.String()), SiteID: id, Site: site, CIDR: v4.String(), Route: route.String(),
	}, true
}

// Reaches reports whether a mapped site ID reaches the pools of site.
func Reaches(sites map[string]string, site string) bool {
	return slices.Contains(slices.Collect(maps.Values(sites)), site)
}

// Taken returns the IPv4 prefixes that routes carry to any mapped site ID.
func Taken(sites map[string]string, routes []netip.Prefix) []netip.Prefix {
	var out []netip.Prefix
	for _, route := range routes {
		id, v4, ok := Decode(route)
		if _, mapped := sites[id]; ok && mapped {
			out = append(out, v4)
		}
	}
	return out
}

// Normalize masks a prefix and reduces an IPv4-mapped one to IPv4.
func Normalize(prefix netip.Prefix) netip.Prefix {
	if unmapped, ok := ipcalc.Unmap4In6(prefix); ok {
		prefix = unmapped
	}
	return prefix.Masked()
}

// SortedIDs returns the mapped site IDs in numeric order.
func SortedIDs(sites map[string]string) []string {
	return slices.SortedFunc(maps.Keys(sites), func(a, b string) int {
		left, leftErr := strconv.Atoi(a)
		right, rightErr := strconv.Atoi(b)
		if leftErr == nil && rightErr == nil {
			return left - right
		}
		return len(a) - len(b)
	})
}

// Owner is the scope and site that a site ID is mapped to.
type Owner[S any] struct {
	Scope S
	Site  string
}

// Index attributes via prefixes to the scopes that map their site IDs.
type Index[S any] struct {
	owners map[string]Owner[S]
}

// Add records the mappings of one scope.
func (x *Index[S]) Add(scope S, sites map[string]string) {
	if x.owners == nil {
		x.owners = make(map[string]Owner[S], len(sites))
	}
	for id, site := range sites {
		x.owners[id] = Owner[S]{Scope: scope, Site: site}
	}
}

// Attribute returns who maps the site ID of a via prefix, with the identity the
// prefix has there. ok is false for any other prefix.
func (x *Index[S]) Attribute(via netip.Prefix) (Owner[S], Mapping, bool) {
	id, v4, ok := Decode(via)
	if !ok {
		return Owner[S]{}, Mapping{}, false
	}
	owner, mapped := x.owners[id]
	if !mapped {
		return Owner[S]{}, Mapping{}, false
	}
	mapping, ok := mappingOf(id, owner.Site, v4)
	return owner, mapping, ok
}
