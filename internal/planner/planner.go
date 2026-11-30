// Package planner compares a validated registry snapshot with live allocation
// evidence. It performs no I/O and never infers physical-site ownership.
package planner

import (
	"cmp"
	"net/netip"
	"slices"
	"strconv"

	"github.com/rshade/tsipam/internal/addrplan"
	"github.com/rshade/tsipam/internal/devices"
	"github.com/rshade/tsipam/internal/registry"
)

const (
	KindSiteID         = "site_id"
	KindSubnetPool     = "subnet_pool"
	KindServiceAddress = "service_address"
	KindUDPPort        = "udp_port"
	Matched            = "matched"
	ReservedOnly       = "reserved_but_unadvertised"
	LiveOnly           = "unreserved_but_live"
	Conflict           = "conflict"
	// OriginSources marks a row compared with a space's sources. A row
	// compared with the tailnet has no origin.
	OriginSources = "sources"
	External      = "external"
)

// Entry describes one declared or undeclared allocation, with live evidence.
// Tenant and Space name the named space an entry belongs to; both are empty in
// the default space.
type Entry struct {
	Kind     string
	State    string
	Key      string
	Expected string
	Observed []string
	Routes   []string
	Tenant   string             `json:",omitempty"`
	Space    string             `json:",omitempty"`
	Mappings []addrplan.Mapping `json:",omitempty"`
	Origin   string             `json:",omitempty"`
}

// Report contains the deterministic comparison result and explicit exclusions.
type Report struct {
	Entries    []Entry
	DriftCount int
	Excluded   []string
}

// SourceObservation is one prefix the sources of a space report, with its
// evidence label, <source>/<resource>.
type SourceObservation struct {
	Prefix   netip.Prefix
	Evidence string
}

// Origins are the live states a comparison reads. Sources holds the
// observations of every selected space that declares sources; a selected space
// with none read is an error, never an empty network.
type Origins struct {
	Tailnet devices.Snapshot
	Sources map[registry.SpaceRef][]SourceObservation
	// Only limits the comparison to chosen origins. nil compares every origin.
	Only *Selection
}

// Selection is what --only chose: the tailnet, and spaces whose sources to
// compare. Every origin left out is named in Report.Excluded.
type Selection struct {
	Tailnet bool
	Spaces  map[registry.SpaceRef]bool
}

func (o Origins) tailnet() bool {
	return o.Only == nil || o.Only.Tailnet
}

func (o Origins) sources(ref registry.SpaceRef) bool {
	return o.Only == nil || o.Only.Spaces[ref]
}

// ExcludedTailnet names a tailnet --only left out.
const ExcludedTailnet = "tailnet"

// ExcludedSources names the sources of a space --only left out: by its name in
// the default tenant, and as tenant/space otherwise.
func ExcludedSources(ref registry.SpaceRef) string {
	if ref.Tenant == registry.DefaultTenant {
		return "sources:" + ref.Name
	}
	return "sources:" + ref.Tenant + "/" + ref.Name
}

// Compare compares allocations with the tailnet alone. A registry that declares
// sources needs CompareOrigins.
func Compare(reg registry.Allocations, live devices.Snapshot) (Report, error) {
	return CompareOrigins(reg, Origins{Tailnet: live})
}

// CompareOrigins requires allocations loaded by registry.Ledger.LoadForPlanning.
// Malformed live data is an error, never an absent allocation or a partial
// clean result.
func CompareOrigins(reg registry.Allocations, origins Origins) (Report, error) {
	routes, sites, err := routeInventory(origins.Tailnet.Devices)
	if err != nil {
		return Report{}, err
	}
	services, err := serviceInventory(origins.Tailnet.Services)
	if err != nil {
		return Report{}, err
	}
	pools, excluded, err := compareSubnetPools(reg, routes, origins)
	if err != nil {
		return Report{}, err
	}
	var entries []Entry
	if origins.tailnet() {
		entries = compareSiteIDs(reg.SiteIDs, sites)
	} else {
		excluded = append(excluded, ExcludedTailnet)
	}
	entries = append(entries, pools...)
	if origins.tailnet() {
		entries = append(entries, compareServiceAddresses(reg.ServiceAddresses, services)...)
	}
	result := Report{Excluded: append(excluded, KindUDPPort)}
	slices.Sort(result.Excluded)
	for index := range entries {
		entry := &entries[index]
		entry.Observed = sortedUnique(entry.Observed)
		entry.Routes = sortedUnique(entry.Routes)
		entry.Mappings = sortedMappings(entry.Mappings)
		if entry.State != Matched && entry.State != External {
			result.DriftCount++
		}
	}
	sortEntries(entries)
	result.Entries = entries
	return result, nil
}

func sortedUnique(values []string) []string {
	result := append([]string{}, values...)
	slices.Sort(result)
	return slices.Compact(result)
}

func sortedMappings(values []addrplan.Mapping) []addrplan.Mapping {
	if len(values) == 0 {
		return nil
	}
	result := slices.Clone(values)
	slices.SortFunc(result, compareMappings)
	return slices.Compact(result)
}

func compareMappings(left, right addrplan.Mapping) int {
	leftID, _ := strconv.Atoi(left.SiteID)
	rightID, _ := strconv.Atoi(right.SiteID)
	if order := cmp.Compare(leftID, rightID); order != 0 {
		return order
	}
	return comparePrefixes(netip.MustParsePrefix(left.CIDR), netip.MustParsePrefix(right.CIDR))
}

func comparePrefixes(left, right netip.Prefix) int {
	if order := left.Addr().Compare(right.Addr()); order != 0 {
		return order
	}
	return cmp.Compare(left.Bits(), right.Bits())
}

const (
	rankSiteID = iota
	rankSubnetPool
	rankServiceAddress
)

func kindRank(kind string) int {
	switch kind {
	case KindSiteID:
		return rankSiteID
	case KindSubnetPool:
		return rankSubnetPool
	default:
		return rankServiceAddress
	}
}

func sortEntries(entries []Entry) {
	slices.SortFunc(entries, compareEntries)
}

func compareEntries(left, right Entry) int {
	if order := cmp.Compare(kindRank(left.Kind), kindRank(right.Kind)); order != 0 {
		return order
	}
	switch left.Kind {
	case KindSiteID:
		leftID, _ := strconv.Atoi(left.Key)
		rightID, _ := strconv.Atoi(right.Key)
		return cmp.Compare(leftID, rightID)
	case KindSubnetPool:
		return comparePoolEntries(left, right)
	default:
		return netip.MustParseAddr(left.Key).Compare(netip.MustParseAddr(right.Key))
	}
}

func comparePoolEntries(left, right Entry) int {
	if order := cmp.Compare(left.Tenant, right.Tenant); order != 0 {
		return order
	}
	if order := cmp.Compare(left.Space, right.Space); order != 0 {
		return order
	}
	if order := comparePrefixes(netip.MustParsePrefix(left.Key), netip.MustParsePrefix(right.Key)); order != 0 {
		return order
	}
	if order := cmp.Compare(left.Origin, right.Origin); order != 0 {
		return order
	}
	if order := cmp.Compare(left.State, right.State); order != 0 {
		return order
	}
	return cmp.Compare(left.Expected, right.Expected)
}
