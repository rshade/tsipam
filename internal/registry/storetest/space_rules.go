package storetest

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/rshade/tsipam/internal/addrplan"
	"github.com/rshade/tsipam/internal/registry"
)

const (
	spaceBlockSize = 24
	maxNameLength  = 63
	rulePool       = "10.0.0.0/16"
	ruleCIDR       = "10.0.0.0/24"
	nextCIDR       = "10.0.1.0/24"
	ipv6CIDR       = "2001:db8::/48"
	thirdCIDR      = "10.0.2.0/24"
	tailnetCIDR    = "10.0.3.0/24"
	plant          = "plant"
	viaSite20      = "fd7a:115c:a1e0:b1a:0:14:a00:0/120"
)

// spaceLedger holds site IDs 3, 4, 14, and 20, and the spaces of seedSpaces.
func spaceLedger(t *testing.T, store registry.Store) *registry.Ledger {
	t.Helper()
	seedSpaces(t, store)
	led := registry.NewLedger(store, nil)
	for id, site := range map[string]string{"3": boston, "4": chicago, "14": "fourteen", "20": "acme-boston"} {
		if _, _, _, _, err := led.ReserveSiteID(
			context.Background(), contractTailnet, id, site, registry.ReservationMetadata{},
		); err != nil {
			t.Fatal(err)
		}
	}
	return led
}

func runSpaceRules(t *testing.T, newStore NewStore) {
	t.Helper()
	for _, testCase := range []struct {
		name string
		run  func(*testing.T, *registry.Ledger)
	}{
		{"invalid input", spaceRulesInvalid},
		{"collisions", spaceRulesCollisions},
		{"in use", spaceRulesInUse},
		{"idempotent repeats", spaceRulesRepeats},
		{"lists", spaceRulesLists},
		{"mapping by via prefix", spaceRulesVia},
		{"pools stay in their space", spaceRulesPools},
		{"usage", spaceRulesUsage},
		{"pool mappings", spaceRulesMappings},
		{"allocation", spaceRulesAllocation},
		{"ticket replay", spaceRulesTickets},
		{"live read", spaceRulesLiveRead},
		{"loading for comparison", spaceRulesLoad},
	} {
		t.Run("space rules/"+testCase.name, func(t *testing.T) {
			t.Parallel()
			testCase.run(t, spaceLedger(t, newStore(t)))
		})
	}
	t.Run("space rules/dangling mapping", func(t *testing.T) {
		t.Parallel()
		spaceRulesDangling(t, newStore(t))
	})
	t.Run("space rules/nothing is created by a mistake", func(t *testing.T) {
		t.Parallel()
		spaceRulesCreateNothing(t, newStore(t))
	})
}

func mapSite(led *registry.Ledger, ref registry.SpaceRef, id, site string) error {
	_, _, _, err := led.MapSite(context.Background(), contractTailnet, ref, id, site)
	return err
}

func reserveIn(led *registry.Ledger, ref registry.SpaceRef, cidr, site string) error {
	_, err := led.ReserveSubnetPool(context.Background(), contractTailnet, registry.PoolRequest{
		Space: ref, CIDR: cidr, Site: site,
	})
	return err
}

func allocateIn(
	led *registry.Ledger, ref registry.SpaceRef, ticket string, live ...string,
) (registry.PoolResult, error) {
	return led.AllocateSubnetPool(context.Background(), contractTailnet, registry.AllocationRequest{
		Space: ref, Pool: rulePool, Size: spaceBlockSize, Site: boston, Ticket: ticket,
		LiveTaken: live, LiveRead: live != nil,
	})
}

func must(t *testing.T, errs ...error) {
	t.Helper()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
}

func spaceRulesInvalid(t *testing.T, led *registry.Ledger) {
	t.Helper()
	ctx := context.Background()
	unknownSpace := registry.SpaceRef{Tenant: acme, Name: unknown}
	unknownTenant := registry.SpaceRef{Tenant: nobody, Name: corp}
	none := registry.ReservationMetadata{}
	calls := map[string]func() error{
		"reserve the default tenant": func() error {
			_, _, _, err := led.ReserveTenant(ctx, contractTailnet, "default", none)
			return err
		},
		"reserve a variant of the default tenant": func() error {
			_, _, _, err := led.ReserveTenant(ctx, contractTailnet, "Default", none)
			return err
		},
		"reserve a tenant with a separator": func() error {
			_, _, _, err := led.ReserveTenant(ctx, contractTailnet, "a:b", none)
			return err
		},
		"release the default tenant": func() error {
			_, _, err := led.ReleaseTenant(ctx, contractTailnet, "default")
			return err
		},
		"reserve the default space": func() error {
			_, _, err := led.ReserveSpace(ctx, contractTailnet, registry.SpaceRef{}, none)
			return err
		},
		"release the default space": func() error {
			_, err := led.ReleaseSpace(ctx, contractTailnet, registry.SpaceRef{})
			return err
		},
		"map the default space": func() error { return mapSite(led, registry.SpaceRef{}, "3", "") },
		"reserve a space of no tenant": func() error {
			_, _, err := led.ReserveSpace(ctx, contractTailnet, unknownTenant, none)
			return err
		},
		"list spaces of no tenant": func() error {
			_, err := led.ListSpaces(ctx, contractTailnet, nobody)
			return err
		},
		"map an unknown space":           func() error { return mapSite(led, unknownSpace, "3", "") },
		"map an unreserved ID":           func() error { return mapSite(led, acmeCorp, "9", "") },
		"map an ID above the range":      func() error { return mapSite(led, acmeCorp, "65536", "") },
		"map a prefix that is not 4via6": func() error { return mapSite(led, acmeCorp, ipv6CIDR, "") },
		"map a malformed prefix":         func() error { return mapSite(led, acmeCorp, "fd7a:nope/120", "") },
		"map with an invalid site":       func() error { return mapSite(led, acmeCorp, "3", "a\x07b") },
		"reserve a pool in no space":     func() error { return reserveIn(led, unknownSpace, sharedCIDR, boston) },
		"reserve a pool in no tenant":    func() error { return reserveIn(led, unknownTenant, sharedCIDR, boston) },
		"allocate in no space": func() error {
			_, err := allocateIn(led, unknownSpace, "")
			return err
		},
		"list pools of no space": func() error {
			_, err := led.ListSubnetPools(ctx, contractTailnet, unknownSpace)
			return err
		},
		"release a pool in no space": func() error {
			_, _, err := led.ReleaseSubnetPool(ctx, contractTailnet, unknownSpace, sharedCIDR)
			return err
		},
		"unmap in no space": func() error {
			_, _, err := led.UnmapSite(ctx, contractTailnet, unknownSpace, "3")
			return err
		},
		"reserve a pool with a bad usage": func() error {
			_, err := led.ReserveSubnetPool(ctx, contractTailnet, registry.PoolRequest{
				Space: acmeCorp, CIDR: sharedCIDR, Site: boston, Usage: "transit",
			})
			return err
		},
	}
	for name, call := range calls {
		err := call()
		if _, ok := errors.AsType[*registry.InvalidInputError](err); !ok {
			t.Errorf("%s: error = %v, want invalid input", name, err)
		}
	}
	if pools, err := led.ListSubnetPools(ctx, contractTailnet, acmeCorp); err != nil || len(pools) != 0 {
		t.Errorf("pools = %v, %v; want none", pools, err)
	}
	for _, ref := range []struct{ tenant, space string }{
		{acme, ""}, {acme, registry.DefaultSpace}, {"", "Tailnet"}, {"", "a/b"}, {"", "-x"}, {"", strings.Repeat("a", maxNameLength+1)},
	} {
		if _, err := registry.NormalizeSpaceRef(ref.tenant, ref.space); err == nil {
			t.Errorf("tenant %q with space %q was accepted", ref.tenant, ref.space)
		}
	}
	for _, ref := range []struct{ tenant, space string }{{"", ""}, {"default", "tailnet"}} {
		if got, err := registry.NormalizeSpaceRef(ref.tenant, ref.space); err != nil || !got.IsDefault() {
			t.Errorf("tenant %q with space %q = %+v, %v", ref.tenant, ref.space, got, err)
		}
	}
}

func spaceRulesCollisions(t *testing.T, led *registry.Ledger) {
	t.Helper()
	ctx := context.Background()
	none := registry.ReservationMetadata{}
	_, _, _, err := led.ReserveTenant(ctx, contractTailnet, "ACME", none)
	if collision, ok := errors.AsType[*registry.NameCollisionError](err); !ok || collision.Existing != acme {
		t.Errorf("tenant case variant: %v", err)
	}
	_, _, err = led.ReserveSpace(ctx, contractTailnet, registry.SpaceRef{Tenant: acme, Name: "Corp"}, none)
	if collision, ok := errors.AsType[*registry.NameCollisionError](err); !ok || collision.Existing != corp {
		t.Errorf("space case variant: %v", err)
	}
	must(t, mapSite(led, acmeCorp, "3", ""))
	for name, call := range map[string]func() error{
		"another space":  func() error { return mapSite(led, acmeLab, "3", "") },
		"another tenant": func() error { return mapSite(led, globexCorp, "3", "") },
		"another site":   func() error { return mapSite(led, acmeCorp, "3", chicago) },
	} {
		collision, ok := errors.AsType[*registry.MappingCollisionError](call())
		if !ok || collision.Space != acmeCorp || collision.Site != boston || collision.ID != "3" {
			t.Errorf("%s: collision = %+v", name, collision)
		}
	}
}

func spaceRulesInUse(t *testing.T, led *registry.Ledger) {
	t.Helper()
	ctx := context.Background()
	must(t, mapSite(led, acmeCorp, "3", ""), reserveIn(led, acmeLab, sharedCIDR, boston))
	_, _, tenantErr := led.ReleaseTenant(ctx, contractTailnet, acme)
	_, mappedErr := led.ReleaseSpace(ctx, contractTailnet, acmeCorp)
	_, pooledErr := led.ReleaseSpace(ctx, contractTailnet, acmeLab)
	_, _, siteErr := led.ReleaseSiteID(ctx, contractTailnet, "3")
	for name, refusal := range map[string]struct {
		err  error
		want string
	}{
		"tenant":         {tenantErr, `tenant "acme" cannot be released: it has 2 address space(s)`},
		"mapped space":   {mappedErr, `space "corp" cannot be released: it holds 0 subnet pool(s) and maps 1 site ID(s)`},
		"space of pools": {pooledErr, `space "lab" cannot be released: it holds 1 subnet pool(s) and maps 0 site ID(s)`},
		"site ID":        {siteErr, `site ID 3 cannot be released: space "corp" of tenant "acme" maps it`},
	} {
		if _, ok := errors.AsType[*registry.InUseError](refusal.err); !ok || refusal.err.Error() != refusal.want {
			t.Errorf("%s: error = %v, want %s", name, refusal.err, refusal.want)
		}
	}
	_, unmapped, unmapErr := led.UnmapSite(ctx, contractTailnet, acmeCorp, "3")
	_, released, releaseErr := led.ReleaseSiteID(ctx, contractTailnet, "3")
	must(t, unmapErr, releaseErr)
	if !unmapped || !released {
		t.Errorf("unmapped = %t, released = %t, want both", unmapped, released)
	}
}

func spaceRulesRepeats(t *testing.T, led *registry.Ledger) {
	t.Helper()
	ctx := context.Background()
	owned := registry.ReservationMetadata{Owner: netops, ReservedAt: "2026-01-01T00:00:00Z"}
	type result struct {
		changed bool
		err     error
	}
	tenant := func(metadata registry.ReservationMetadata) result {
		_, _, changed, err := led.ReserveTenant(ctx, contractTailnet, acme, metadata)
		return result{changed, err}
	}
	space := func(metadata registry.ReservationMetadata) result {
		_, changed, err := led.ReserveSpace(ctx, contractTailnet, acmeCorp, metadata)
		return result{changed, err}
	}
	mapping := func() result {
		_, _, changed, err := led.MapSite(ctx, contractTailnet, acmeCorp, "3", "")
		return result{changed, err}
	}
	unmapping := func() result {
		_, changed, err := led.UnmapSite(ctx, contractTailnet, acmeCorp, "3")
		return result{changed, err}
	}
	release := func(ref registry.SpaceRef) result {
		changed, err := led.ReleaseSpace(ctx, contractTailnet, ref)
		return result{changed, err}
	}
	releaseTenant := func(name string) result {
		_, changed, err := led.ReleaseTenant(ctx, contractTailnet, name)
		return result{changed, err}
	}
	for index, step := range []struct {
		got  result
		want bool
	}{
		{tenant(registry.ReservationMetadata{}), false},
		{tenant(owned), true},
		{tenant(registry.ReservationMetadata{}), false},
		{space(registry.ReservationMetadata{}), false},
		{space(owned), true},
		{space(owned), false},
		{mapping(), true},
		{mapping(), false},
		{unmapping(), true},
		{unmapping(), false},
		{release(registry.SpaceRef{Tenant: acme, Name: unknown}), false},
		{release(acmeLab), true},
		{release(acmeLab), false},
		{releaseTenant(nobody), false},
	} {
		if step.got.err != nil || step.got.changed != step.want {
			t.Errorf("step %d: changed = %t, %v; want %t", index, step.got.changed, step.got.err, step.want)
		}
	}
}

func spaceRulesLists(t *testing.T, led *registry.Ledger) {
	t.Helper()
	ctx := context.Background()
	must(t, mapSite(led, acmeCorp, "20", boston), mapSite(led, acmeCorp, "3", "Bostn"))
	pools := map[string]string{sharedCIDR: boston, ipv6CIDR: boston, otherCIDR: chicago}
	for cidr, site := range pools {
		must(t, reserveIn(led, acmeCorp, cidr, site))
	}
	gotTenants, err := led.ListTenants(ctx, contractTailnet)
	must(t, err)
	wantTenants := []registry.TenantListing{
		{Name: registry.DefaultTenant},
		{Name: acme, SpaceCount: len([]registry.SpaceRef{acmeCorp, acmeLab})},
		{Name: globex, SpaceCount: 1},
	}
	if !reflect.DeepEqual(gotTenants, wantTenants) {
		t.Errorf("tenants = %+v, want %+v", gotTenants, wantTenants)
	}
	gotSpaces, err := led.ListSpaces(ctx, contractTailnet, acme)
	must(t, err)
	wantSpaces := []registry.SpaceListing{
		{Space: acmeCorp, PoolCount: len(pools), Mappings: []registry.SiteMapping{
			{SiteID: "3", Site: "Bostn"}, {SiteID: "20", Site: boston, PoolCount: 1},
		}},
		{Space: acmeLab, Mappings: []registry.SiteMapping{}},
	}
	if !reflect.DeepEqual(gotSpaces, wantSpaces) {
		t.Errorf("spaces = %+v, want %+v", gotSpaces, wantSpaces)
	}
	gotSpaces, err = led.ListSpaces(ctx, contractTailnet, "")
	if err != nil || gotSpaces == nil || len(gotSpaces) != 0 {
		t.Errorf("spaces of the default tenant = %#v, %v; want an empty list", gotSpaces, err)
	}
}

func spaceRulesVia(t *testing.T, led *registry.Ledger) {
	t.Helper()
	ctx := context.Background()
	id, site, changed, err := led.MapSite(ctx, contractTailnet, acmeCorp, viaSite20, boston)
	if err != nil || id != "20" || site != boston || !changed {
		t.Errorf("MapSite(via) = %s, %s, %t, %v; want 20", id, site, changed, err)
	}
	id, site, _, err = led.MapSite(ctx, contractTailnet, acmeCorp, "14", "")
	if err != nil || id != "14" || site != "fourteen" {
		t.Errorf("MapSite(14) = %s, %s, %v; want a bare value read as decimal", id, site, err)
	}
	id, changed, err = led.UnmapSite(ctx, contractTailnet, acmeCorp, viaSite20)
	if err != nil || id != "20" || !changed {
		t.Errorf("UnmapSite(via) = %s, %t, %v; want 20", id, changed, err)
	}
	if spaces, listErr := led.ListSpaces(ctx, contractTailnet, acme); listErr != nil ||
		len(spaces[0].Mappings) != 1 || spaces[0].Mappings[0].SiteID != "14" {
		t.Errorf("spaces = %+v, %v; want only 14 mapped", spaces, listErr)
	}
}

func spaceRulesPools(t *testing.T, led *registry.Ledger) {
	t.Helper()
	ctx := context.Background()
	for _, ref := range []registry.SpaceRef{{}, acmeCorp, acmeLab, globexCorp} {
		must(t, reserveIn(led, ref, sharedCIDR, "site of "+ref.Tenant+ref.Name))
	}
	err := reserveIn(led, acmeCorp, "10.1.5.0/24", "another site")
	if _, ok := errors.AsType[*registry.SubnetPoolCollisionError](err); !ok {
		t.Errorf("overlap inside a space: %v, want a collision", err)
	}
	must(t, reserveIn(led, acmeCorp, "10.1.5.0/24", "site of acmecorp"))
	cidr, changed, err := led.ReleaseSubnetPool(ctx, contractTailnet, acmeCorp, sharedCIDR)
	if err != nil || !changed || cidr != sharedCIDR {
		t.Errorf("ReleaseSubnetPool = %s, %t, %v", cidr, changed, err)
	}
	for _, want := range []struct {
		ref   registry.SpaceRef
		cidrs []string
	}{
		{registry.SpaceRef{}, []string{sharedCIDR}}, {acmeCorp, []string{"10.1.5.0/24"}},
		{acmeLab, []string{sharedCIDR}}, {globexCorp, []string{sharedCIDR}},
	} {
		pools, listErr := led.ListSubnetPools(ctx, contractTailnet, want.ref)
		must(t, listErr)
		var cidrs []string
		for _, pool := range pools {
			cidrs = append(cidrs, pool.CIDR)
			if pool.Space != want.ref {
				t.Errorf("pool of %+v names space %+v", want.ref, pool.Space)
			}
		}
		if !reflect.DeepEqual(cidrs, want.cidrs) {
			t.Errorf("pools of %+v = %v, want %v", want.ref, cidrs, want.cidrs)
		}
	}
}

func spaceRulesUsage(t *testing.T, led *registry.Ledger) {
	t.Helper()
	ctx := context.Background()
	for _, ref := range []registry.SpaceRef{{}, acmeCorp} {
		for index, step := range []struct {
			usage, owner, want string
			changed            bool
		}{
			{registry.UsageExternal, "", registry.UsageExternal, true},
			{registry.UsageExternal, "", registry.UsageExternal, false},
			{"", netops, registry.UsageExternal, true},
			{registry.UsageRouted, "", "", true},
			{registry.UsageRouted, "", "", false},
			{"", "", "", false},
		} {
			result, err := led.ReserveSubnetPool(ctx, contractTailnet, registry.PoolRequest{
				Space: ref, CIDR: "10.50.0.0/16", Site: plant, Usage: step.usage, Owner: step.owner,
			})
			if err != nil || result.Usage != step.want || result.Changed != step.changed {
				t.Errorf(
					"%+v step %d: %+v, %v; want usage %q changed %t",
					ref,
					index,
					result,
					err,
					step.want,
					step.changed,
				)
			}
		}
	}
	result, err := led.AllocateSubnetPool(ctx, contractTailnet, registry.AllocationRequest{
		Space: acmeLab, Pool: rulePool, Size: spaceBlockSize, Site: plant, Usage: registry.UsageExternal,
	})
	if err != nil || result.Usage != registry.UsageExternal {
		t.Errorf("allocated %+v, %v; want it external", result, err)
	}
}

func spaceRulesMappings(t *testing.T, led *registry.Ledger) {
	t.Helper()
	ctx := context.Background()
	must(t,
		mapSite(led, acmeCorp, "20", boston), mapSite(led, acmeCorp, "3", boston),
		reserveIn(led, acmeCorp, ruleCIDR, boston), reserveIn(led, acmeCorp, otherCIDR, chicago),
		reserveIn(led, acmeCorp, ipv6CIDR, boston), reserveIn(led, registry.SpaceRef{}, ruleCIDR, boston),
	)
	pools, err := led.ListSubnetPools(ctx, contractTailnet, acmeCorp)
	must(t, err)
	want := map[string][]addrplan.Mapping{
		ruleCIDR: {
			{
				Label: "4via6:3:Boston:10.0.0.0/24", SiteID: "3", Site: boston, CIDR: ruleCIDR,
				Route: "fd7a:115c:a1e0:b1a:0:3:a00:0/120",
			},
			{Label: "4via6:20:Boston:10.0.0.0/24", SiteID: "20", Site: boston, CIDR: ruleCIDR, Route: viaSite20},
		},
		otherCIDR: nil, ipv6CIDR: nil,
	}
	if len(pools) != len(want) {
		t.Errorf("pools = %+v", pools)
	}
	for _, pool := range pools {
		if !reflect.DeepEqual(pool.Mappings, want[pool.CIDR]) {
			t.Errorf("%s mappings = %+v, want %+v", pool.CIDR, pool.Mappings, want[pool.CIDR])
		}
	}
	defaultPools, err := led.ListSubnetPools(ctx, contractTailnet, registry.SpaceRef{})
	if err != nil || len(defaultPools) != 1 || defaultPools[0].Mappings != nil {
		t.Errorf("default-space pools = %+v, %v; want no mapping", defaultPools, err)
	}
}

func spaceRulesAllocation(t *testing.T, led *registry.Ledger) {
	t.Helper()
	ctx := context.Background()
	must(t, mapSite(led, acmeCorp, "3", boston), mapSite(led, acmeCorp, "4", chicago))
	live := []string{
		"fd7a:115c:a1e0:b1a:0:3:a00:0/120",   // Boston, 10.0.0.0/24
		"fd7a:115c:a1e0:b1a:0:4:a00:100/120", // Chicago, 10.0.1.0/24
		"fd7a:115c:a1e0:b1a:0:9:a00:200/120", // not mapped
		tailnetCIDR,                          // the tailnet's own
	}
	_, err := led.ReserveSubnetPool(ctx, contractTailnet, registry.PoolRequest{
		Space: acmeLab, CIDR: ruleCIDR, Site: plant, Usage: registry.UsageExternal,
	})
	must(t, err)
	for _, want := range []struct {
		ref  registry.SpaceRef
		cidr string
	}{
		{acmeCorp, thirdCIDR}, {acmeLab, nextCIDR}, {globexCorp, ruleCIDR}, {registry.SpaceRef{}, ruleCIDR},
	} {
		result, allocateErr := allocateIn(led, want.ref, "", live...)
		if allocateErr != nil || result.CIDR != want.cidr || !result.Changed || result.Space != want.ref {
			t.Errorf("allocated %+v, %v in %+v; want %s", result, allocateErr, want.ref, want.cidr)
		}
	}
}

func spaceRulesTickets(t *testing.T, led *registry.Ledger) {
	t.Helper()
	first, err := allocateIn(led, acmeCorp, "OPS-1")
	must(t, err)
	again, err := allocateIn(led, acmeCorp, "OPS-1")
	if err != nil || again.Changed || again.CIDR != first.CIDR {
		t.Errorf("replay = %+v, %v; want %s unchanged", again, err, first.CIDR)
	}
	for _, ref := range []registry.SpaceRef{acmeLab, globexCorp} {
		other, allocateErr := allocateIn(led, ref, "OPS-1")
		if allocateErr != nil || !other.Changed {
			t.Errorf("the ticket in %+v = %+v, %v; want a fresh block", ref, other, allocateErr)
		}
	}
}

func spaceRulesLiveRead(t *testing.T, led *registry.Ledger) {
	t.Helper()
	must(t, mapSite(led, acmeCorp, "3", boston))
	_, err := allocateIn(led, acmeCorp, "")
	if _, ok := errors.AsType[*registry.InvalidInputError](err); !ok || !strings.Contains(err.Error(), "live read") {
		t.Errorf("a mapped space without a live read: %v, want it refused", err)
	}
	if pools, listErr := led.ListSubnetPools(context.Background(), contractTailnet, acmeCorp); listErr != nil ||
		len(pools) != 0 {
		t.Errorf("pools = %+v, %v; want none", pools, listErr)
	}
	result, err := led.AllocateSubnetPool(context.Background(), contractTailnet, registry.AllocationRequest{
		Space: acmeCorp, Pool: rulePool, Size: spaceBlockSize, Site: boston, LiveRead: true,
	})
	if err != nil || result.CIDR != ruleCIDR {
		t.Errorf("a complete read of no routes = %+v, %v", result, err)
	}
}

func spaceRulesLoad(t *testing.T, led *registry.Ledger) {
	t.Helper()
	ctx := context.Background()
	must(t,
		mapSite(led, acmeCorp, "3", ""), reserveIn(led, acmeCorp, sharedCIDR, boston),
		reserveIn(led, registry.SpaceRef{}, ruleCIDR, boston),
	)
	planning, err := led.LoadForPlanning(ctx, contractTailnet)
	must(t, err)
	pools, err := led.LoadPools(ctx, contractTailnet)
	must(t, err)
	for name, got := range map[string]registry.Allocations{"planning": planning, "pools": pools} {
		space := got.Tenants[acme].Spaces[corp]
		if len(got.SubnetPools) != 1 || space.Sites["3"] != boston || space.Pools[sharedCIDR].Site != boston {
			t.Errorf("%s = %+v", name, got)
		}
	}
	if planning.SiteIDs == nil || pools.SiteIDs != nil {
		t.Error("only the planning load reads site IDs")
	}
}

// spaceRulesDangling removes a mapped site ID the way a hand edit would.
func spaceRulesDangling(t *testing.T, store registry.Store) {
	t.Helper()
	ctx := context.Background()
	led := spaceLedger(t, store)
	must(t, mapSite(led, acmeCorp, "3", ""))
	update(t, store, func(tx registry.Tx) error {
		_, err := tx.DeleteSiteID("3")
		return err
	})
	_, err := led.LoadForPlanning(ctx, contractTailnet)
	if err == nil || !strings.Contains(err.Error(), `space "corp" of tenant "acme" maps site ID 3`) {
		t.Errorf("error = %v, want the dangling mapping named", err)
	}
	if _, err = led.LoadPools(ctx, contractTailnet); err != nil {
		t.Errorf("LoadPools: %v, want it not to read site IDs", err)
	}
}

// spaceRulesCreateNothing runs against a registry that does not exist.
func spaceRulesCreateNothing(t *testing.T, store registry.Store) {
	t.Helper()
	ctx := context.Background()
	led := registry.NewLedger(store, nil)
	none := registry.ReservationMetadata{}
	for _, call := range []func() error{
		func() error { return reserveIn(led, acmeCorp, sharedCIDR, boston) },
		func() error { _, err := allocateIn(led, acmeCorp, ""); return err },
		func() error { _, _, err := led.ReserveSpace(ctx, contractTailnet, acmeCorp, none); return err },
		func() error { return mapSite(led, acmeCorp, "3", "") },
		func() error { _, _, err := led.ReleaseTenant(ctx, contractTailnet, acme); return err },
	} {
		if err := call(); !errors.Is(err, registry.ErrNotFound) {
			t.Errorf("error = %v, want ErrNotFound", err)
		}
		assertNoRegistry(t, store)
	}
	_, changed, err := led.ReserveSpace(ctx, contractTailnet, defaultCorp, none)
	if err != nil || !changed {
		t.Errorf("ReserveSpace in the default tenant = %t, %v; want it to create the registry", changed, err)
	}
}
