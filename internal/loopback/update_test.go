package loopback_test

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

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
	updateTailnet  = "example.ts.net"
	updateStamp    = "2026-01-02T03:04:05Z"
	updateRegistry = `{
	"siteIDs": {"3": "Boston", "4": "Chicago"},
	"subnetPools": {"10.0.0.0/24": {"site": "hq", "ticket": "T-1"}},
	"serviceAddresses": {"100.100.100.8": "svc:old"},
	"udpPorts": {"hq": {"41641": "router1"}},
	"tenants": {
		"acme": {
			"owner": "netops",
			"addressSpaces": {
				"corp": {"sites": {"3": "Boston"}, "subnetPools": {"10.0.0.0/24": "Boston"}},
				"lab": {},
			},
		},
	},
}
`
)

type updateCall struct {
	name string
	run  func(context.Context, *ipamclient.Client) (any, error)
	// want is the result, or wantError the goa error name of a refusal.
	want      any
	wantError string
	message   string
	// changes is whether the registry bytes differ afterwards.
	changes bool
}

func updateCalls() []updateCall {
	const tailnet = updateTailnet
	acme, corp := new("acme"), new("corp")
	return []updateCall{
		{
			name: "site ID metadata",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateSiteID()(ctx, &ipam.UpdateSiteIDPayload{
					Tailnet: tailnet, ID: "4", Owner: new("bob"), ReservedAt: new(updateStamp),
				})
			},
			want: &ipam.UpdateSiteIDResult{
				ID:         "4",
				Site:       "Chicago",
				Changed:    true,
				Owner:      new("bob"),
				ReservedAt: new(updateStamp),
			},
			changes: true,
		},
		{
			name: "site ID reassignment",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateSiteID()(
					ctx,
					&ipam.UpdateSiteIDPayload{Tailnet: tailnet, ID: "4", NewSite: new("Denver")},
				)
			},
			want:    &ipam.UpdateSiteIDResult{ID: "4", Site: "Denver", Changed: true},
			changes: true,
		},
		{
			name: "site ID rehearsal",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateSiteID()(ctx, &ipam.UpdateSiteIDPayload{
					Tailnet: tailnet, ID: "4", NewSite: new("Denver"), DryRun: true,
				})
			},
			want: &ipam.UpdateSiteIDResult{ID: "4", Site: "Denver", Changed: true},
		},
		{
			name: "mapped site ID cannot move",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateSiteID()(ctx, &ipam.UpdateSiteIDPayload{Tailnet: tailnet, ID: "3", NewSite: new("lab")})
			},
			wantError: "collision", message: "maps it",
		},
		{
			name: "absent site ID",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateSiteID()(ctx, &ipam.UpdateSiteIDPayload{Tailnet: tailnet, ID: "99", Owner: new("bob")})
			},
			wantError: "invalid_input", message: "not reserved",
		},
		{
			name: "nothing to change",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateSiteID()(ctx, &ipam.UpdateSiteIDPayload{Tailnet: tailnet, ID: "4"})
			},
			wantError: "invalid_input",
		},
		{
			name: "site ID stale",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateSiteID()(ctx, &ipam.UpdateSiteIDPayload{
					Tailnet: tailnet, ID: "4", Owner: new("bob"), IfMatch: new("not-the-fingerprint"),
				})
			},
			wantError: "stale", message: "changed since",
		},
		{
			name: "pool metadata and usage",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateSubnetPool()(ctx, &ipam.UpdateSubnetPoolPayload{
					Tailnet: tailnet, CIDR: "10.0.0.0/24", Owner: new("bob"), Usage: new("external"),
					ReservedAt: new(updateStamp),
				})
			},
			want: &ipam.UpdateSubnetPoolResult{
				CIDR: "10.0.0.0/24", Site: "hq", Changed: true, Usage: new("external"), Owner: new("bob"),
				Ticket: new("T-1"), ReservedAt: new(updateStamp),
			},
			changes: true,
		},
		{
			name: "pool in a space",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateSubnetPool()(ctx, &ipam.UpdateSubnetPoolPayload{
					Tailnet: tailnet, CIDR: "10.0.0.0/24", Tenant: acme, Space: corp,
					Owner: new("bob"), ReservedAt: new(updateStamp),
				})
			},
			want: &ipam.UpdateSubnetPoolResult{
				CIDR: "10.0.0.0/24", Site: "Boston", Changed: true, Tenant: acme, Space: corp,
				Owner: new("bob"), ReservedAt: new(updateStamp),
				Mappings: []*ipam.ViaMapping{{
					Label: "4via6:3:Boston:10.0.0.0/24", SiteID: "3", Site: "Boston", CIDR: "10.0.0.0/24",
					Route: "fd7a:115c:a1e0:b1a:0:3:a00:0/120",
				}},
			},
			changes: true,
		},
		{
			name: "pool ticket clear",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateSubnetPool()(ctx, &ipam.UpdateSubnetPoolPayload{
					Tailnet: tailnet, CIDR: "10.0.0.0/24", Clear: []string{"ticket"},
				})
			},
			wantError: "invalid_input", message: "ticket",
		},
		{
			name: "pool set and clear one field",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateSubnetPool()(ctx, &ipam.UpdateSubnetPoolPayload{
					Tailnet: tailnet, CIDR: "10.0.0.0/24", Clear: []string{"reserved_at"}, Owner: new("bob"),
					ReservedAt: new(updateStamp), DryRun: true,
				})
			},
			wantError: "invalid_input", message: "reserved_at",
		},
		{
			name: "pool stale",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateSubnetPool()(ctx, &ipam.UpdateSubnetPoolPayload{
					Tailnet: tailnet, CIDR: "10.0.0.0/24", Owner: new("bob"), IfMatch: new("x"),
				})
			},
			wantError: "stale",
		},
		{
			name: "service address reassignment",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateServiceAddress()(ctx, &ipam.UpdateServiceAddressPayload{
					Tailnet: tailnet, Address: "100.100.100.8", NewService: new("svc:new"),
				})
			},
			want:    &ipam.UpdateServiceAddressResult{Address: "100.100.100.8", Service: "svc:new", Changed: true},
			changes: true,
		},
		{
			name: "service address rehearsal",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateServiceAddress()(ctx, &ipam.UpdateServiceAddressPayload{
					Tailnet:    tailnet,
					Address:    "100.100.100.8",
					Owner:      new("bob"),
					ReservedAt: new(updateStamp),
					DryRun:     true,
				})
			},
			want: &ipam.UpdateServiceAddressResult{
				Address:    "100.100.100.8",
				Service:    "svc:old",
				Changed:    true,
				Owner:      new("bob"),
				ReservedAt: new(updateStamp),
			},
		},
		{
			name: "absent service address",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateServiceAddress()(ctx, &ipam.UpdateServiceAddressPayload{
					Tailnet: tailnet, Address: "100.100.100.9", Owner: new("bob"),
				})
			},
			wantError: "invalid_input",
		},
		{
			name: "service address stale",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateServiceAddress()(ctx, &ipam.UpdateServiceAddressPayload{
					Tailnet: tailnet, Address: "100.100.100.8", Owner: new("bob"), IfMatch: new("x"),
				})
			},
			wantError: "stale",
		},
		{
			name: "UDP port device",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateUDPPort()(ctx, &ipam.UpdateUDPPortPayload{
					Tailnet: tailnet, Site: "hq", Port: "41641", NewDevice: "router2",
				})
			},
			want:    &ipam.UpdateUDPPortResult{Site: "hq", Port: "41641", Device: "router2", Changed: true},
			changes: true,
		},
		{
			name: "UDP port repeat",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateUDPPort()(ctx, &ipam.UpdateUDPPortPayload{
					Tailnet: tailnet, Site: "hq", Port: "41641", NewDevice: "router1",
				})
			},
			want: &ipam.UpdateUDPPortResult{Site: "hq", Port: "41641", Device: "router1"},
		},
		{
			name: "absent UDP port",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateUDPPort()(ctx, &ipam.UpdateUDPPortPayload{
					Tailnet: tailnet, Site: "hq", Port: "41642", NewDevice: "router2",
				})
			},
			wantError: "invalid_input",
		},
		{
			name: "UDP port stale",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateUDPPort()(ctx, &ipam.UpdateUDPPortPayload{
					Tailnet: tailnet, Site: "hq", Port: "41641", NewDevice: "router2", IfMatch: new("x"),
				})
			},
			wantError: "stale",
		},
		{
			name: "tenant owner",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateTenant()(ctx, &ipam.UpdateTenantPayload{
					Tailnet: tailnet, Name: "acme", Owner: new("bob"), ReservedAt: new(updateStamp),
				})
			},
			want: &ipam.UpdateTenantResult{
				Name:       "acme",
				Changed:    true,
				Owner:      new("bob"),
				ReservedAt: new(updateStamp),
			},
			changes: true,
		},
		{
			name: "tenant rehearsal",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateTenant()(ctx, &ipam.UpdateTenantPayload{
					Tailnet: tailnet, Name: "acme", Clear: []string{"owner"}, DryRun: true,
				})
			},
			want: &ipam.UpdateTenantResult{Name: "acme", Changed: true},
		},
		{
			name: "default tenant",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateTenant()(
					ctx,
					&ipam.UpdateTenantPayload{Tailnet: tailnet, Name: "default", Owner: new("bob")},
				)
			},
			wantError: "invalid_input", message: "implicit",
		},
		{
			name: "tenant stale",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateTenant()(ctx, &ipam.UpdateTenantPayload{
					Tailnet: tailnet, Name: "acme", Owner: new("bob"), IfMatch: new("x"),
				})
			},
			wantError: "stale",
		},
		{
			name: "space description",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateSpace()(ctx, &ipam.UpdateSpacePayload{
					Tailnet:     tailnet,
					Tenant:      acme,
					Space:       "lab",
					Description: new("scratch"),
					ReservedAt:  new(updateStamp),
				})
			},
			want: &ipam.UpdateSpaceResult{
				Tenant: acme, Space: "lab", Changed: true, Description: new("scratch"), ReservedAt: new(updateStamp),
			},
			changes: true,
		},
		{
			name: "the tailnet space",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateSpace()(
					ctx,
					&ipam.UpdateSpacePayload{Tailnet: tailnet, Space: "tailnet", Owner: new("bob")},
				)
			},
			wantError: "invalid_input", message: "implicit",
		},
		{
			name: "space stale",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.UpdateSpace()(ctx, &ipam.UpdateSpacePayload{
					Tailnet: tailnet, Tenant: acme, Space: "lab", Owner: new("bob"), IfMatch: new("x"),
				})
			},
			wantError: "stale",
		},
	}
}

func TestUpdateMethodsOverTheLoopback(t *testing.T) {
	t.Parallel()
	for _, call := range updateCalls() {
		t.Run(call.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			path := hujsonstore.Path(dir, updateTailnet)
			if err := os.WriteFile(path, []byte(updateRegistry), 0o600); err != nil {
				t.Fatal(err)
			}
			svc := &ipamsvc.Service{Ledger: registry.NewLedger(hujsonstore.New(dir, nil), nil)}

			var got any
			err := loopback.Run(t.Context(), ipamhttp.NewHandler(svc), nil,
				func(ctx context.Context, client *ipamclient.Client) error {
					var callErr error
					got, callErr = call.run(ctx, client)
					return callErr
				})
			assertUpdateOutcome(t, call, got, err)
			after, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if changed := string(after) != updateRegistry; changed != call.changes {
				t.Errorf("registry changed = %v, want %v:\n%s", changed, call.changes, after)
			}
		})
	}
}

func assertUpdateOutcome(t *testing.T, call updateCall, got any, err error) {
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
