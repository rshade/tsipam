package addrplan_test

import (
	"net/netip"
	"reflect"
	"testing"

	"github.com/rshade/tsipam/internal/addrplan"
)

const (
	boston20   = "fd7a:115c:a1e0:b1a:0:14:a00:0/120"
	boston3    = "fd7a:115c:a1e0:b1a:0:3:a00:0/120"
	pool       = "10.0.0.0/24"
	viaDefault = "fd7a:115c:a1e0:b1a:0:3::/96"
)

func prefixes(texts ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(texts))
	for i, text := range texts {
		out[i] = netip.MustParsePrefix(text)
	}
	return out
}

func TestDecode(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, via, id, v4 string
		ok                bool
	}{
		{"decimal and hex agree", boston3, "3", pool, true},
		{"hex spelling is not decimal", boston20, "20", pool, true},
		{"embedded default route", viaDefault, "3", "0.0.0.0/0", true},
		{"wider than a site", "fd7a:115c:a1e0:b1a::/64", "", "", false},
		{"IPv4", pool, "", "", false},
		{"IPv6", "2001:db8::/48", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			id, v4, ok := addrplan.Decode(netip.MustParsePrefix(tc.via))
			if ok != tc.ok || id != tc.id || ok && v4.String() != tc.v4 {
				t.Errorf("Decode(%s) = %q, %s, %t", tc.via, id, v4, ok)
			}
		})
	}
}

func TestPoolMappings(t *testing.T) {
	t.Parallel()
	sites := map[string]string{"20": "Boston", "3": "Boston", "4": "Chicago", "5": "a:b"}
	mapping := func(id, site, route string) addrplan.Mapping {
		return addrplan.Mapping{
			Label: "4via6:" + id + ":" + site + ":" + pool, SiteID: id, Site: site, CIDR: pool, Route: route,
		}
	}
	for _, tc := range []struct {
		name, site, pool string
		want             []addrplan.Mapping
	}{
		{
			"two IDs of one site in numeric order", "Boston", pool,
			[]addrplan.Mapping{mapping("3", "Boston", boston3), mapping("20", "Boston", boston20)},
		},
		{
			"another site of the space", "Chicago", pool,
			[]addrplan.Mapping{mapping("4", "Chicago", "fd7a:115c:a1e0:b1a:0:4:a00:0/120")},
		},
		{
			"site label with a colon", "a:b", pool,
			[]addrplan.Mapping{mapping("5", "a:b", "fd7a:115c:a1e0:b1a:0:5:a00:0/120")},
		},
		{"IPv4-mapped pool", "Chicago", "::ffff:10.0.0.0/120", []addrplan.Mapping{
			mapping("4", "Chicago", "fd7a:115c:a1e0:b1a:0:4:a00:0/120"),
		}},
		{"unmapped site", "Austin", pool, nil},
		{"IPv6 pool", "Boston", "2001:db8::/48", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := addrplan.PoolMappings(sites, tc.site, netip.MustParsePrefix(tc.pool))
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("PoolMappings = %+v, want %+v", got, tc.want)
			}
		})
	}
	if addrplan.Reaches(sites, "Austin") || !addrplan.Reaches(sites, "Chicago") {
		t.Error("Reaches does not follow the mapped sites")
	}
}

func TestIndexAttributesToTenantSpaceAndSite(t *testing.T) {
	t.Parallel()
	type scope struct{ tenant, space string }
	acme, globex := scope{"acme", "corp"}, scope{"globex", "corp"}
	var index addrplan.Index[scope]
	index.Add(acme, map[string]string{"20": "Boston", "14": "Chicago"})
	index.Add(globex, map[string]string{"3": "Boston"})
	for _, tc := range []struct {
		name, via string
		owner     addrplan.Owner[scope]
		label     string
		ok        bool
	}{
		{
			"hex 14 is site 20, though 14 is reserved too", boston20,
			addrplan.Owner[scope]{Scope: acme, Site: "Boston"}, "4via6:20:Boston:10.0.0.0/24", true,
		},
		{
			"second site of one space", "fd7a:115c:a1e0:b1a:0:e:a00:0/120",
			addrplan.Owner[scope]{Scope: acme, Site: "Chicago"}, "4via6:14:Chicago:10.0.0.0/24", true,
		},
		{
			"equal names in another tenant", boston3,
			addrplan.Owner[scope]{Scope: globex, Site: "Boston"}, "4via6:3:Boston:10.0.0.0/24", true,
		},
		{
			"embedded default route", viaDefault,
			addrplan.Owner[scope]{Scope: globex, Site: "Boston"}, "4via6:3:Boston:0.0.0.0/0", true,
		},
		{"unmapped ID", "fd7a:115c:a1e0:b1a:0:9:a00:0/120", addrplan.Owner[scope]{}, "", false},
		{"IPv6", "2001:db8::/48", addrplan.Owner[scope]{}, "", false},
		{"IPv4", pool, addrplan.Owner[scope]{}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			owner, mapping, ok := index.Attribute(netip.MustParsePrefix(tc.via))
			if ok != tc.ok || owner != tc.owner || mapping.Label != tc.label {
				t.Errorf("Attribute(%s) = %+v, %+v, %t", tc.via, owner, mapping, ok)
			}
			if ok && mapping.Route != netip.MustParsePrefix(tc.via).String() {
				t.Errorf("route = %s, want %s", mapping.Route, tc.via)
			}
		})
	}
}

func TestTakenKeepsEveryMappedSite(t *testing.T) {
	t.Parallel()
	got := addrplan.Taken(
		map[string]string{"3": "Boston", "20": "Chicago"},
		prefixes(boston3, boston20, "fd7a:115c:a1e0:b1a:0:9:a00:0/120", pool, "2001:db8::/48", viaDefault),
	)
	if want := prefixes(pool, pool, "0.0.0.0/0"); !reflect.DeepEqual(got, want) {
		t.Errorf("Taken = %v, want %v", got, want)
	}
}
