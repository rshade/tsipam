package storetest

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/rshade/tsipam/internal/registry"
)

const (
	updAddress = "100.100.100.8"
	updPort    = "41641"
	updPool    = "10.0.1.0/24"
	updNested  = "10.0.0.0/16"
	updBob     = "bob"
	updAlice   = "alice"
	updTicket  = "T-1"
	updNewSvc  = "svc:new"
	updDenver  = "denver"
	updEvents  = 2
	updNowhere = "nowhere"
)

// updateLedger is a ledger over the spaces of spaceLedger with one reservation
// of every kind: site IDs 3, 4, 14, and 20, a Service address, a UDP port,
// pools in the default space and in acme's corp, and a source in acme's corp.
// Its clock is fixed.
func updateLedger(t *testing.T, store registry.Store) *registry.Ledger {
	t.Helper()
	led := spaceLedger(t, store)
	led.SetNow(func() time.Time { return time.Date(2026, time.March, 1, 12, 0, 0, 0, time.UTC) })
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, _, _, _, err := led.ReserveServiceAddress(
		ctx,
		contractTailnet,
		updAddress,
		"svc:old",
		registry.ReservationMetadata{
			Owner: updAlice, Ticket: updTicket,
		},
	)
	must(err)
	_, _, _, _, err = led.ReserveUDPPort(ctx, contractTailnet, boston, updPort, "router1")
	must(err)
	_, err = led.ReserveSubnetPool(ctx, contractTailnet, registry.PoolRequest{
		CIDR:  updPool,
		Site:  boston,
		Owner: updAlice, Ticket: updTicket,
	})
	must(err)
	_, err = led.ReserveSubnetPool(ctx, contractTailnet, registry.PoolRequest{
		Space:  acmeCorp,
		CIDR:   updPool,
		Site:   boston,
		Ticket: updTicket,
	})
	must(err)
	_, err = led.AddSource(ctx, contractTailnet, acmeCorp, use1, eastSource())
	must(err)
	return led
}

func runUpdateRules(t *testing.T, newStore NewStore) {
	t.Helper()
	for _, testCase := range []struct {
		name string
		run  func(*testing.T, registry.Store, *registry.Ledger)
	}{
		{"metadata is set and cleared", updateMetadata},
		{"reserved at", updateReservedAt},
		{"refusals", updateRefusals},
		{"repeats", updateRepeats},
		{"reassignment", updateReassignment},
		{"a mapped site ID keeps its site", updateMapped},
		{"a pool keeps its site and ticket", updatePools},
		{"tenants and spaces keep their contents", updateContents},
		{"absent keys", updateAbsent},
		{"preconditions on updates", updatePreconditions},
		{"preconditions on removals", updateRemovals},
		{"rehearsed updates", updateRehearsal},
		{"a removed scope", updateRemovedScope},
		{"tenants and spaces", updateScopes},
	} {
		t.Run("update rules/"+testCase.name, func(t *testing.T) {
			t.Parallel()
			store := newStore(t)
			testCase.run(t, store, updateLedger(t, store))
		})
	}
	t.Run("update rules/no registry", func(t *testing.T) {
		t.Parallel()
		led := registry.NewLedger(newStore(t), nil)
		_, _, err := led.UpdateSiteID(context.Background(), contractTailnet, "1", siteOwner(updBob), "")
		if !errors.Is(err, registry.ErrNotFound) {
			t.Fatalf("UpdateSiteID error = %v, want ErrNotFound", err)
		}
	})
	t.Run("update rules/history", func(t *testing.T) {
		t.Parallel()
		updateHistory(t, newHistoryFixture(t, newStore))
	})
}

func siteOwner(owner string) registry.SiteIDChange {
	return registry.SiteIDChange{Metadata: registry.MetadataChange{Set: registry.ReservationMetadata{Owner: owner}}}
}

func clearing(fields ...registry.MetadataField) registry.MetadataChange {
	return registry.MetadataChange{Clear: fields}
}

func siteID(t *testing.T, led *registry.Ledger, id string) registry.SiteIDEntry {
	t.Helper()
	entries, err := led.ListSiteIDs(context.Background(), contractTailnet)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.ID == id {
			return entry
		}
	}
	t.Fatalf("site ID %s is not reserved", id)
	return registry.SiteIDEntry{}
}

func serviceAddress(t *testing.T, led *registry.Ledger) registry.ServiceAddressEntry {
	t.Helper()
	entries, err := led.ListServiceAddresses(context.Background(), contractTailnet)
	if err != nil || len(entries) != 1 {
		t.Fatalf("ListServiceAddresses = %v, %v; want one", entries, err)
	}
	return entries[0]
}

func pool(t *testing.T, led *registry.Ledger, space registry.SpaceRef, cidr string) registry.SubnetPoolEntry {
	t.Helper()
	entries, err := led.ListSubnetPools(context.Background(), contractTailnet, space)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.CIDR == cidr {
			return entry
		}
	}
	t.Fatalf("pool %s is not reserved in %v", cidr, space)
	return registry.SubnetPoolEntry{}
}

func wantInvalid(t *testing.T, err error, what string) {
	t.Helper()
	if _, ok := errors.AsType[*registry.InvalidInputError](err); !ok {
		t.Errorf("%s: error = %v, want invalid input", what, err)
	}
}

func wantStale(t *testing.T, err error, what string) {
	t.Helper()
	if _, ok := errors.AsType[*registry.StaleError](err); !ok {
		t.Errorf("%s: error = %v, want a stale error", what, err)
	}
}

func updateMetadata(t *testing.T, _ registry.Store, led *registry.Ledger) {
	ctx := context.Background()
	entry, changed, err := led.UpdateSiteID(ctx, contractTailnet, "4", registry.SiteIDChange{
		Metadata: registry.MetadataChange{Set: registry.ReservationMetadata{Owner: updBob, Ticket: updTicket}},
	}, "")
	if err != nil || !changed || entry.Owner != updBob || entry.Ticket != updTicket {
		t.Fatalf("UpdateSiteID = %+v, %v, %v", entry, changed, err)
	}
	if entry.Site != chicago {
		t.Errorf("site = %q, want %q kept", entry.Site, chicago)
	}
	entry, changed, err = led.UpdateSiteID(ctx, contractTailnet, "4", registry.SiteIDChange{
		Metadata: clearing(registry.FieldTicket),
	}, "")
	if err != nil || !changed || entry.Ticket != "" || entry.Owner != updBob {
		t.Fatalf("clearing the ticket = %+v, %v, %v", entry, changed, err)
	}
	if stored := siteID(t, led, "4"); stored.Ticket != "" || stored.Owner != updBob {
		t.Errorf("stored entry = %+v, want the ticket gone and the owner kept", stored)
	}
	svc, _, err := led.UpdateServiceAddress(ctx, contractTailnet, updAddress, registry.ServiceChange{
		Metadata: clearing(registry.FieldTicket),
	}, "")
	if err != nil || svc.Ticket != "" || svc.Owner != updAlice || svc.Service != "svc:old" {
		t.Fatalf("service update = %+v, %v", svc, err)
	}
}

func updateReservedAt(t *testing.T, _ registry.Store, led *registry.Ledger) {
	ctx := context.Background()
	const stamped = "2026-03-01T12:00:00Z"
	entry, _, err := led.UpdateSiteID(ctx, contractTailnet, "3", siteOwner(updBob), "")
	if err != nil || entry.ReservedAt != stamped {
		t.Fatalf("first metadata: %+v, %v; want reserved_at %s", entry, err, stamped)
	}
	entry, _, err = led.UpdateSiteID(ctx, contractTailnet, "3", registry.SiteIDChange{
		Metadata: clearing(registry.FieldOwner),
	}, "")
	if err != nil || entry.ReservedAt != stamped || entry.Owner != "" {
		t.Fatalf("clearing the owner: %+v, %v; want reserved_at kept", entry, err)
	}
	const supplied = "2025-01-02T03:04:05Z"
	entry, _, err = led.UpdateSiteID(ctx, contractTailnet, "4", registry.SiteIDChange{
		Metadata: registry.MetadataChange{Set: registry.ReservationMetadata{Owner: updBob, ReservedAt: supplied}},
	}, "")
	if err != nil || entry.ReservedAt != supplied {
		t.Fatalf("supplied reserved_at: %+v, %v", entry, err)
	}
	entry, _, err = led.UpdateSiteID(ctx, contractTailnet, "14", registry.SiteIDChange{
		Metadata: registry.MetadataChange{
			Set:   registry.ReservationMetadata{Owner: updBob},
			Clear: []registry.MetadataField{registry.FieldReservedAt},
		},
	}, "")
	if err != nil || entry.ReservedAt != "" || entry.Owner != updBob {
		t.Fatalf("clearing reserved_at while setting an owner: %+v, %v; want none stamped", entry, err)
	}
	entry, _, err = led.UpdateSiteID(ctx, contractTailnet, "3", registry.SiteIDChange{
		Metadata: registry.MetadataChange{Set: registry.ReservationMetadata{Description: "a test lab"}},
	}, "")
	if err != nil || entry.ReservedAt != stamped {
		t.Fatalf("a later update: %+v, %v; want the stored time kept", entry, err)
	}
}

func updateRefusals(t *testing.T, store registry.Store, led *registry.Ledger) {
	ctx := context.Background()
	before := tenants(t, store)
	both := registry.SiteIDChange{Metadata: registry.MetadataChange{
		Set: registry.ReservationMetadata{Owner: updBob}, Clear: []registry.MetadataField{registry.FieldOwner},
	}}
	_, _, err := led.UpdateSiteID(ctx, contractTailnet, "3", both, "")
	wantInvalid(t, err, "set and clear of one field")
	_, _, err = led.UpdateSiteID(ctx, contractTailnet, "3", registry.SiteIDChange{}, "")
	wantInvalid(t, err, "nothing to change")
	_, _, err = led.UpdateSiteID(ctx, contractTailnet, "3", registry.SiteIDChange{
		Metadata: clearing("colour"),
	}, "")
	wantInvalid(t, err, "an unknown field")
	_, _, err = led.UpdateSiteID(ctx, contractTailnet, "3", registry.SiteIDChange{
		Metadata: registry.MetadataChange{Set: registry.ReservationMetadata{ReservedAt: "yesterday"}},
	}, "")
	wantInvalid(t, err, "a malformed reserved_at")
	_, _, err = led.UpdateTenant(ctx, contractTailnet, registry.DefaultTenant, clearing(registry.FieldOwner), "")
	wantInvalid(t, err, "the default tenant")
	_, _, err = led.UpdateSpace(ctx, contractTailnet, registry.SpaceRef{}, clearing(registry.FieldOwner), "")
	wantInvalid(t, err, "the tailnet space")
	if entry := siteID(t, led, "3"); !reflect.DeepEqual(entry.ReservationMetadata, registry.ReservationMetadata{}) {
		t.Errorf("a refused update changed site ID 3: %+v", entry)
	}
	if !reflect.DeepEqual(before, tenants(t, store)) {
		t.Error("a refused update changed the tenants")
	}
}

func updateRepeats(t *testing.T, _ registry.Store, led *registry.Ledger) {
	ctx := context.Background()
	for range 2 {
		_, _, err := led.UpdateServiceAddress(ctx, contractTailnet, updAddress, registry.ServiceChange{
			NewService: updNewSvc,
		}, "")
		if err != nil {
			t.Fatal(err)
		}
	}
	_, changed, err := led.UpdateServiceAddress(ctx, contractTailnet, updAddress, registry.ServiceChange{
		NewService: updNewSvc,
	}, "")
	if err != nil || changed {
		t.Errorf("a repeat: changed = %v, %v; want false", changed, err)
	}
	_, changed, err = led.UpdateSiteID(ctx, contractTailnet, "3", registry.SiteIDChange{NewSite: boston}, "")
	if err != nil || changed {
		t.Errorf("the same site: changed = %v, %v; want false", changed, err)
	}
	_, changed, err = led.UpdateUDPPort(ctx, contractTailnet, boston, updPort, "router1", "")
	if err != nil || changed {
		t.Errorf("the same device: changed = %v, %v; want false", changed, err)
	}
	same := registry.PoolChange{Metadata: registry.MetadataChange{Set: registry.ReservationMetadata{Owner: updAlice}}}
	result, err := led.UpdateSubnetPool(ctx, contractTailnet, registry.SpaceRef{}, updPool, same, "")
	if err != nil || result.Changed {
		t.Errorf("the same owner: changed = %v, %v; want false", result.Changed, err)
	}
	_, err = led.UpdateSubnetPool(ctx, contractTailnet, registry.SpaceRef{}, updPool, registry.PoolChange{}, "")
	wantInvalid(t, err, "a pool update that changes nothing")
	_, _, err = led.UpdateTenant(ctx, contractTailnet, acme, registry.MetadataChange{}, "")
	wantInvalid(t, err, "a tenant update that changes nothing")
	_, _, err = led.UpdateServiceAddress(ctx, contractTailnet, updAddress, registry.ServiceChange{}, "")
	wantInvalid(t, err, "a service update that changes nothing")
}

func updateReassignment(t *testing.T, _ registry.Store, led *registry.Ledger) {
	ctx := context.Background()
	entry, changed, err := led.UpdateServiceAddress(ctx, contractTailnet, updAddress, registry.ServiceChange{
		NewService: updNewSvc,
	}, "")
	if err != nil || !changed || entry.Service != updNewSvc || entry.Owner != updAlice || entry.Ticket != updTicket {
		t.Fatalf("moving the address: %+v, %v, %v; want the metadata kept", entry, changed, err)
	}
	_, _, _, _, err = led.ReserveServiceAddress(
		ctx,
		contractTailnet,
		updAddress,
		"svc:other",
		registry.ReservationMetadata{},
	)
	if _, ok := errors.AsType[*registry.ServiceAddressCollisionError](err); !ok {
		t.Errorf("reserving the moved address for another service: %v, want a collision", err)
	}
	site, changed, err := led.UpdateSiteID(ctx, contractTailnet, "4", registry.SiteIDChange{NewSite: updDenver}, "")
	if err != nil || !changed || site.Site != updDenver {
		t.Fatalf("moving site ID 4: %+v, %v, %v", site, changed, err)
	}
	port, changed, err := led.UpdateUDPPort(ctx, contractTailnet, boston, updPort, "router2", "")
	if err != nil || !changed || port.Device != "router2" || port.Site != boston {
		t.Fatalf("moving the port: %+v, %v, %v", port, changed, err)
	}
}

func updateMapped(t *testing.T, _ registry.Store, led *registry.Ledger) {
	ctx := context.Background()
	if _, _, _, err := led.MapSite(ctx, contractTailnet, acmeCorp, "3", boston); err != nil {
		t.Fatal(err)
	}
	_, _, err := led.UpdateSiteID(ctx, contractTailnet, "3", registry.SiteIDChange{NewSite: updDenver}, "")
	inUse, ok := errors.AsType[*registry.InUseError](err)
	if !ok {
		t.Fatalf("moving a mapped site ID: %v, want InUseError", err)
	}
	if got := inUse.Error(); got == "" || inUse.Action != "reassigned" {
		t.Errorf("refusal = %q (action %q), want it worded for a reassignment", got, inUse.Action)
	}
	if entry := siteID(t, led, "3"); entry.Site != boston {
		t.Errorf("a refused move left site %q", entry.Site)
	}
	entry, changed, err := led.UpdateSiteID(ctx, contractTailnet, "3", siteOwner(updBob), "")
	if err != nil || !changed || entry.Owner != updBob {
		t.Errorf("metadata of a mapped ID: %+v, %v, %v; want allowed", entry, changed, err)
	}
}

func updatePools(t *testing.T, _ registry.Store, led *registry.Ledger) {
	ctx := context.Background()
	result, err := led.UpdateSubnetPool(ctx, contractTailnet, registry.SpaceRef{}, updPool, registry.PoolChange{
		Metadata: registry.MetadataChange{
			Set: registry.ReservationMetadata{Owner: updBob},
		},
		Usage: registry.UsageExternal,
	}, "")
	if err != nil || !result.Changed || result.Owner != updBob || result.Usage != registry.UsageExternal ||
		result.Site != boston || result.Ticket != updTicket {
		t.Fatalf("UpdateSubnetPool = %+v, %v", result, err)
	}
	if other := pool(t, led, acmeCorp, updPool); other.Owner != "" || other.Usage != "" {
		t.Errorf("the pool in acme's corp changed with the default space's: %+v", other)
	}
	result, err = led.UpdateSubnetPool(ctx, contractTailnet, registry.SpaceRef{}, updPool, registry.PoolChange{
		Usage: registry.UsageRouted,
	}, "")
	if err != nil || result.Usage != "" || result.Owner != updBob {
		t.Errorf("routed usage: %+v, %v", result, err)
	}
	for name, change := range map[string]registry.PoolChange{
		"a ticket":       {Metadata: registry.MetadataChange{Set: registry.ReservationMetadata{Ticket: "T-2"}}},
		"a ticket clear": {Metadata: clearing(registry.FieldTicket)},
	} {
		_, err = led.UpdateSubnetPool(ctx, contractTailnet, registry.SpaceRef{}, updPool, change, "")
		wantInvalid(t, err, name)
	}
	if stored := pool(t, led, registry.SpaceRef{}, updPool); stored.Ticket != updTicket || stored.Site != boston {
		t.Errorf("a refused update changed the pool: %+v", stored)
	}
	_, err = led.UpdateSubnetPool(
		ctx,
		contractTailnet,
		registry.SpaceRef{},
		updPool,
		registry.PoolChange{Usage: "private"},
		"",
	)
	wantInvalid(t, err, "an unknown usage")
	_, err = led.UpdateSubnetPool(ctx, contractTailnet, registry.SpaceRef{Tenant: acme, Name: updNowhere}, updPool,
		registry.PoolChange{Usage: registry.UsageExternal}, "")
	wantInvalid(t, err, "a space that does not exist")
}

func updateContents(t *testing.T, store registry.Store, led *registry.Ledger) {
	ctx := context.Background()
	if _, _, _, err := led.MapSite(ctx, contractTailnet, acmeCorp, "3", boston); err != nil {
		t.Fatal(err)
	}
	before := tenants(t, store)
	owner := registry.MetadataChange{Set: registry.ReservationMetadata{Owner: updBob}}
	if _, changed, err := led.UpdateTenant(ctx, contractTailnet, acme, owner, ""); err != nil || !changed {
		t.Fatalf("UpdateTenant = %v, %v", changed, err)
	}
	if _, changed, err := led.UpdateSpace(ctx, contractTailnet, acmeCorp, owner, ""); err != nil || !changed {
		t.Fatalf("UpdateSpace = %v, %v", changed, err)
	}
	after := tenants(t, store)
	if after[acme].Owner != updBob || after[acme].Spaces[corp].Owner != updBob {
		t.Fatalf("metadata was not updated: %+v", after[acme])
	}
	want := before[acme]
	want.Owner = after[acme].Owner
	want.ReservedAt = after[acme].ReservedAt
	space := want.Spaces[corp]
	space.Owner, space.ReservedAt = after[acme].Spaces[corp].Owner, after[acme].Spaces[corp].ReservedAt
	want.Spaces[corp] = space
	if !reflect.DeepEqual(after[acme], want) {
		t.Errorf("an update changed more than metadata:\n got %+v\nwant %+v", after[acme], want)
	}
	if _, _, err := led.UpdateTenant(ctx, contractTailnet, acme, clearing(registry.FieldOwner), ""); err != nil {
		t.Fatal(err)
	}
	if got := tenants(t, store)[acme]; got.Owner != "" || len(got.Spaces[corp].Sites) != 1 ||
		len(got.Spaces[corp].Pools) != 1 ||
		len(got.Spaces[corp].Sources) != 1 {
		t.Errorf("clearing the owner changed the contents: %+v", got)
	}
}

func updateAbsent(t *testing.T, _ registry.Store, led *registry.Ledger) {
	ctx := context.Background()
	_, _, err := led.UpdateSiteID(ctx, contractTailnet, "99", siteOwner(updBob), "")
	wantInvalid(t, err, "an absent site ID")
	_, _, err = led.UpdateSiteID(ctx, contractTailnet, "99", siteOwner(updBob), "any")
	wantStale(t, err, "an absent site ID with a precondition")
	_, _, err = led.UpdateServiceAddress(
		ctx,
		contractTailnet,
		"100.100.100.9",
		registry.ServiceChange{NewService: "svc:x"},
		"",
	)
	wantInvalid(t, err, "an absent address")
	_, _, err = led.UpdateUDPPort(ctx, contractTailnet, boston, "40000", "router1", "")
	wantInvalid(t, err, "an absent port")
	_, err = led.UpdateSubnetPool(ctx, contractTailnet, registry.SpaceRef{}, "10.9.0.0/24", registry.PoolChange{
		Usage: registry.UsageExternal,
	}, "")
	wantInvalid(t, err, "an absent pool")
	_, _, err = led.UpdateTenant(ctx, contractTailnet, nobody, clearing(registry.FieldOwner), "")
	wantInvalid(t, err, "an absent tenant")
	_, _, err = led.UpdateSpace(ctx, contractTailnet, registry.SpaceRef{Tenant: acme, Name: updNowhere},
		clearing(registry.FieldOwner), "any")
	wantStale(t, err, "an absent space with a precondition")
	if got, listErr := led.ListSiteIDs(ctx, contractTailnet); listErr != nil || len(got) != 4 {
		t.Errorf("site IDs = %v, %v; want the four seeded", got, listErr)
	}
}

func updatePreconditions(t *testing.T, _ registry.Store, led *registry.Ledger) {
	ctx := context.Background()
	read := siteID(t, led, "3")
	fingerprint := registry.SiteIDFingerprint(
		"3",
		registry.Entry{Site: read.Site, ReservationMetadata: read.ReservationMetadata},
	)
	if _, _, err := led.UpdateSiteID(ctx, contractTailnet, "3", siteOwner(updAlice), fingerprint); err != nil {
		t.Fatalf("a matching precondition: %v", err)
	}
	_, _, err := led.UpdateSiteID(ctx, contractTailnet, "3", siteOwner(updBob), fingerprint)
	wantStale(t, err, "a changed entry")
	if got := siteID(t, led, "3"); got.Owner != updAlice {
		t.Errorf("a stale update wrote: owner %q", got.Owner)
	}
	svc := serviceAddress(t, led)
	svcPrint := registry.ServiceAddressFingerprint(svc.Address, registry.ServiceEntry{
		Service: svc.Service, ReservationMetadata: svc.ReservationMetadata,
	})
	_, _, err = led.UpdateServiceAddress(
		ctx,
		contractTailnet,
		updAddress,
		registry.ServiceChange{NewService: updNewSvc},
		svcPrint+"x",
	)
	wantStale(t, err, "a service address precondition")
	pooled := pool(t, led, registry.SpaceRef{}, updPool)
	poolPrint := registry.SubnetPoolFingerprint(registry.SpaceRef{}, updPool, registry.PoolEntry{
		Site: pooled.Site, ReservationMetadata: pooled.ReservationMetadata, Usage: pooled.Usage,
	})
	_, err = led.UpdateSubnetPool(
		ctx,
		contractTailnet,
		registry.SpaceRef{},
		updPool,
		registry.PoolChange{Usage: registry.UsageExternal},
		poolPrint,
	)
	if err != nil {
		t.Fatalf("a matching pool precondition: %v", err)
	}
	_, err = led.UpdateSubnetPool(
		ctx,
		contractTailnet,
		registry.SpaceRef{},
		updPool,
		registry.PoolChange{Usage: registry.UsageRouted},
		poolPrint,
	)
	wantStale(t, err, "a pool precondition after a change")
	_, _, err = led.UpdateUDPPort(
		ctx,
		contractTailnet,
		boston,
		updPort,
		"router2",
		registry.UDPPortFingerprint(boston, updPort, "other"),
	)
	wantStale(t, err, "a UDP port precondition")
	owner := registry.MetadataChange{Set: registry.ReservationMetadata{Owner: updBob}}
	tenantPrint := registry.TenantFingerprint(acme, registry.ReservationMetadata{})
	if _, _, err = led.UpdateTenant(ctx, contractTailnet, acme, owner, tenantPrint); err != nil {
		t.Fatalf("a matching tenant precondition: %v", err)
	}
	_, _, err = led.UpdateTenant(ctx, contractTailnet, acme, clearing(registry.FieldOwner), tenantPrint)
	wantStale(t, err, "a tenant precondition after a change")
	spacePrint := registry.SpaceFingerprint(acmeCorp, registry.ReservationMetadata{})
	if _, _, err = led.UpdateSpace(ctx, contractTailnet, acmeCorp, owner, spacePrint); err != nil {
		t.Fatalf("a matching space precondition: %v", err)
	}
	_, _, err = led.UpdateSpace(ctx, contractTailnet, acmeCorp, clearing(registry.FieldOwner), spacePrint)
	wantStale(t, err, "a space precondition after a change")
}

func updateRemovals(t *testing.T, _ registry.Store, led *registry.Ledger) {
	ctx := context.Background()
	read := siteID(t, led, "3")
	fingerprint := registry.SiteIDFingerprint(
		"3",
		registry.Entry{Site: read.Site, ReservationMetadata: read.ReservationMetadata},
	)
	if _, _, err := led.UpdateSiteID(ctx, contractTailnet, "3", siteOwner(updBob), ""); err != nil {
		t.Fatal(err)
	}
	_, _, err := led.ReleaseSiteIDMatching(ctx, contractTailnet, "3", fingerprint)
	wantStale(t, err, "releasing a changed site ID")
	if err != nil && err.Error() != "site ID 3 changed since it was read" {
		t.Errorf("a stale release says %q, want the refusal unprefixed", err)
	}
	if got := siteID(t, led, "3"); got.Site != boston {
		t.Error("a stale release removed the reservation")
	}
	read = siteID(t, led, "3")
	current := registry.SiteIDFingerprint(
		"3",
		registry.Entry{Site: read.Site, ReservationMetadata: read.ReservationMetadata},
	)
	if _, changed, releaseErr := led.ReleaseSiteIDMatching(
		ctx,
		contractTailnet,
		"3",
		current,
	); releaseErr != nil ||
		!changed {
		t.Fatalf("releasing with the current fingerprint: %v, %v", changed, releaseErr)
	}
	_, changed, err := led.ReleaseSiteIDMatching(ctx, contractTailnet, "3", current)
	if err != nil || changed {
		t.Errorf("an absent site ID with a precondition: %v, %v; want a no-op", changed, err)
	}
	staleOther := "stale"
	_, _, err = led.ReleaseServiceAddressMatching(ctx, contractTailnet, updAddress, staleOther)
	wantStale(t, err, "releasing a changed Service address")
	_, _, _, err = led.ReleaseUDPPortMatching(ctx, contractTailnet, boston, updPort, staleOther)
	wantStale(t, err, "releasing a changed UDP port")
	_, _, err = led.ReleaseSubnetPoolMatching(ctx, contractTailnet, registry.SpaceRef{}, updPool, staleOther)
	wantStale(t, err, "releasing a changed pool")
	_, _, err = led.ReleaseTenantMatching(ctx, contractTailnet, globex, staleOther)
	wantStale(t, err, "releasing a changed tenant")
	_, err = led.ReleaseSpaceMatching(ctx, contractTailnet, acmeLab, staleOther)
	wantStale(t, err, "releasing a changed space")
	if _, _, _, err = led.MapSite(ctx, contractTailnet, acmeCorp, "4", chicago); err != nil {
		t.Fatal(err)
	}
	_, _, err = led.UnmapSiteMatching(ctx, contractTailnet, acmeCorp, "4", staleOther)
	wantStale(t, err, "unmapping a changed mapping")
	_, err = led.RemoveSourceMatching(ctx, contractTailnet, acmeCorp, use1, staleOther)
	wantStale(t, err, "removing a changed source")
	mapped := registry.SiteMappingFingerprint(acmeCorp, "4", chicago)
	if _, changed, err = led.UnmapSiteMatching(ctx, contractTailnet, acmeCorp, "4", mapped); err != nil || !changed {
		t.Errorf("unmapping with the current fingerprint: %v, %v", changed, err)
	}
	source := registry.SourceFingerprint(acmeCorp, use1, eastSource())
	if changed, err = led.RemoveSourceMatching(ctx, contractTailnet, acmeCorp, use1, source); err != nil || !changed {
		t.Errorf("removing with the current fingerprint: %v, %v", changed, err)
	}
	empty := registry.TenantFingerprint(globex, registry.ReservationMetadata{})
	if _, err = led.ReleaseSpaceMatching(
		ctx,
		contractTailnet,
		globexCorp,
		registry.SpaceFingerprint(globexCorp, registry.ReservationMetadata{}),
	); err != nil {
		t.Errorf("releasing a space with its fingerprint: %v", err)
	}
	if _, changed, err = led.ReleaseTenantMatching(ctx, contractTailnet, globex, empty); err != nil || !changed {
		t.Errorf("releasing a tenant with its fingerprint: %v, %v", changed, err)
	}
}

func updateRehearsal(t *testing.T, store registry.Store, led *registry.Ledger) {
	ctx := context.Background()
	before := tenants(t, store)
	entry, changed, err := led.Rehearsal().UpdateSiteID(ctx, contractTailnet, "3", registry.SiteIDChange{
		NewSite: updDenver, Metadata: registry.MetadataChange{Set: registry.ReservationMetadata{Owner: updBob}},
	}, "")
	if err != nil || !changed || entry.Site != updDenver || entry.Owner != updBob {
		t.Fatalf("a rehearsed update: %+v, %v, %v; want the would-be entry", entry, changed, err)
	}
	if got := siteID(t, led, "3"); got.Site != boston || got.Owner != "" {
		t.Errorf("a rehearsal wrote: %+v", got)
	}
	if _, _, err = led.Rehearsal().
		UpdateTenant(ctx, contractTailnet, acme, clearing(registry.FieldOwner), ""); err == nil {
		t.Log("a rehearsed no-op update is accepted")
	}
	if !reflect.DeepEqual(before, tenants(t, store)) {
		t.Error("a rehearsal changed the tenants")
	}
}

func updateHistory(t *testing.T, f *historyFixture) {
	ctx := context.Background()
	f.now = f.now.Add(time.Hour)
	led := f.ledger
	if _, _, _, _, err := led.ReserveServiceAddress(
		ctx,
		contractTailnet,
		updAddress,
		"svc:old",
		registry.ReservationMetadata{},
	); err != nil {
		t.Fatal(err)
	}
	if _, _, err := led.UpdateServiceAddress(
		ctx,
		contractTailnet,
		updAddress,
		registry.ServiceChange{NewService: updNewSvc},
		"",
	); err != nil {
		t.Fatal(err)
	}
	if _, _, err := led.UpdateServiceAddress(
		ctx,
		contractTailnet,
		updAddress,
		registry.ServiceChange{NewService: updNewSvc},
		"",
	); err != nil {
		t.Fatal(err)
	}
	events := f.history(t, registry.HistoryFilter{Kind: registry.MapServiceAddresses})
	if len(events) != updEvents {
		t.Fatalf("events = %d, want the reserve and one update, and none for a repeat", len(events))
	}
	newest := events[0]
	if newest.Action != registry.ActionReserve || newest.Before == nil || newest.Before.Target != "svc:old" ||
		newest.After == nil || newest.After.Target != updNewSvc {
		t.Errorf("newest event = %+v, want a reserve from svc:old to svc:new", newest)
	}
}

func updateRemovedScope(t *testing.T, _ registry.Store, led *registry.Ledger) {
	ctx := context.Background()
	gone := registry.SpaceRef{Tenant: acme, Name: updNowhere}
	vanished := registry.SpaceRef{Tenant: nobody, Name: corp}
	_, err := led.UpdateSubnetPool(
		ctx,
		contractTailnet,
		gone,
		updPool,
		registry.PoolChange{Usage: registry.UsageExternal},
		"x",
	)
	wantStale(t, err, "a pool update in a removed space")
	_, err = led.UpdateSubnetPool(
		ctx,
		contractTailnet,
		gone,
		updPool,
		registry.PoolChange{Usage: registry.UsageExternal},
		"",
	)
	wantInvalid(t, err, "a pool update in a space that never existed, without a precondition")
	for name, remove := range map[string]func() (bool, error){
		"a pool": func() (bool, error) {
			_, changed, releaseErr := led.ReleaseSubnetPoolMatching(ctx, contractTailnet, gone, updPool, "x")
			return changed, releaseErr
		},
		"a mapping": func() (bool, error) {
			_, changed, unmapErr := led.UnmapSiteMatching(ctx, contractTailnet, gone, "3", "x")
			return changed, unmapErr
		},
		"a source": func() (bool, error) { return led.RemoveSourceMatching(ctx, contractTailnet, gone, use1, "x") },
		"a space in a removed tenant": func() (bool, error) {
			return led.ReleaseSpaceMatching(ctx, contractTailnet, vanished, "x")
		},
	} {
		if changed, removeErr := remove(); removeErr != nil || changed {
			t.Errorf("removing %s that is already gone: %v, %v; want a no-op", name, changed, removeErr)
		}
	}
}

func updateScopes(t *testing.T, _ registry.Store, led *registry.Ledger) {
	ctx := context.Background()
	owner := registry.MetadataChange{Set: registry.ReservationMetadata{Owner: updBob}}
	_, _, err := led.UpdateSpace(ctx, contractTailnet, registry.SpaceRef{Tenant: acme, Name: updNowhere}, owner, "")
	wantInvalid(t, err, "an absent space")
	_, _, err = led.UpdateSpace(ctx, contractTailnet, acmeCorp, registry.MetadataChange{}, "")
	wantInvalid(t, err, "a space update that changes nothing")
	for range 2 {
		if _, _, updateErr := led.UpdateTenant(ctx, contractTailnet, acme, owner, ""); updateErr != nil {
			t.Fatal(updateErr)
		}
	}
	if _, changed, updateErr := led.UpdateTenant(ctx, contractTailnet, acme, owner, ""); updateErr != nil || changed {
		t.Errorf("a repeated tenant update: changed = %v, %v; want false", changed, updateErr)
	}
	if _, changed, updateErr := led.UpdateSpace(
		ctx,
		contractTailnet,
		acmeCorp,
		owner,
		"",
	); updateErr != nil ||
		!changed {
		t.Fatalf("a space update: %v, %v", changed, updateErr)
	}
	if _, changed, updateErr := led.UpdateSpace(
		ctx,
		contractTailnet,
		acmeCorp,
		owner,
		"",
	); updateErr != nil ||
		changed {
		t.Errorf("a repeated space update: changed = %v, %v; want false", changed, updateErr)
	}
	if _, _, reserveErr := led.ReserveSpace(
		ctx,
		contractTailnet,
		defaultCorp,
		registry.ReservationMetadata{},
	); reserveErr != nil {
		t.Fatal(reserveErr)
	}
	defaultPrint := registry.SpaceFingerprint(defaultCorp, registry.ReservationMetadata{})
	if _, changed, updateErr := led.UpdateSpace(
		ctx,
		contractTailnet,
		defaultCorp,
		owner,
		defaultPrint,
	); updateErr != nil ||
		!changed {
		t.Errorf("a named space of the default tenant: %v, %v", changed, updateErr)
	}
	if _, _, _, mapErr := led.MapSite(ctx, contractTailnet, acmeCorp, "3", boston); mapErr != nil {
		t.Fatal(mapErr)
	}
	entry, changed, err := led.UpdateSiteID(ctx, contractTailnet, "3", registry.SiteIDChange{NewSite: boston}, "")
	if err != nil || changed || entry.Site != boston {
		t.Errorf("the same site for a mapped ID: %+v, %v, %v; want a no-op", entry, changed, err)
	}
}
