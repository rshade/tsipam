package ipamconn_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	goa "goa.design/goa/v3/pkg"

	ipamclient "github.com/rshade/tsipam/gen/http/ipam/client"
	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/ipamconn"
	"github.com/rshade/tsipam/internal/ipamhttp"
	"github.com/rshade/tsipam/internal/ipamsvc"
	"github.com/rshade/tsipam/internal/loopback"
	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/registry/storetest"
)

const tailnet = "corp"

func TestMethodsSetsEveryEndpoint(t *testing.T) {
	t.Parallel()
	methods := reflect.ValueOf(*ipamconn.Methods(ipamconn.NewClient("http", "tsipam.local", nil)))
	for i := range methods.NumField() {
		if methods.Field(i).IsNil() {
			t.Errorf("%s is not set", methods.Type().Field(i).Name)
		}
	}
}

// withMethods runs fn with the service methods of a loopback client for service.
func withMethods(t *testing.T, service ipam.Service, fn func(context.Context, *ipam.Client)) {
	t.Helper()
	err := loopback.Run(t.Context(), ipamhttp.NewHandler(service), nil,
		func(ctx context.Context, client *ipamclient.Client) error {
			fn(ctx, ipamconn.Methods(client))
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
}

func TestMethodsListReservationsOverTheLoopback(t *testing.T) {
	t.Parallel()
	service := &ipamsvc.Service{Ledger: registry.NewLedger(storetest.NewMemStore(), nil)}
	withMethods(t, service, func(ctx context.Context, methods *ipam.Client) {
		seed(ctx, t, methods)

		sites, err := methods.ListSiteIds(ctx, &ipam.ListSiteIdsPayload{Tailnet: tailnet})
		if err != nil || len(sites) != 1 || sites[0].ID != "3" || sites[0].Site != "Boston" {
			t.Errorf("ListSiteIds = %+v, %v", sites, err)
		}
		pools, err := methods.ListSubnetPools(ctx, &ipam.ListSubnetPoolsPayload{Tailnet: tailnet})
		if err != nil || len(pools) != 1 || pools[0].CIDR != "10.20.0.0/16" {
			t.Errorf("ListSubnetPools = %+v, %v", pools, err)
		}
		services, err := methods.ListServiceAddresses(ctx, &ipam.ListServiceAddressesPayload{Tailnet: tailnet})
		if err != nil || len(services) != 1 || services[0].Service != "svc:dashboard" {
			t.Errorf("ListServiceAddresses = %+v, %v", services, err)
		}
		ports, err := methods.ListUDPPorts(ctx, &ipam.ListUDPPortsPayload{Tailnet: tailnet})
		if err != nil || len(ports) != 1 || ports[0].Device != "router" {
			t.Errorf("ListUDPPorts = %+v, %v", ports, err)
		}
		tenants, err := methods.ListTenants(ctx, &ipam.ListTenantsPayload{Tailnet: tailnet})
		if err != nil || len(tenants) != 2 || tenants[1].Name != "acme" {
			t.Errorf("ListTenants = %+v, %v", tenants, err)
		}
		spaces, err := methods.ListSpaces(ctx, &ipam.ListSpacesPayload{Tailnet: tailnet, Tenant: new("acme")})
		if err != nil || len(spaces) != 1 || spaces[0].Name != "corp" {
			t.Errorf("ListSpaces = %+v, %v", spaces, err)
		}
	})
}

// The pages tell an unsupported history apart from a failure by its name.
func TestMethodsKeepErrorNames(t *testing.T) {
	t.Parallel()
	service := &ipamsvc.Service{Ledger: registry.NewLedger(storetest.NewMemStore(), nil)}
	withMethods(t, service, func(ctx context.Context, methods *ipam.Client) {
		_, err := methods.ListSpaces(ctx, &ipam.ListSpacesPayload{Tailnet: tailnet, Tenant: new("Not A Tenant")})
		serviceErr, ok := errors.AsType[*goa.ServiceError](err)
		if !ok || serviceErr.Name != "invalid_input" {
			t.Errorf("error = %T %v, want invalid_input", err, err)
		}
	})
}

func seed(ctx context.Context, t *testing.T, methods *ipam.Client) {
	t.Helper()
	_, siteErr := methods.ReserveSiteID(ctx, &ipam.ReserveSiteIDPayload{Tailnet: tailnet, ID: "3", Site: "Boston"})
	_, poolErr := methods.ReserveSubnetPool(ctx, &ipam.ReserveSubnetPoolPayload{
		Tailnet: tailnet, CIDR: "10.20.0.0/16", Site: "Chicago",
	})
	_, serviceErr := methods.ReserveServiceAddress(ctx, &ipam.ReserveServiceAddressPayload{
		Tailnet: tailnet, Address: "100.100.100.8", Service: "dashboard",
	})
	_, portErr := methods.ReserveUDPPort(ctx, &ipam.ReserveUDPPortPayload{
		Tailnet: tailnet, Site: "Boston", Port: "41642", Device: "router",
	})
	_, tenantErr := methods.ReserveTenant(ctx, &ipam.ReserveTenantPayload{Tailnet: tailnet, Name: "acme"})
	_, spaceErr := methods.ReserveSpace(ctx, &ipam.ReserveSpacePayload{
		Tailnet: tailnet, Space: "corp", Tenant: new("acme"),
	})
	for _, err := range []error{siteErr, poolErr, serviceErr, portErr, tenantErr, spaceErr} {
		if err != nil {
			t.Fatal(err)
		}
	}
}
