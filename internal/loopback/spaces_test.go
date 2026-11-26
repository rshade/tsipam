package loopback_test

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	goa "goa.design/goa/v3/pkg"

	ipamclient "github.com/rshade/tsipam/gen/http/ipam/client"
	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/ipamhttp"
	"github.com/rshade/tsipam/internal/ipamsvc"
	"github.com/rshade/tsipam/internal/loopback"
	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/registry/hujsonstore"
)

const (
	spacesTailnet  = "example.ts.net"
	spacesRegistry = `{
	"siteIDs": {"3": "Boston", "4": "Chicago", "20": "acme-boston"},
	"subnetPools": {"10.0.0.0/24": "hq"},
	"tenants": {
		"acme": {
			"owner": "netops",
			"addressSpaces": {
				"corp": {"sites": {"3": "Boston"}, "subnetPools": {"10.0.0.0/24": "Boston"}},
				"lab": {},
			},
		},
		"globex": {},
	},
}
`
)

type spaceCall struct {
	name, method string
	run          func(context.Context, *ipamclient.Client) (any, error)
	// want is the result, or the goa error name of a refusal.
	want      any
	wantError string
	message   string
}

func spaceCalls() []spaceCall {
	const tailnet = spacesTailnet
	acme, corp := new("acme"), new("corp")
	mapping := []*ipam.ViaMapping{{
		Label: "4via6:3:Boston:10.0.0.0/24", SiteID: "3", Site: "Boston", CIDR: "10.0.0.0/24",
		Route: "fd7a:115c:a1e0:b1a:0:3:a00:0/120",
	}}
	return []spaceCall{
		{
			name: "list tenants", method: "list_tenants",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ListTenants()(ctx, &ipam.ListTenantsPayload{Tailnet: tailnet})
			},
			want: []*ipam.TenantRecord{
				{Name: "default"}, {Name: "acme", SpaceCount: 2, Owner: new("netops")}, {Name: "globex"},
			},
		},
		{
			name: "reserve tenant", method: "reserve_tenant",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ReserveTenant()(ctx, &ipam.ReserveTenantPayload{Tailnet: tailnet, Name: "initech"})
			},
			want: &ipam.ReserveTenantResult{Name: "initech", Changed: true},
		},
		{
			name: "tenant case variant", method: "reserve_tenant",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ReserveTenant()(ctx, &ipam.ReserveTenantPayload{Tailnet: tailnet, Name: "ACME"})
			},
			wantError: "collision", message: "differs only in case",
		},
		{
			name: "reserve the default tenant", method: "reserve_tenant",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ReserveTenant()(ctx, &ipam.ReserveTenantPayload{Tailnet: tailnet, Name: "default"})
			},
			wantError: "invalid_input", message: "implicit",
		},
		{
			name: "release tenant", method: "release_tenant",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ReleaseTenant()(ctx, &ipam.ReleaseTenantPayload{Tailnet: tailnet, Name: "globex"})
			},
			want: &ipam.ReleaseTenantResult{Name: "globex", Changed: true},
		},
		{
			name: "release a tenant in use", method: "release_tenant",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ReleaseTenant()(ctx, &ipam.ReleaseTenantPayload{Tailnet: tailnet, Name: "acme"})
			},
			wantError: "collision", message: "address space",
		},
		{
			name: "release a tenant with a slash", method: "release_tenant",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ReleaseTenant()(ctx, &ipam.ReleaseTenantPayload{Tailnet: tailnet, Name: "a/b"})
			},
			wantError: "invalid_input", message: "a/b",
		},
		{
			name: "list spaces", method: "list_spaces",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ListSpaces()(ctx, &ipam.ListSpacesPayload{Tailnet: tailnet, Tenant: acme})
			},
			want: []*ipam.SpaceRecord{
				{
					Tenant: acme, Name: "corp", PoolCount: 1,
					Mappings: []*ipam.SpaceMapping{{SiteID: "3", Site: "Boston", PoolCount: 1}},
				},
				{Tenant: acme, Name: "lab", Mappings: []*ipam.SpaceMapping{}},
			},
		},
		{
			name: "list spaces of the default tenant", method: "list_spaces",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ListSpaces()(ctx, &ipam.ListSpacesPayload{Tailnet: tailnet})
			},
			want: []*ipam.SpaceRecord{},
		},
		{
			name: "list spaces of no tenant", method: "list_spaces",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ListSpaces()(ctx, &ipam.ListSpacesPayload{Tailnet: tailnet, Tenant: new("nobody")})
			},
			wantError: "invalid_input", message: "does not exist",
		},
		{
			name: "reserve space", method: "reserve_space",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ReserveSpace()(ctx, &ipam.ReserveSpacePayload{
					Tailnet: tailnet, Tenant: new("globex"), Space: "corp", ReservedAt: new("2026-01-02T03:04:05Z"),
				})
			},
			want: &ipam.ReserveSpaceResult{
				Tenant: new("globex"), Space: "corp", Changed: true, ReservedAt: new("2026-01-02T03:04:05Z"),
			},
		},
		{
			name: "reserve space in the default tenant", method: "reserve_space",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ReserveSpace()(ctx, &ipam.ReserveSpacePayload{Tailnet: tailnet, Space: "plant"})
			},
			want: &ipam.ReserveSpaceResult{Space: "plant", Changed: true},
		},
		{
			name: "space case variant", method: "reserve_space",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ReserveSpace()(ctx, &ipam.ReserveSpacePayload{Tailnet: tailnet, Tenant: acme, Space: "Corp"})
			},
			wantError: "collision", message: "differs only in case",
		},
		{
			name: "reserve the default space", method: "reserve_space",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ReserveSpace()(ctx, &ipam.ReserveSpacePayload{Tailnet: tailnet, Space: "tailnet"})
			},
			wantError: "invalid_input", message: "implicit",
		},
		{
			name: "release space", method: "release_space",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ReleaseSpace()(ctx, &ipam.ReleaseSpacePayload{Tailnet: tailnet, Tenant: acme, Space: "lab"})
			},
			want: &ipam.ReleaseSpaceResult{Tenant: acme, Space: "lab", Changed: true},
		},
		{
			name: "release a space in use", method: "release_space",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ReleaseSpace()(ctx, &ipam.ReleaseSpacePayload{Tailnet: tailnet, Tenant: acme, Space: "corp"})
			},
			wantError: "collision", message: "cannot be released",
		},
		{
			name: "release a space with a slash", method: "release_space",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ReleaseSpace()(ctx, &ipam.ReleaseSpacePayload{Tailnet: tailnet, Tenant: acme, Space: "a/b"})
			},
			wantError: "invalid_input", message: "a/b",
		},
		{
			name: "map by via prefix", method: "map_space",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.MapSpace()(ctx, &ipam.MapSpacePayload{
					Tailnet: tailnet, Tenant: acme, Space: "corp",
					SiteID: "fd7a:115c:a1e0:b1a:0:14:a00:0/120", Site: new("Boston"),
				})
			},
			want: &ipam.MapSpaceResult{Tenant: acme, Space: "corp", SiteID: "20", Site: "Boston", Changed: true},
		},
		{
			name: "map an ID in use", method: "map_space",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.MapSpace()(
					ctx,
					&ipam.MapSpacePayload{Tailnet: tailnet, Tenant: acme, Space: "lab", SiteID: "3"},
				)
			},
			wantError: "collision", message: `space "corp"`,
		},
		{
			name: "map an unreserved ID", method: "map_space",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.MapSpace()(
					ctx,
					&ipam.MapSpacePayload{Tailnet: tailnet, Tenant: acme, Space: "lab", SiteID: "9"},
				)
			},
			wantError: "invalid_input", message: "not reserved",
		},
		{
			name: "unmap by via prefix", method: "unmap_space",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UnmapSpace()(ctx, &ipam.UnmapSpacePayload{
					Tailnet: tailnet, Tenant: acme, Space: "corp", SiteID: "fd7a:115c:a1e0:b1a:0:3:a00:0/120",
				})
			},
			want: &ipam.UnmapSpaceResult{Tenant: acme, Space: "corp", SiteID: "3", Changed: true},
		},
		{
			name: "unmap in no space", method: "unmap_space",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UnmapSpace()(ctx, &ipam.UnmapSpacePayload{Tailnet: tailnet, Space: "nowhere", SiteID: "3"})
			},
			wantError: "invalid_input", message: "does not exist",
		},
		{
			name: "release a mapped site ID", method: "release_site_id",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ReleaseSiteID()(ctx, &ipam.ReleaseSiteIDPayload{Tailnet: tailnet, ID: "3"})
			},
			wantError: "collision", message: `space "corp" of tenant "acme"`,
		},
		{
			name: "list pools of a space", method: "list_subnet_pools",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ListSubnetPools()(
					ctx,
					&ipam.ListSubnetPoolsPayload{Tailnet: tailnet, Tenant: acme, Space: corp},
				)
			},
			want: []*ipam.SubnetPoolReservation{
				{CIDR: "10.0.0.0/24", Site: "Boston", Tenant: acme, Space: corp, Mappings: mapping},
			},
		},
		{
			name: "list pools of the default space", method: "list_subnet_pools",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ListSubnetPools()(ctx, &ipam.ListSubnetPoolsPayload{Tailnet: tailnet})
			},
			want: []*ipam.SubnetPoolReservation{{CIDR: "10.0.0.0/24", Site: "hq"}},
		},
		{
			name: "list pools of a tenant without a space", method: "list_subnet_pools",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ListSubnetPools()(ctx, &ipam.ListSubnetPoolsPayload{Tailnet: tailnet, Tenant: acme})
			},
			wantError: "invalid_input", message: "--space",
		},
		{
			name: "reserve an external pool", method: "reserve_subnet_pool",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ReserveSubnetPool()(ctx, &ipam.ReserveSubnetPoolPayload{
					Tailnet: tailnet,
					Tenant:  acme,
					Space:   corp,
					CIDR:    "10.9.0.0/16",
					Site:    "plant",
					Usage:   new("external"),
				})
			},
			want: &ipam.ReserveSubnetPoolResult{
				CIDR: "10.9.0.0/16", Site: "plant", Changed: true, Tenant: acme, Space: corp, Usage: new("external"),
			},
		},
		{
			name: "reserve with an unknown usage", method: "reserve_subnet_pool",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ReserveSubnetPool()(ctx, &ipam.ReserveSubnetPoolPayload{
					Tailnet: tailnet, CIDR: "10.9.0.0/16", Site: "plant", Usage: new("transit"),
				})
			},
			wantError: "invalid_input", message: "transit",
		},
		{
			name: "allocate in a mapped space", method: "allocate_subnet_pool",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.AllocateSubnetPool()(ctx, &ipam.AllocateSubnetPoolPayload{
					Tailnet: tailnet, Tenant: acme, Space: corp, Pool: "10.0.0.0/16", Size: 24, Site: "plant",
					LiveTaken: []string{"fd7a:115c:a1e0:b1a:0:3:a00:100/120"}, LiveRead: true,
				})
			},
			want: &ipam.AllocateSubnetPoolResult{
				CIDR: "10.0.2.0/24", Site: "plant", Changed: true, Tenant: acme, Space: corp,
			},
		},
		{
			name: "allocate in a mapped space without a live read", method: "allocate_subnet_pool",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.AllocateSubnetPool()(ctx, &ipam.AllocateSubnetPoolPayload{
					Tailnet: tailnet, Tenant: acme, Space: corp, Pool: "10.0.0.0/16", Size: 24, Site: "plant",
				})
			},
			wantError: "invalid_input", message: "live read",
		},
		{
			name: "release a pool of a space", method: "release_subnet_pool",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ReleaseSubnetPool()(ctx, &ipam.ReleaseSubnetPoolPayload{
					Tailnet: tailnet, Tenant: acme, Space: corp, CIDR: "10.0.0.0/24",
				})
			},
			want: &ipam.ReleaseSubnetPoolResult{CIDR: "10.0.0.0/24", Changed: true, Tenant: acme, Space: corp},
		},
	}
}

func TestSpaceMethodsOverTheLoopback(t *testing.T) {
	t.Parallel()
	for _, call := range spaceCalls() {
		t.Run(call.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			path := hujsonstore.Path(dir, spacesTailnet)
			if err := os.WriteFile(path, []byte(spacesRegistry), 0o600); err != nil {
				t.Fatal(err)
			}
			recorder := tracetest.NewSpanRecorder()
			provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
			ctx, command := provider.Tracer("test").Start(t.Context(), "tsipam")
			svc := &ipamsvc.Service{Ledger: registry.NewLedger(hujsonstore.New(dir, nil), nil)}
			handler := ipamhttp.NewHandler(svc, ipamhttp.WithTracerProvider(provider))

			var got any
			err := loopback.Run(ctx, handler, nil, func(ctx context.Context, client *ipamclient.Client) error {
				var callErr error
				got, callErr = call.run(ctx, client)
				return callErr
			})
			command.End()
			assertSpaceOutcome(t, call, got, err)
			assertSpaceSpan(t, recorder.Ended(), call)
			if call.wantError == "" {
				return
			}
			after, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if string(after) != spacesRegistry {
				t.Errorf("a refusal changed the registry: %s", after)
			}
		})
	}
}

func assertSpaceOutcome(t *testing.T, call spaceCall, got any, err error) {
	t.Helper()
	if call.wantError == "" {
		if err != nil || !reflect.DeepEqual(got, call.want) {
			t.Errorf("result = %+v, %v; want %+v", got, err, call.want)
		}
		return
	}
	refusal, ok := errors.AsType[*goa.ServiceError](err)
	if !ok || refusal.Name != call.wantError || !strings.Contains(refusal.Message, call.message) {
		t.Errorf("error = %v, want %s saying %q", err, call.wantError, call.message)
	}
}

func assertSpaceSpan(t *testing.T, spans []sdktrace.ReadOnlySpan, call spaceCall) {
	t.Helper()
	if len(spans) == 0 || spans[0].Name() != call.method {
		t.Fatalf("spans = %v, want one named %s first", spans, call.method)
	}
	span := spans[0]
	if len(span.Attributes()) != 0 || len(span.Events()) != 0 {
		t.Errorf("span carries attributes %v and events %v, want none", span.Attributes(), span.Events())
	}
	if span.Status().Description != call.wantError {
		t.Errorf("span status = %q, want %q and no error text", span.Status().Description, call.wantError)
	}
}
