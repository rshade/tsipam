package loopback_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	goa "goa.design/goa/v3/pkg"

	ipamclient "github.com/rshade/tsipam/gen/http/ipam/client"
	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/ipamhttp"
	"github.com/rshade/tsipam/internal/ipamsvc"
	"github.com/rshade/tsipam/internal/loopback"
	"github.com/rshade/tsipam/internal/precondition"
	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/registry/hujsonstore"
	"github.com/rshade/tsipam/internal/registry/sqlitestore"
)

// guarded is one kind of entry the round trip covers. find lists the kind and
// returns the precondition of its record; update, when set, changes the entry;
// remove releases, unmaps, or removes it.
type guarded struct {
	name   string
	find   func(context.Context, *ipamclient.Client) (string, error)
	update func(context.Context, *ipamclient.Client, string) error
	remove func(context.Context, *ipamclient.Client, string) error
}

func guardedKinds() []guarded {
	const tailnet = updateTailnet
	acme, corp, plant := new("acme"), new("corp"), new("plant")
	return []guarded{
		{
			name: "site ID",
			find: func(ctx context.Context, c *ipamclient.Client) (string, error) {
				records, err := c.ListSiteIds()(ctx, &ipam.ListSiteIdsPayload{Tailnet: tailnet})
				return pick(
					records,
					err,
					func(r *ipam.SiteIDReservation) bool { return r.ID == "5" },
					precondition.SiteID,
				)
			},
			update: func(ctx context.Context, c *ipamclient.Client, ifMatch string) error {
				_, err := c.UpdateSiteID()(ctx, &ipam.UpdateSiteIDPayload{
					Tailnet: tailnet, ID: "5", Owner: new("bob"), IfMatch: &ifMatch,
				})
				return err
			},
			remove: func(ctx context.Context, c *ipamclient.Client, ifMatch string) error {
				_, err := c.ReleaseSiteID()(
					ctx,
					&ipam.ReleaseSiteIDPayload{Tailnet: tailnet, ID: "5", IfMatch: &ifMatch},
				)
				return err
			},
		},
		poolKind("pool in the tailnet space", nil, nil, "10.0.0.0/24"),
		poolKind("pool in a tenant's space", acme, corp, "10.1.0.0/24"),
		poolKind("pool in a space of the default tenant", nil, plant, "10.2.0.0/24"),
		{
			name: "Service address",
			find: func(ctx context.Context, c *ipamclient.Client) (string, error) {
				records, err := c.ListServiceAddresses()(ctx, &ipam.ListServiceAddressesPayload{Tailnet: tailnet})
				return pick(
					records,
					err,
					func(*ipam.ServiceAddressReservation) bool { return true },
					precondition.ServiceAddress,
				)
			},
			update: func(ctx context.Context, c *ipamclient.Client, ifMatch string) error {
				_, err := c.UpdateServiceAddress()(ctx, &ipam.UpdateServiceAddressPayload{
					Tailnet: tailnet, Address: "100.100.100.8", NewService: new("svc:new"), IfMatch: &ifMatch,
				})
				return err
			},
			remove: func(ctx context.Context, c *ipamclient.Client, ifMatch string) error {
				_, err := c.ReleaseServiceAddress()(ctx, &ipam.ReleaseServiceAddressPayload{
					Tailnet: tailnet, Address: "100.100.100.8", IfMatch: &ifMatch,
				})
				return err
			},
		},
		{
			name: "UDP port",
			find: func(ctx context.Context, c *ipamclient.Client) (string, error) {
				records, err := c.ListUDPPorts()(ctx, &ipam.ListUDPPortsPayload{Tailnet: tailnet})
				return pick(records, err, func(*ipam.UDPPortReservation) bool { return true }, precondition.UDPPort)
			},
			update: func(ctx context.Context, c *ipamclient.Client, ifMatch string) error {
				_, err := c.UpdateUDPPort()(ctx, &ipam.UpdateUDPPortPayload{
					Tailnet: tailnet, Site: "hq", Port: "41641", NewDevice: "router2", IfMatch: &ifMatch,
				})
				return err
			},
			remove: func(ctx context.Context, c *ipamclient.Client, ifMatch string) error {
				_, err := c.ReleaseUDPPort()(ctx, &ipam.ReleaseUDPPortPayload{
					Tailnet: tailnet, Site: "hq", Port: "41641", IfMatch: &ifMatch,
				})
				return err
			},
		},
		{
			name: "tenant",
			find: func(ctx context.Context, c *ipamclient.Client) (string, error) {
				records, err := c.ListTenants()(ctx, &ipam.ListTenantsPayload{Tailnet: tailnet})
				return pick(
					records,
					err,
					func(r *ipam.TenantRecord) bool { return r.Name == "globex" },
					precondition.Tenant,
				)
			},
			update: func(ctx context.Context, c *ipamclient.Client, ifMatch string) error {
				_, err := c.UpdateTenant()(ctx, &ipam.UpdateTenantPayload{
					Tailnet: tailnet, Name: "globex", Owner: new("bob"), Description: new("d"), IfMatch: &ifMatch,
				})
				return err
			},
			remove: func(ctx context.Context, c *ipamclient.Client, ifMatch string) error {
				_, err := c.ReleaseTenant()(
					ctx,
					&ipam.ReleaseTenantPayload{Tailnet: tailnet, Name: "globex", IfMatch: &ifMatch},
				)
				return err
			},
		},
		spaceKind("space of a tenant", acme, "lab"),
		spaceKind("space of the default tenant", nil, "yard"),
		{
			name: "site mapping",
			find: func(ctx context.Context, c *ipamclient.Client) (string, error) {
				result, err := c.ListSpaces()(ctx, &ipam.ListSpacesPayload{Tailnet: tailnet, Tenant: acme})
				if err != nil {
					return "", err
				}
				records, _ := result.([]*ipam.SpaceRecord)
				for _, record := range records {
					if record.Name == "corp" && len(record.Mappings) == 1 {
						return precondition.SiteMapping(record, record.Mappings[0]), nil
					}
				}
				return "", errors.New("no mapping listed")
			},
			remove: func(ctx context.Context, c *ipamclient.Client, ifMatch string) error {
				_, err := c.UnmapSpace()(ctx, &ipam.UnmapSpacePayload{
					Tailnet: tailnet, Tenant: acme, Space: "corp", SiteID: "3", IfMatch: &ifMatch,
				})
				return err
			},
		},
		{
			name: "source",
			find: func(ctx context.Context, c *ipamclient.Client) (string, error) {
				records, err := c.ListSources()(ctx, &ipam.ListSourcesPayload{Tailnet: tailnet})
				return pick(records, err, func(*ipam.SourceRecord) bool { return true }, precondition.Source)
			},
			remove: func(ctx context.Context, c *ipamclient.Client, ifMatch string) error {
				_, err := c.RemoveSource()(ctx, &ipam.RemoveSourcePayload{
					Tailnet: tailnet, Tenant: acme, Space: "corp", Name: "usw2", IfMatch: &ifMatch,
				})
				return err
			},
		},
	}
}

func poolKind(name string, tenant, space *string, cidr string) guarded {
	return guarded{
		name: name,
		find: func(ctx context.Context, c *ipamclient.Client) (string, error) {
			records, err := c.ListSubnetPools()(ctx, &ipam.ListSubnetPoolsPayload{
				Tailnet: updateTailnet, Tenant: tenant, Space: space,
			})
			return pick(
				records,
				err,
				func(r *ipam.SubnetPoolReservation) bool { return r.CIDR == cidr },
				precondition.SubnetPool,
			)
		},
		update: func(ctx context.Context, c *ipamclient.Client, ifMatch string) error {
			_, err := c.UpdateSubnetPool()(ctx, &ipam.UpdateSubnetPoolPayload{
				Tailnet: updateTailnet, CIDR: cidr, Tenant: tenant, Space: space,
				Usage: new("external"), Owner: new("bob"), IfMatch: &ifMatch,
			})
			return err
		},
		remove: func(ctx context.Context, c *ipamclient.Client, ifMatch string) error {
			_, err := c.ReleaseSubnetPool()(ctx, &ipam.ReleaseSubnetPoolPayload{
				Tailnet: updateTailnet, CIDR: cidr, Tenant: tenant, Space: space, IfMatch: &ifMatch,
			})
			return err
		},
	}
}

func spaceKind(name string, tenant *string, space string) guarded {
	return guarded{
		name: name,
		find: func(ctx context.Context, c *ipamclient.Client) (string, error) {
			records, err := c.ListSpaces()(ctx, &ipam.ListSpacesPayload{Tailnet: updateTailnet, Tenant: tenant})
			return pick(records, err, func(r *ipam.SpaceRecord) bool { return r.Name == space }, precondition.Space)
		},
		update: func(ctx context.Context, c *ipamclient.Client, ifMatch string) error {
			_, err := c.UpdateSpace()(ctx, &ipam.UpdateSpacePayload{
				Tailnet: updateTailnet, Tenant: tenant, Space: space, Owner: new("bob"), IfMatch: &ifMatch,
			})
			return err
		},
		remove: func(ctx context.Context, c *ipamclient.Client, ifMatch string) error {
			_, err := c.ReleaseSpace()(ctx, &ipam.ReleaseSpacePayload{
				Tailnet: updateTailnet, Tenant: tenant, Space: space, IfMatch: &ifMatch,
			})
			return err
		},
	}
}

// pick returns the precondition of the first listed record that match accepts.
func pick[R any](result any, err error, match func(R) bool, fingerprint func(R) string) (string, error) {
	if err != nil {
		return "", err
	}
	records, _ := result.([]R)
	for _, record := range records {
		if match(record) {
			return fingerprint(record), nil
		}
	}
	return "", errors.New("record not listed")
}

// seedGuarded reserves one entry of every kind, each with a field that a record
// shows differently from how it is stored.
func seedGuarded(ctx context.Context, c *ipamclient.Client) error {
	const tailnet = updateTailnet
	acme, corp := new("acme"), new("corp")
	steps := []func() error{
		func() error {
			_, err := c.ReserveSiteID()(ctx, &ipam.ReserveSiteIDPayload{
				Tailnet: tailnet, ID: "3", Site: "Boston", Owner: new("netops"),
			})
			return err
		},
		func() error {
			_, err := c.ReserveSiteID()(ctx, &ipam.ReserveSiteIDPayload{
				Tailnet:     tailnet,
				ID:          "5",
				Site:        "Denver",
				Owner:       new("alice"),
				Description: new("lab"),
				Ticket:      new("T-5"),
			})
			return err
		},
		func() error {
			_, err := c.ReserveSubnetPool()(ctx, &ipam.ReserveSubnetPoolPayload{
				Tailnet: tailnet, CIDR: "10.0.0.0/24", Site: "hq", Usage: new("external"), Owner: new("alice"),
			})
			return err
		},
		func() error {
			_, err := c.ReserveTenant()(
				ctx,
				&ipam.ReserveTenantPayload{Tailnet: tailnet, Name: "acme", Owner: new("netops")},
			)
			return err
		},
		func() error {
			_, err := c.ReserveTenant()(ctx, &ipam.ReserveTenantPayload{Tailnet: tailnet, Name: "globex"})
			return err
		},
		func() error {
			_, err := c.ReserveSpace()(ctx, &ipam.ReserveSpacePayload{Tailnet: tailnet, Tenant: acme, Space: "corp"})
			return err
		},
		func() error {
			_, err := c.ReserveSpace()(ctx, &ipam.ReserveSpacePayload{
				Tailnet: tailnet, Tenant: acme, Space: "lab", Owner: new("carol"),
			})
			return err
		},
		func() error {
			_, err := c.ReserveSpace()(ctx, &ipam.ReserveSpacePayload{Tailnet: tailnet, Space: "plant"})
			return err
		},
		func() error {
			_, err := c.ReserveSpace()(
				ctx,
				&ipam.ReserveSpacePayload{Tailnet: tailnet, Space: "yard", Ticket: new("T-9")},
			)
			return err
		},
		func() error {
			_, err := c.ReserveSubnetPool()(ctx, &ipam.ReserveSubnetPoolPayload{
				Tailnet: tailnet, CIDR: "10.1.0.0/24", Site: "Boston", Tenant: acme, Space: corp, Owner: new("alice"),
			})
			return err
		},
		func() error {
			_, err := c.ReserveSubnetPool()(ctx, &ipam.ReserveSubnetPoolPayload{
				Tailnet: tailnet, CIDR: "10.2.0.0/24", Site: "Boston", Space: new("plant"),
			})
			return err
		},
		func() error {
			_, err := c.MapSpace()(
				ctx,
				&ipam.MapSpacePayload{Tailnet: tailnet, Tenant: acme, Space: "corp", SiteID: "3"},
			)
			return err
		},
		func() error {
			_, err := c.AddSource()(ctx, &ipam.AddSourcePayload{
				Tailnet: tailnet, Tenant: acme, Space: "corp", Name: "usw2", Type: "aws-vpc",
				Settings: map[string]string{"region": "us-west-2", "resource": "subnet"},
			})
			return err
		},
		func() error {
			_, err := c.ReserveServiceAddress()(ctx, &ipam.ReserveServiceAddressPayload{
				Tailnet: tailnet, Address: "100.100.100.8", Service: "svc:old", Owner: new("alice"),
			})
			return err
		},
		func() error {
			_, err := c.ReserveUDPPort()(ctx, &ipam.ReserveUDPPortPayload{
				Tailnet: tailnet, Site: "hq", Port: "41641", Device: "router1",
			})
			return err
		},
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

func isStale(err error) bool {
	refusal, ok := errors.AsType[*goa.ServiceError](err)
	return ok && refusal.Name == "stale"
}

// roundTrip drives every kind through the list methods and back: the
// precondition of a listed record must be accepted by an update, then by the
// removal that follows a fresh listing, and a wrong one must come back as stale.
func roundTrip(ctx context.Context, t *testing.T, client *ipamclient.Client) {
	t.Helper()
	if err := seedGuarded(ctx, client); err != nil {
		t.Fatalf("seeding: %v", err)
	}
	for _, kind := range guardedKinds() {
		if err := checkKind(ctx, client, kind); err != nil {
			t.Errorf("%s: %v", kind.name, err)
		}
	}
}

func checkKind(ctx context.Context, client *ipamclient.Client, kind guarded) error {
	before, err := kind.find(ctx, client)
	if err != nil {
		return err
	}
	if kind.update != nil {
		var updateErr error
		if before, updateErr = checkUpdate(ctx, client, kind, before); updateErr != nil {
			return updateErr
		}
	}
	if staleErr := kind.remove(ctx, client, "not-the-fingerprint"); !isStale(staleErr) {
		return errors.New("a removal with a wrong precondition did not fail with stale")
	}
	if removeErr := kind.remove(ctx, client, before); removeErr != nil {
		return errors.New("a removal with the listed precondition failed: " + removeErr.Error())
	}
	if _, findErr := kind.find(ctx, client); findErr == nil {
		return errors.New("the entry is still listed after its removal")
	}
	return nil
}

// checkUpdate runs an update with the listed precondition and returns the
// precondition of the entry afterwards.
func checkUpdate(ctx context.Context, client *ipamclient.Client, kind guarded, before string) (string, error) {
	if staleErr := kind.update(ctx, client, "not-the-fingerprint"); !isStale(staleErr) {
		return "", errors.New("an update with a wrong precondition did not fail with stale")
	}
	if updateErr := kind.update(ctx, client, before); updateErr != nil {
		return "", errors.New("an update with the listed precondition failed: " + updateErr.Error())
	}
	after, findErr := kind.find(ctx, client)
	if findErr != nil {
		return "", findErr
	}
	if after == before {
		return "", errors.New("an update did not change the precondition")
	}
	if staleErr := kind.update(ctx, client, before); !isStale(staleErr) {
		return "", errors.New("an update with the old precondition did not fail with stale")
	}
	return after, nil
}

func TestPreconditionsRoundTripOnHuJSON(t *testing.T) {
	t.Parallel()
	svc := &ipamsvc.Service{Ledger: registry.NewLedger(hujsonstore.New(t.TempDir(), nil), nil)}
	err := loopback.Run(
		t.Context(),
		ipamhttp.NewHandler(svc),
		nil,
		func(ctx context.Context, c *ipamclient.Client) error {
			roundTrip(ctx, t, c)
			return nil
		},
	)
	if err != nil {
		t.Fatal(err)
	}
}

func TestPreconditionsRoundTripOnSQLite(t *testing.T) {
	t.Parallel()
	store, err := sqlitestore.Open(filepath.Join(t.TempDir(), "tsipam.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	svc := &ipamsvc.Service{Ledger: registry.NewLedger(store, nil)}
	err = loopback.Run(
		t.Context(),
		ipamhttp.NewHandler(svc),
		nil,
		func(ctx context.Context, c *ipamclient.Client) error {
			roundTrip(ctx, t, c)
			return nil
		},
	)
	if err != nil {
		t.Fatal(err)
	}
}
