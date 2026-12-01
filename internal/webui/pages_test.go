package webui_test

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rshade/tsacl/pkg/policycore/sanitize"

	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/webui"
)

func TestReservationFilters(t *testing.T) {
	t.Parallel()
	handler := server(t, seeded(t, twoTenants(t)), options{})
	for _, tc := range []struct {
		query     string
		want, not []string
	}{
		{"?owner=platform-team", []string{"10.20.0.0/16", "1 reservation matches."}, []string{"10.20.0.0/17", "10.1.0.0/16", "100.100.1.1"}},
		{"?kind=service_address", []string{"100.100.1.1", "svc:web"}, []string{"10.20.0.0/16", "41641"}},
		{"?site=Chicago", []string{"reservations match."}, []string{"matches."}},
		{"?kind=udp_port", []string{"41641", "gateway-1"}, []string{"100.100.1.1"}},
		{"?ticket=OPS-3", []string{">3<"}, []string{"10.20.0.0/16"}},
		{"?q=gateway", []string{"41641"}, []string{"10.20.0.0/16"}},
		{"?site=Boston", []string{"acme", "globex", "10.1.0.0/16", ">3<"}, []string{"10.20.0.0/16"}},
		{"?site=Boston&tenant=acme", []string{"acme", "10.1.0.0/17"}, []string{"globex", ">3<"}},
		{"?tenant=globex&space=corp", []string{"192.168.50.0/24"}, []string{"10.1.0.0/17", "10.20.0.0/16"}},
		{"?q=10.1.5.0", []string{"acme", "globex", "10.1.0.0/16", "10.1.0.0/17"}, []string{"10.20.0.0/16"}},
	} {
		t.Run(tc.query, func(t *testing.T) {
			t.Parallel()
			got := get(t, handler, "/ui/corp/reservations"+tc.query)
			wantStatus(t, got, http.StatusOK)
			wantText(t, got.body, tc.want...)
			wantNoText(t, got.body, tc.not...)
		})
	}
}

func TestRowsFollowListOrderWithTheDefaultSpaceFirst(t *testing.T) {
	t.Parallel()
	got := get(t, server(t, seeded(t, twoTenants(t)), options{}), "/ui/corp/reservations?kind=subnet_pool")
	order := []string{"10.20.0.0/16", "10.20.0.0/17", "10.0.0.0/24", "10.1.0.0/16", "10.1.0.0/17", "192.168.50.0/24"}
	last := -1
	shown := visible(got.body)
	for _, cidr := range order {
		at := strings.Index(shown, cidr)
		if at <= last {
			t.Fatalf("%s is out of order", cidr)
		}
		last = at
	}
}

func TestATenantScopedReaderSeesOnlyItsTenant(t *testing.T) {
	t.Parallel()
	handler := server(t, seeded(t, twoTenants(t)), func() options {
		opts := everything(t)
		opts.grant = grant{tenants: []string{"acme"}}
		return opts
	}())
	for _, target := range []string{"/", "/ui/corp/spaces", "/ui/corp/reservations", "/ui/corp/pools"} {
		got := get(t, handler, target)
		wantStatus(t, got, http.StatusOK)
		wantText(t, got.body, "acme")
		wantNoText(t, got.body, "globex", "192.168.50.0", "/ui/corp/drift", "/ui/corp/history")
	}
	wantText(t, get(t, handler, "/ui/corp/reservations").body, "10.1.0.0/17")
	wantStatus(t, get(t, handler, "/ui/corp/drift"), http.StatusForbidden)
	wantStatus(t, get(t, handler, "/ui/corp/history"), http.StatusForbidden)
}

func TestAGuessedTenantIsRefusedAsAnAbsentOne(t *testing.T) {
	t.Parallel()
	handler := server(t, seeded(t, twoTenants(t)), options{grant: grant{tenants: []string{"acme"}}})
	guessed := get(t, handler, "/ui/corp/spaces?tenant=globex")
	absent := get(t, handler, "/ui/corp/spaces?tenant=no-such-tenant")
	wantStatus(t, guessed, http.StatusForbidden)
	if guessed.body != absent.body || guessed.status != absent.status {
		t.Error("an existing tenant is refused differently from an absent one")
	}
}

func TestEqualNamesInTwoTenants(t *testing.T) {
	t.Parallel()
	got := get(t, server(t, seeded(t, twoTenants(t)), options{}), "/ui/corp/spaces")
	wantStatus(t, got, http.StatusOK)
	links := regexp.MustCompile(`href="(/ui/corp/(?:pools|reservations)\?[^"]*)"`).FindAllStringSubmatch(got.body, -1)
	for _, tenant := range []string{"acme", "globex"} {
		found := false
		for _, link := range links {
			found = found || strings.Contains(link[1], "tenant="+tenant) && strings.Contains(link[1], "space=corp")
		}
		if !found {
			t.Errorf("no link to the corp space of %s among %v", tenant, links)
		}
	}
	// The tailnet space comes first, under the implicit tenant.
	if shown := visible(got.body); strings.Index(shown, "tailnet") > strings.Index(shown, "acme") {
		t.Error("the tailnet space is not listed first")
	}
}

func TestARegistryWithoutTenantsShowsNoTenantColumns(t *testing.T) {
	t.Parallel()
	handler := server(t, seeded(t, twoTenants(t)), options{})
	for _, target := range []string{"/ui/lab/reservations", "/ui/lab/pools"} {
		got := get(t, handler, target)
		wantStatus(t, got, http.StatusOK)
		wantText(t, got.body, "172.16.0.0/12")
		wantNoText(t, got.body, ">Tenant<", ">Space<", `name="tenant"`, `name="space"`)
	}
}

func TestUnlistableTenantsAreNotShownAsEmpty(t *testing.T) {
	t.Parallel()
	handler := server(t, seeded(t, twoTenants(t)), options{api: func(api webui.API) webui.API {
		return brokenTenants{API: api}
	}})
	for _, target := range []string{"/ui/corp/spaces", "/ui/corp/reservations", "/ui/corp/pools"} {
		got := get(t, handler, target)
		wantStatus(t, got, http.StatusOK)
		wantText(t, got.body, "could not be listed")
		wantNoText(t, got.body, "acme", "globex", "stored subnet CIDR")
	}
	wantText(t, get(t, handler, "/ui/corp/spaces").body, "tailnet")
	wantText(t, get(t, handler, "/ui/corp/reservations").body, "10.20.0.0/16")
}

func TestUnreadablePartsAreNotCountedAsEmpty(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name               string
		api                brokenParts
		overview           string
		reservations, pool []string
	}{
		{
			name:     "some spaces",
			api:      brokenParts{pools: []string{"acme"}, spaces: []string{"globex"}},
			overview: `<span class="state bad">incomplete</span>`,
			reservations: []string{
				"acme / corp", "The named address spaces of globex could not be listed", incomplete,
			},
			pool: []string{"The named address spaces of globex could not be listed"},
		},
		{
			name:         "every space",
			api:          brokenParts{pools: []string{"", "acme", "globex"}},
			overview:     "<dt>Subnet pools</dt><dd>unreadable</dd>",
			reservations: []string{incomplete},
		},
		{
			// The tailnet space of default is read before its named spaces.
			name:     "default named spaces",
			api:      brokenParts{spaces: []string{""}},
			overview: `<span class="state bad">incomplete</span>`,
			reservations: []string{
				"The named address spaces of default could not be listed", "10.20.0.0/16", incomplete,
			},
			pool: []string{"The named address spaces of default could not be listed", "10.20.0.0/16"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			handler := server(t, seeded(t, twoTenants(t)), options{api: func(api webui.API) webui.API {
				broken := tc.api
				broken.API = api
				return broken
			}})
			overview := get(t, handler, "/").body
			wantText(t, overview, tc.overview)
			wantNoText(t, overview, "stored subnet CIDR")
			wantText(t, get(t, handler, "/ui/corp/reservations").body, tc.reservations...)
			wantText(t, get(t, handler, "/ui/corp/pools").body, tc.pool...)
		})
	}
}

const incomplete = `<span class="state bad">Incomplete</span> Some reservations could not be read.`

// brokenParts fails the pool reads of the tenants in pools and the space lists
// of the tenants in spaces, as a bad hand edit would. "" is the default tenant.
type brokenParts struct {
	webui.API

	pools, spaces []string
}

func (b brokenParts) ListSpaces(ctx context.Context, p *ipam.ListSpacesPayload) ([]*ipam.SpaceRecord, error) {
	if slices.Contains(b.spaces, text(p.Tenant)) {
		return nil, errors.New(`tenant "globex": stored subnet CIDR "10.1.0.0/33" is invalid`)
	}
	return b.API.ListSpaces(ctx, p)
}

func (b brokenParts) ListSubnetPools(
	ctx context.Context, p *ipam.ListSubnetPoolsPayload,
) ([]*ipam.SubnetPoolReservation, error) {
	if slices.Contains(b.pools, text(p.Tenant)) {
		return nil, errors.New(`stored subnet CIDR "10.1.0.0/33" is invalid`)
	}
	return b.API.ListSubnetPools(ctx, p)
}

func text(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

type brokenTenants struct{ webui.API }

func (brokenTenants) ListTenants(context.Context, *ipam.ListTenantsPayload) ([]*ipam.TenantRecord, error) {
	return nil, errors.New(`tenant "acme": stored subnet CIDR "10.1.0.0/33" is invalid`)
}

func TestMappedAndExternalPools(t *testing.T) {
	t.Parallel()
	got := get(t, server(t, seeded(t, twoTenants(t)), options{}), "/ui/corp/reservations?kind=subnet_pool")
	wantText(t, got.body, "4via6:3:Boston:10.0.0.0/24", "fd7a:115c:a1e0:b1a:0:3:a00:0/120", "external")
}

func TestPoolUsage(t *testing.T) {
	t.Parallel()
	got := get(t, server(t, seeded(t, twoTenants(t)), options{}), "/ui/corp/pools")
	wantStatus(t, got, http.StatusOK)
	// 10.20.0.0/17 fills half of 10.20.0.0/16; acme's 10.1.0.0/16 is half
	// full and globex's is empty.
	wantText(t, got.body, `<meter min="0" max="1" value="0.5"`, "50%", `value="0"`, "0%")
	if strings.Count(visible(got.body), "10.1.0.0/16") < 2 {
		t.Error("equal CIDRs of two spaces are merged")
	}
	wantText(t, got.body, "unknown")
	wantNoText(t, got.body, "free /24 blocks: 0")
}

func TestFreeBlocksSayWhyTheyAreUnknown(t *testing.T) {
	t.Parallel()
	noRun := map[string]webui.Drift{alias: {Configured: true}}
	cases := []struct {
		name, overview, pools string
		opts                  options
	}{
		{
			"no run",
			"No comparison has completed yet",
			"no completed drift run covers this registry",
			options{drift: noRun},
		},
		{
			"read failed",
			"The drift status could not be read",
			"the latest drift run could not be read",
			options{drift: noRun, driftErr: errors.New(`tenant "acme": database is locked`)},
		},
		{"tenant grant", "", "your grant does not cover the live routes", options{
			drift: noRun, grant: grant{tenants: []string{"acme"}},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			handler := server(t, seeded(t, twoTenants(t)), tc.opts)
			overview := get(t, handler, "/").body
			if tc.overview != "" {
				wantText(t, overview, tc.overview)
			}
			wantNoText(t, overview, "database is locked")
			wantText(t, get(t, handler, "/ui/corp/pools").body, "Free blocks unknown: "+tc.pools)
		})
	}
}

func TestFreeBlocksFollowTheLatestRun(t *testing.T) {
	t.Parallel()
	opts := everything(t)
	got := get(t, server(t, seeded(t, twoTenants(t)), opts), "/ui/corp/pools?tenant=default")
	// 10.20.0.0/16 holds 256 /24 blocks; the nested /17 takes 128 and the live
	// route 10.20.200.0/24 one more.
	wantText(t, got.body, "127")
}

func TestDriftPage(t *testing.T) {
	t.Parallel()
	earlier := time.Date(2026, 11, 25, 11, 0, 0, 0, time.UTC)
	failed := time.Date(2026, 11, 25, 11, 15, 0, 0, time.UTC)
	opts := options{drift: map[string]webui.Drift{alias: {
		Configured: true,
		Report: report(
			&ipam.ComparisonEntry{
				Kind: "subnet_pool", State: "reserved_but_unadvertised", Key: "10.1.0.0/16",
				Expected: new("Boston"), Tenant: new("acme"), Space: new("corp"),
			},
			&ipam.ComparisonEntry{
				Kind: "subnet_pool", State: "external", Key: "192.168.50.0/24",
				Expected: new("Boston"), Tenant: new("globex"), Space: new("corp"),
			},
		),
		LastRun:     &webui.Run{StartedAt: failed.Add(-time.Second), CompletedAt: failed, Err: "devices: 503"},
		LastSuccess: earlier,
	}}}
	got := get(t, server(t, seeded(t, twoTenants(t)), opts), "/ui/corp/drift")
	wantStatus(t, got, http.StatusOK)
	wantText(t, got.body, "Stale", "2026-11-25 11:15", "devices: 503", "reserved_but_unadvertised", "acme")
	if shown := visible(got.body); strings.Index(shown, "192.168.50.0/24") < strings.Index(shown, "External pools") {
		t.Error("an external row is listed with drift")
	}
	unconfigured := get(t, server(t, seeded(t, twoTenants(t)), options{}), "/ui/corp/drift")
	wantStatus(t, unconfigured, http.StatusOK)
	wantText(t, unconfigured.body, "not a drift target")
}

func TestOneOfSomethingReadsInTheSingular(t *testing.T) {
	t.Parallel()
	handler := server(t, seeded(t, twoTenants(t)), everything(t))
	overview := get(t, handler, "/").body
	wantText(t, overview, "1 row differs from the live tailnet as of 2026-11-25 12:00 UTC.")
	wantNoText(t, overview, "1 rows")
	wantText(t, get(t, handler, "/ui/corp/drift").body, "as of 2026-11-25 12:00 UTC.")
	history := get(t, handler, "/ui/corp/history").body
	wantText(t, history, "The newest change.")
	wantNoText(t, history, "1 changes")
}

func TestHistoryPage(t *testing.T) {
	t.Parallel()
	got := get(t, server(t, seeded(t, twoTenants(t)), everything(t)), "/ui/corp/history")
	wantStatus(t, got, http.StatusOK)
	wantText(t, got.body, "10.1.0.0/16", "acme", "corp", "alice@example.com", "reserve", "2026-11-25 12:00:00 UTC")
	wantNoText(t, got.body, "2026-11-25T12:00:00Z")
}

func TestHistoryShowsEveryChangedField(t *testing.T) {
	t.Parallel()
	opts := everything(t)
	opts.history = []*ipam.RegistryEvent{{
		At: "2026-11-25T12:00:00Z", Action: "reserve", Kind: "site_id", Key: "3",
		Before: &ipam.RegistryEventValue{Target: "Boston", Description: new("old note")},
		After: &ipam.RegistryEventValue{
			Target: "Boston", Description: new("new note"), ReservedAt: new("2026-11-25T11:59:00Z"),
		},
	}}
	got := get(t, server(t, seeded(t, twoTenants(t)), opts), "/ui/corp/history")
	wantStatus(t, got, http.StatusOK)
	wantText(t, got.body, "description old note", "description new note", "reserved 2026-11-25T11:59:00Z")
}

func TestHistoryNeedsTheSQLiteBackend(t *testing.T) {
	t.Parallel()
	handler := server(t, seeded(t, twoTenants(t)), options{api: func(api webui.API) webui.API {
		return fileBackend{API: api}
	}})
	got := get(t, handler, "/ui/corp/history")
	wantStatus(t, got, http.StatusOK)
	wantText(t, got.body, "sqlite")
}

type fileBackend struct{ webui.API }

func (fileBackend) ListHistory(context.Context, *ipam.ListHistoryPayload) ([]*ipam.RegistryEvent, error) {
	return nil, ipam.MakeUnsupported(errors.New("registry history requires the sqlite backend"))
}

func realValues() []string {
	return []string{
		"10.20.0.0", "10.1.0.0", "10.0.0.0", "192.168.50.0", "100.100.1.1", "Boston", "Chicago", "acme", "globex",
		"platform-team", "network-team", "web-team", "gateway-1", "svc:web", "alice@example.com", ">corp<", "=corp",
		"example.ts.net", "/ui/corp/",
	}
}

func TestSanitizedPagesHideIdentities(t *testing.T) {
	t.Parallel()
	opts := everything(t)
	opts.level, opts.keyHex = sanitize.Identity, strings.Repeat("ab", 32)
	handler := server(t, seeded(t, twoTenants(t)), opts)
	// Paths carry placeholders too, so the pages are found by following links.
	links := regexp.MustCompile(`href="([^"]+)"`)
	seen := map[string]bool{"/": true}
	queue := []string{"/"}
	var all strings.Builder
	for len(queue) > 0 {
		target := queue[0]
		queue = queue[1:]
		got := get(t, handler, target)
		if got.status != http.StatusOK {
			t.Errorf("a link to %s answers %d", target, got.status)
			continue
		}
		wantNoText(t, got.body, realValues()...)
		all.WriteString(got.body)
		for _, link := range links.FindAllStringSubmatch(got.body, -1) {
			href := strings.ReplaceAll(link[1], "&amp;", "&")
			if !seen[href] {
				seen[href] = true
				queue = append(queue, href)
			}
		}
	}
	for _, page := range []string{"/spaces", "/reservations", "/pools", "/drift", "/history"} {
		if !strings.Contains(all.String(), page+`"`) {
			t.Errorf("no sanitized page links to %s", page)
		}
	}
	wantText(t, all.String(), "OPS-1", "Main office", ">3<")
	wantStatus(t, get(t, handler, "/ui/corp/pools"), http.StatusForbidden)
}

func TestSanitizedFiltersMatchWhatIsShown(t *testing.T) {
	t.Parallel()
	opts := options{level: sanitize.Identity, keyHex: strings.Repeat("ab", 32)}
	handler := server(t, seeded(t, twoTenants(t)), opts)
	page := regexp.MustCompile(`href="(/ui/[^/"]+/reservations)"`).FindStringSubmatch(get(t, handler, "/").body)
	if page == nil {
		t.Fatal("the overview links to no reservations page")
	}
	guessed := get(t, handler, page[1]+"?owner=platform-team")
	absent := get(t, handler, page[1]+"?owner=nobody-at-all")
	wantStatus(t, guessed, http.StatusOK)
	if guessed.body != strings.ReplaceAll(absent.body, "nobody-at-all", "platform-team") {
		t.Error("a real owner's name gives a different page from an absent one")
	}
	placeholder := regexp.MustCompile(`owner-[a-z0-9]+`).FindString(get(t, handler, page[1]).body)
	if placeholder == "" {
		t.Fatal("no owner placeholder on the page")
	}
	matched := get(t, handler, page[1]+"?owner="+placeholder)
	wantText(t, matched.body, "OPS-1")
}

func TestHistoryShowsSourceSettings(t *testing.T) {
	t.Parallel()
	event := []*ipam.RegistryEvent{{
		At: "2026-11-25T12:00:00Z", Action: "reserve", Kind: "source", Key: "use1",
		Tenant: new("acme"), Space: new("corp"),
		After: &ipam.RegistryEventValue{
			Target: "aws-vpc", Settings: map[string]string{"region": "us-east-1", "resource": "subnet"},
		},
	}}
	for level, check := range map[sanitize.Level]struct{ want, not []string }{
		sanitize.Off:      {want: []string{"aws-vpc", "settings region=us-east-1,resource=subnet"}},
		sanitize.Identity: {want: []string{"aws-vpc", "resource=subnet"}, not: []string{"us-east-1", "use1"}},
		sanitize.Strict:   {want: []string{"aws-vpc", "resource=subnet"}, not: []string{"us-east-1", "use1"}},
	} {
		opts := everything(t)
		opts.history, opts.level, opts.keyHex = event, level, strings.Repeat("ab", 32)
		handler := server(t, seeded(t, twoTenants(t)), opts)
		// The alias in a page's path is itself redacted, so the overview gives it.
		link := regexp.MustCompile(`href="(/ui/[^/"]+/history)"`).FindStringSubmatch(get(t, handler, "/").body)
		if link == nil {
			t.Fatalf("%s: the overview links to no history page", level)
		}
		got := get(t, handler, link[1])
		wantText(t, got.body, check.want...)
		wantNoText(t, got.body, check.not...)
	}
}

type brokenHistory struct{ webui.API }

func (brokenHistory) ListHistory(context.Context, *ipam.ListHistoryPayload) ([]*ipam.RegistryEvent, error) {
	return nil, errors.New("database is locked")
}

// A server and a local host fail and fall short for different reasons, so each
// page tells its reader what that reader can actually do.
func TestHostSpecificAdvice(t *testing.T) {
	t.Parallel()
	denied := grant{aliases: []string{"no-such-alias"}}
	for name, test := range map[string]struct {
		target        string
		opts          options
		status        int
		server, local string
	}{
		"no scheduled comparison": {
			target: "/ui/" + alias + "/drift", status: http.StatusOK,
			server: "--drift-tailnet", local: "No scheduled comparison runs here",
		},
		"refused page": {
			target: "/ui/no-such-registry/pools", status: http.StatusForbidden,
			server: "tsipam whoami", local: "Start from the overview",
		},
		"refused tenant": {
			target: "/ui/" + alias + "/spaces?tenant=no-such-tenant", status: http.StatusForbidden,
			server: "tsipam whoami", local: "Start from the overview",
		},
		"failed read": {
			target: "/ui/" + alias + "/history", status: http.StatusInternalServerError,
			opts:   options{api: func(api webui.API) webui.API { return brokenHistory{api} }},
			server: "ask the server's operator", local: "tsipam registry history",
		},
		"unknown free blocks": {
			target: "/ui/" + alias + "/pools", status: http.StatusOK,
			server: "no completed drift run covers this registry",
			local:  "no comparison with the live tailnet runs here",
		},
		"unlisted tenants": {
			target: "/ui/" + alias + "/spaces", status: http.StatusOK,
			opts:   options{api: func(api webui.API) webui.API { return brokenTenants{api} }},
			server: "tsipam tenant list on the server", local: "Run tsipam tenant list to see why",
		},
		"no registry": {
			target: "/", status: http.StatusOK, opts: options{grant: denied},
			server: "tsipam whoami", local: "There is no registry to show",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			remote := get(t, server(t, seeded(t, twoTenants(t)), test.opts), test.target)
			wantStatus(t, remote, test.status)
			wantText(t, remote.body, test.server)
			test.opts.local = true
			local := get(t, server(t, seeded(t, twoTenants(t)), test.opts), test.target)
			wantStatus(t, local, test.status)
			wantText(t, local.body, test.local)
			wantNoText(t, local.body,
				"whoami", "grant", "operator", "on the server", "--drift-tailnet", "drift run", "--verbose")
		})
	}
}
