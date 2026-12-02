package webui_test

import (
	"context"
	"errors"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	goa "goa.design/goa/v3/pkg"

	"github.com/rshade/tsacl/pkg/policycore/sanitize"

	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/devices"
	"github.com/rshade/tsipam/internal/diagnostics"
	"github.com/rshade/tsipam/internal/ipamsvc"
	"github.com/rshade/tsipam/internal/redact"
	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/registry/storetest"
	"github.com/rshade/tsipam/internal/webui"
)

const (
	alias = "corp"
	lab   = "lab"
)

// registryService is a service over a seeded in-memory registry. Live reads
// are counted, because no page may cause one.
type registryService struct {
	*ipamsvc.Service

	liveReads atomic.Int32
}

func seeded(t *testing.T, seed func(context.Context, *ipamsvc.Service)) *registryService {
	t.Helper()
	svc := &registryService{}
	svc.Service = &ipamsvc.Service{
		Ledger: registry.NewLedger(storetest.NewMemStore(), nil),
		CollectLive: func(context.Context, string, diagnostics.Logger) (devices.Snapshot, error) {
			svc.liveReads.Add(1)
			return devices.Snapshot{}, errors.New("no live reads in tests")
		},
	}
	seed(t.Context(), svc.Service)
	return svc
}

func must[T any](t *testing.T) func(T, error) {
	t.Helper()
	return func(_ T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
}

// twoTenants seeds alias with the default space, tenants acme and globex that
// each hold space corp with a pool for site Boston, and one of every other
// kind. alias lab holds one pool.
func twoTenants(t *testing.T) func(context.Context, *ipamsvc.Service) {
	t.Helper()
	return func(ctx context.Context, svc *ipamsvc.Service) {
		must[*ipam.ReserveSiteIDResult](t)(svc.ReserveSiteID(ctx, &ipam.ReserveSiteIDPayload{
			Tailnet: alias, ID: "3", Site: "Boston", Ticket: new("OPS-3"),
		}))
		must[*ipam.ReserveSubnetPoolResult](t)(svc.ReserveSubnetPool(ctx, &ipam.ReserveSubnetPoolPayload{
			Tailnet: alias, CIDR: "10.20.0.0/16", Site: "Chicago", Owner: new("platform-team"),
			Ticket: new("OPS-1"), Description: new("Main office"),
		}))
		must[*ipam.ReserveSubnetPoolResult](t)(svc.ReserveSubnetPool(ctx, &ipam.ReserveSubnetPoolPayload{
			Tailnet: alias, CIDR: "10.20.0.0/17", Site: "Chicago", Owner: new("network-team"),
		}))
		must[*ipam.ReserveServiceAddressResult](t)(svc.ReserveServiceAddress(ctx, &ipam.ReserveServiceAddressPayload{
			Tailnet: alias, Address: "100.100.1.1", Service: "svc:web", Owner: new("web-team"),
		}))
		must[*ipam.ReserveUDPPortResult](t)(svc.ReserveUDPPort(ctx, &ipam.ReserveUDPPortPayload{
			Tailnet: alias, Site: "Chicago", Port: "41641", Device: "gateway-1",
		}))
		for _, tenant := range []string{"acme", "globex"} {
			must[*ipam.ReserveTenantResult](t)(svc.ReserveTenant(ctx, &ipam.ReserveTenantPayload{
				Tailnet: alias, Name: tenant,
			}))
			must[*ipam.ReserveSpaceResult](t)(svc.ReserveSpace(ctx, &ipam.ReserveSpacePayload{
				Tailnet: alias, Tenant: new(tenant), Space: "corp",
			}))
			must[*ipam.ReserveSubnetPoolResult](t)(svc.ReserveSubnetPool(ctx, &ipam.ReserveSubnetPoolPayload{
				Tailnet: alias, CIDR: "10.1.0.0/16", Site: "Boston", Tenant: new(tenant), Space: new("corp"),
				Owner: new(tenant + "-netops"),
			}))
		}
		must[*ipam.ReserveSubnetPoolResult](t)(svc.ReserveSubnetPool(ctx, &ipam.ReserveSubnetPoolPayload{
			Tailnet: alias, CIDR: "10.1.0.0/17", Site: "Boston", Tenant: new("acme"), Space: new("corp"),
		}))
		must[*ipam.ReserveSubnetPoolResult](t)(svc.ReserveSubnetPool(ctx, &ipam.ReserveSubnetPoolPayload{
			Tailnet: alias, CIDR: "10.0.0.0/24", Site: "Boston", Tenant: new("acme"), Space: new("corp"),
		}))
		must[*ipam.ReserveSubnetPoolResult](t)(svc.ReserveSubnetPool(ctx, &ipam.ReserveSubnetPoolPayload{
			Tailnet: alias, CIDR: "192.168.50.0/24", Site: "Boston", Tenant: new("globex"), Space: new("corp"),
			Usage: new(registry.UsageExternal),
		}))
		must[*ipam.MapSpaceResult](t)(svc.MapSpace(ctx, &ipam.MapSpacePayload{
			Tailnet: alias, Tenant: new("acme"), Space: "corp", SiteID: "3", Site: new("Boston"),
		}))
		must[*ipam.ReserveSubnetPoolResult](t)(svc.ReserveSubnetPool(ctx, &ipam.ReserveSubnetPoolPayload{
			Tailnet: lab, CIDR: "172.16.0.0/12", Site: "Lab",
		}))
	}
}

// grant is the part of a caller's read grant the API evaluates: which aliases,
// and which tenants ("" is every tenant).
type grant struct {
	aliases []string
	tenants []string
}

func (g grant) alias(tailnet string) bool {
	return len(g.aliases) == 0 || slices.Contains(g.aliases, tailnet)
}

func (g grant) tenant(name string) bool {
	return len(g.tenants) == 0 || slices.Contains(g.tenants, name)
}

func forbidden() error {
	return goa.NewServiceError(errors.New("caller lacks read"), "forbidden", false, false, false)
}

func tenantOf(name *string) string {
	if name == nil || *name == "" {
		return registry.DefaultTenant
	}
	return *name
}

// scopedAPI applies a read grant the way add-serve-tsnet's authorization
// specifies: a tenant scope limits the tenant a request names (default when it
// names none), tenant lists show permitted tenants only, and whole-registry
// reads need every tenant.
type scopedAPI struct {
	api   webui.API
	grant grant
}

func (s scopedAPI) check(tailnet, tenant string) error {
	if !s.grant.alias(tailnet) || !s.grant.tenant(tenant) {
		return forbidden()
	}
	return nil
}

func (s scopedAPI) whole(tailnet string) error {
	if !s.grant.alias(tailnet) || len(s.grant.tenants) > 0 {
		return forbidden()
	}
	return nil
}

func (s scopedAPI) ListTenants(ctx context.Context, p *ipam.ListTenantsPayload) ([]*ipam.TenantRecord, error) {
	if !s.grant.alias(p.Tailnet) {
		return nil, forbidden()
	}
	all, err := s.api.ListTenants(ctx, p)
	return slices.DeleteFunc(all, func(r *ipam.TenantRecord) bool { return !s.grant.tenant(r.Name) }), err
}

func (s scopedAPI) ListSpaces(ctx context.Context, p *ipam.ListSpacesPayload) ([]*ipam.SpaceRecord, error) {
	if err := s.check(p.Tailnet, tenantOf(p.Tenant)); err != nil {
		return nil, err
	}
	return s.api.ListSpaces(ctx, p)
}

func (s scopedAPI) ListSubnetPools(
	ctx context.Context, p *ipam.ListSubnetPoolsPayload,
) ([]*ipam.SubnetPoolReservation, error) {
	if err := s.check(p.Tailnet, tenantOf(p.Tenant)); err != nil {
		return nil, err
	}
	return s.api.ListSubnetPools(ctx, p)
}

//nolint:revive // matches the generated method name
func (s scopedAPI) ListSiteIds(ctx context.Context, p *ipam.ListSiteIdsPayload) ([]*ipam.SiteIDReservation, error) {
	if err := s.check(p.Tailnet, registry.DefaultTenant); err != nil {
		return nil, err
	}
	return s.api.ListSiteIds(ctx, p)
}

func (s scopedAPI) ListServiceAddresses(
	ctx context.Context, p *ipam.ListServiceAddressesPayload,
) ([]*ipam.ServiceAddressReservation, error) {
	if err := s.check(p.Tailnet, registry.DefaultTenant); err != nil {
		return nil, err
	}
	return s.api.ListServiceAddresses(ctx, p)
}

func (s scopedAPI) ListUDPPorts(ctx context.Context, p *ipam.ListUDPPortsPayload) ([]*ipam.UDPPortReservation, error) {
	if err := s.check(p.Tailnet, registry.DefaultTenant); err != nil {
		return nil, err
	}
	return s.api.ListUDPPorts(ctx, p)
}

func (s scopedAPI) ListHistory(ctx context.Context, p *ipam.ListHistoryPayload) ([]*ipam.RegistryEvent, error) {
	if err := s.whole(p.Tailnet); err != nil {
		return nil, err
	}
	return s.api.ListHistory(ctx, p)
}

// history serves fixed events, because the in-memory store keeps none.
type history struct {
	webui.API

	events []*ipam.RegistryEvent
}

func (h history) ListHistory(_ context.Context, p *ipam.ListHistoryPayload) ([]*ipam.RegistryEvent, error) {
	return h.events[:min(p.Limit, len(h.events))], nil
}

// drifts serves fixed reports, under the same rule as the API: whole-registry.
type drifts struct {
	grant  grant
	byName map[string]webui.Drift
	err    error
}

func (d drifts) LatestDrift(_ context.Context, tailnet string) (webui.Drift, error) {
	if !d.grant.alias(tailnet) || len(d.grant.tenants) > 0 {
		return webui.Drift{}, forbidden()
	}
	if d.err != nil {
		return webui.Drift{}, d.err
	}
	return d.byName[tailnet], nil
}

type options struct {
	grant  grant
	level  sanitize.Level
	keyHex string
	drift  map[string]webui.Drift
	// local is a host that serves the person who started it.
	local bool
	// driftErr fails every drift read the grant allows.
	driftErr error
	history  []*ipam.RegistryEvent
	api      func(webui.API) webui.API
}

func server(t *testing.T, svc *registryService, opts options) http.Handler {
	t.Helper()
	if opts.level == "" {
		opts.level = sanitize.Off
	}
	set, err := redact.NewSet(opts.level, opts.keyHex)
	if err != nil {
		t.Fatal(err)
	}
	var api webui.API = svc
	if opts.history != nil {
		api = history{API: api, events: opts.history}
	}
	if opts.api != nil {
		api = opts.api(api)
	}
	cfg := webui.Config{
		Local:      opts.local,
		API:        scopedAPI{api: api, grant: opts.grant},
		Tailnets:   func(context.Context) ([]string, error) { return []string{alias, lab}, nil },
		Redact:     set,
		BlockSizes: []int{24, 64},
	}
	if opts.drift != nil {
		cfg.Drift = drifts{grant: opts.grant, byName: opts.drift, err: opts.driftErr}
	}
	handler, err := webui.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

type response struct {
	status int
	header http.Header
	body   string
}

func fetch(t *testing.T, handler http.Handler, method, target string, headers ...string) response {
	t.Helper()
	request := httptest.NewRequestWithContext(t.Context(), method, target, nil)
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	body, err := io.ReadAll(recorder.Result().Body)
	if err != nil {
		t.Fatal(err)
	}
	return response{status: recorder.Code, header: recorder.Header(), body: string(body)}
}

func get(t *testing.T, handler http.Handler, target string) response {
	t.Helper()
	return fetch(t, handler, http.MethodGet, target)
}

func wantStatus(t *testing.T, got response, status int) {
	t.Helper()
	if got.status != status {
		t.Fatalf("status %d, want %d; body:\n%s", got.status, status, got.body)
	}
}

var tags = regexp.MustCompile(`<[^>]*>`)

// visible is the page's text without markup, so a CIDR whose prefix length is
// set apart still reads as one value.
func visible(body string) string {
	return html.UnescapeString(tags.ReplaceAllString(body, ""))
}

func wantText(t *testing.T, body string, texts ...string) {
	t.Helper()
	shown := visible(body)
	for _, text := range texts {
		if !strings.Contains(body, text) && !strings.Contains(shown, text) {
			t.Errorf("page lacks %q", text)
		}
	}
}

func wantNoText(t *testing.T, body string, texts ...string) {
	t.Helper()
	shown := visible(body)
	for _, text := range texts {
		if strings.Contains(body, text) || strings.Contains(shown, text) {
			t.Errorf("page contains %q", text)
		}
	}
}

func succeeded(at time.Time) *webui.Run {
	return &webui.Run{StartedAt: at.Add(-time.Second), CompletedAt: at}
}

func report(entries ...*ipam.ComparisonEntry) *ipam.ComparisonReport {
	drift := 0
	for _, entry := range entries {
		if entry.State != "matched" && entry.State != "external" {
			drift++
		}
	}
	return &ipam.ComparisonReport{LiveTailnet: "example.ts.net", DriftCount: drift, Entries: entries}
}

func routes(texts ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(texts))
	for i, text := range texts {
		out[i] = netip.MustParsePrefix(text)
	}
	return out
}
