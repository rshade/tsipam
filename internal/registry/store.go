package registry

import (
	"context"
	"time"
)

// MapKind names one registry map. Backends use it for TxOptions.Require.
// The zero value is not a map.
type MapKind int

const (
	// MapSiteIDs is the 4via6 site-ID map.
	MapSiteIDs MapKind = iota + 1
	// MapSubnetPools is the subnet-CIDR pool map of the default space.
	MapSubnetPools
	// MapServiceAddresses is the per-service IPv4 address map.
	MapServiceAddresses
	// MapUDPPorts is the per-site UDP listen-port map.
	MapUDPPorts
	// MapTenants is every tenant, with its spaces, mappings, and pools.
	MapTenants
	// MapAddressSpaces is the event kind of an address space. It validates as
	// part of MapTenants.
	MapAddressSpaces
	// MapSiteMappings is the event kind of a space's site mapping. It validates
	// as part of MapTenants.
	MapSiteMappings
	// MapSources is the event kind of a space's live-source declaration. It
	// validates as part of MapTenants.
	MapSources
)

// TxOptions controls one View or Update.
type TxOptions struct {
	// CreateIfMissing, for Update only, creates an empty registry before fn
	// runs. View ignores it.
	CreateIfMissing bool
	// Require lists maps that must validate before fn runs. A map the
	// operation does not need never blocks it.
	Require []MapKind
	// DryRun, for Update only, rehearses without committing (rule 9). View
	// ignores it.
	DryRun bool
	// Action names the operation, for Update only. A backend that records
	// audit events stores it; others ignore it.
	Action Action
	// Now is the clock for audit events. It is a function because the event
	// time must be read after the backend holds its serialization, not when
	// the caller started waiting for it. nil means [time.Now].
	Now func() time.Time
}

// Counts is the diagnostic size of each map, including maps that only partly
// decoded. It is not a validity signal.
type Counts struct {
	SiteIDs          int
	SubnetPools      int
	ServiceAddresses int
	UDPPorts         int
}

// Allocations is a validated snapshot of the maps plan and check compare.
// It carries no file bookkeeping.
type Allocations struct {
	SiteIDs          map[string]Entry
	SubnetPools      map[string]PoolEntry
	ServiceAddresses map[string]ServiceEntry
	Tenants          map[string]TenantEntry
}

// Store is the backend-agnostic registry storage seam.
//
// Every backend meets these rules:
//
//  1. Not found. View and Update without CreateIfMissing on an absent
//     registry return an error matching [errors.Is](err, ErrNotFound).
//  2. Serialization. Update calls for the same tailnet do not interleave.
//     Their read-decide-write spans are mutually exclusive.
//  3. Atomicity. If fn returns an error, no mutation made by that fn is
//     persisted. CreateIfMissing may still leave an empty registry, because
//     that creation happens before fn.
//  4. Read-your-writes. Snapshot reads inside an Update reflect earlier
//     mutations from the same transaction.
//  5. Scoped validation. Require lists the maps that must validate before
//     fn runs. Accessors for an invalid map return that map's error, never
//     a partial view. A backend whose maps cannot be invalid returns nil
//     errors.
//  6. Canonical keys in, canonical keys out. Callers pass keys already
//     normalized by this package. Backends do not see raw spellings and do
//     not apply allocation rules.
//  7. Deletes fail closed. Delete of an absent key in a valid map returns
//     (false, nil). When the backend cannot tell whether the key is present,
//     it may attempt backend-specific recovery. If that fails, it returns an
//     error rather than (false, nil).
//  8. Commit failures. A failure while making mutations durable is returned
//     as *CommitError.
//  9. Rehearsal. Update with DryRun validates and runs fn as a real Update
//     does, then discards every mutation. It persists nothing, creates
//     nothing (CreateIfMissing supplies an empty in-memory registry), does
//     not run the WithAfterSuccess hook, and need not serialize.
//  10. Tenant isolation. An invalid tenant fails Tenant and SubnetPools for
//     that tenant only, and a Require of MapTenants. Tenants fails only when
//     the tenants cannot be told apart. A site ID mapped twice makes every
//     tenant that maps it invalid.
//  11. Containment. A put inside an absent tenant or space is an error, except
//     that PutAddressSpace adds DefaultTenant when it is absent. Deleting a
//     tenant that has spaces, or a space that has pools, mappings, or sources,
//     is an error. PutSiteMapping is an error when another space maps the ID.
//     PutSource in the default space is an error.
//
// A backend that also implements HistoryReader records one event per Put or
// effective Delete, in the same transaction as the mutation. Callers therefore
// Put only a changed value.
//
// After fn succeeds and the commit is durable, and before the backend
// releases serialization, Update calls the hook registered with
// WithAfterSuccess. That keeps ledger diagnostic events after the write and
// inside the lock.
type Store interface {
	View(ctx context.Context, tailnet string, opts TxOptions, fn func(Snapshot) error) error
	Update(ctx context.Context, tailnet string, opts TxOptions, fn func(Tx) error) error
}

// Snapshot is a read-only view of one tailnet registry.
type Snapshot interface {
	SiteIDs() (map[string]Entry, error)
	// SubnetPools returns the pools of a space, none when it is absent.
	SubnetPools(space SpaceRef) (map[string]PoolEntry, error)
	ServiceAddresses() (map[string]ServiceEntry, error)
	UDPPorts() (map[string]map[string]string, error)
	// Tenants returns the stored tenant names in order.
	Tenants() ([]string, error)
	// Tenant returns a stored tenant, and whether it is present.
	Tenant(name string) (TenantEntry, bool, error)
	Counts() Counts
}

// Tx is a Snapshot that can mutate the registry inside Update.
type Tx interface {
	Snapshot
	PutSiteID(id string, entry Entry) error
	DeleteSiteID(id string) (bool, error)
	PutSubnetPool(space SpaceRef, cidr string, entry PoolEntry) error
	DeleteSubnetPool(space SpaceRef, cidr string) (bool, error)
	PutServiceAddress(address string, entry ServiceEntry) error
	DeleteServiceAddress(address string) (bool, error)
	PutUDPPort(site, port, device string) error
	DeleteUDPPort(site, port string) (bool, error)
	PutTenant(name string, metadata ReservationMetadata) error
	DeleteTenant(name string) (bool, error)
	PutAddressSpace(space SpaceRef, metadata ReservationMetadata) error
	DeleteAddressSpace(space SpaceRef) (bool, error)
	PutSiteMapping(space SpaceRef, id, site string) error
	DeleteSiteMapping(space SpaceRef, id string) (bool, error)
	PutSource(space SpaceRef, name string, entry SourceEntry) error
	DeleteSource(space SpaceRef, name string) (bool, error)
}

type afterSuccessKey struct{}

// WithAfterSuccess registers fn to run after a successful Update commit and
// before the backend releases serialization. A nil fn clears nothing; the
// latest registration wins.
func WithAfterSuccess(ctx context.Context, fn func()) context.Context {
	return context.WithValue(ctx, afterSuccessKey{}, fn)
}

// RunAfterSuccess runs the hook registered with WithAfterSuccess.
// Store implementations call it after a durable successful Update.
func RunAfterSuccess(ctx context.Context) {
	fn, _ := ctx.Value(afterSuccessKey{}).(func())
	if fn != nil {
		fn()
	}
}
