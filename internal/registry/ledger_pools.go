package registry

import (
	"context"
	"fmt"
	"maps"
	"net/netip"

	"github.com/rshade/tsacl/pkg/ipcalc"

	"github.com/rshade/tsipam/internal/addrplan"
)

// PoolRequest describes a subnet-pool reservation. An empty Usage keeps the
// stored one, or is routed for a new pool.
type PoolRequest struct {
	ReservationMetadata

	Space SpaceRef
	CIDR  string
	Site  string
	Usage string
}

// AllocationRequest describes a next-free allocation from Pool.
type AllocationRequest struct {
	ReservationMetadata

	Space SpaceRef
	Pool  string
	Size  int
	Site  string
	Usage string
	// LiveTaken are the routes live devices advertise.
	LiveTaken []string
	// LiveRead reports that LiveTaken is a complete live read. An empty
	// LiveTaken alone cannot tell "no routes" from "not read".
	LiveRead bool
	// SourcesRead is what the caller read for a space that declares sources,
	// outside the registry lock. nil for a space that declares none.
	SourcesRead *SourcesRead
}

// SourcesRead is a space's source declarations and site mapping as they were
// when its sources were collected, and the prefixes those sources reported.
// An allocation refuses with SourcesChangedError when either has changed.
type SourcesRead struct {
	Sources map[string]SourceEntry
	Sites   map[string]string
	Taken   []netip.Prefix
}

// PoolResult is the reservation a mutation left, and whether it changed.
type PoolResult struct {
	SubnetPoolEntry

	Changed bool
}

// ReserveSubnetPool reserves a CIDR for a site. In the default space it creates
// the registry when needed.
func (l *Ledger) ReserveSubnetPool(ctx context.Context, tailnet string, request PoolRequest) (PoolResult, error) {
	cidr, err := NormalizeSubnetCIDR(request.CIDR)
	if err != nil {
		return PoolResult{}, err
	}
	site, usage, metadata, err := normalizePoolFields(request.Site, request.Usage, request.ReservationMetadata)
	if err != nil {
		return PoolResult{}, err
	}

	var (
		result PoolResult
		event  string
	)
	err = l.store.Update(l.after(ctx, &event), tailnet, l.poolOptions(request.Space, ActionReserve), func(tx Tx) error {
		space, readErr := readPools(tx, request.Space)
		if readErr != nil {
			return readErr
		}
		existing, exists := space.Pools[cidr]
		if conflictErr := checkSubnetPoolConflict(existing, exists, space.Pools, cidr, site); conflictErr != nil {
			return conflictErr
		}
		newEntry, unchanged := resolvePoolEntry(existing, exists, site, usage, metadata, l.now)
		result = PoolResult{SubnetPoolEntry: space.entry(cidr, newEntry), Changed: !unchanged}
		if unchanged {
			event = "subnet-pool reservation already present"
			return nil
		}
		if putErr := tx.PutSubnetPool(request.Space, cidr, newEntry); putErr != nil {
			return fmt.Errorf("reserving subnet CIDR %s: %w", cidr, putErr)
		}
		event = "subnet-pool reservation written"
		return nil
	})
	if err = wrapCommit(err, "reserving subnet CIDR %s: %w", cidr); err != nil {
		return PoolResult{}, err
	}
	return result, nil
}

// AllocateSubnetPool reserves the first free child of a pool for a site. In a
// space that maps a site ID it needs a live read.
func (l *Ledger) AllocateSubnetPool(
	ctx context.Context, tailnet string, request AllocationRequest,
) (PoolResult, error) {
	pool, err := NormalizeAllocationPool(request.Pool, request.Size)
	if err != nil {
		return PoolResult{}, err
	}
	live, err := parseLiveTaken(request.LiveTaken)
	if err != nil {
		return PoolResult{}, err
	}
	site, usage, metadata, err := normalizePoolFields(request.Site, request.Usage, request.ReservationMetadata)
	if err != nil {
		return PoolResult{}, err
	}

	var (
		cidr   string
		result PoolResult
		event  string
	)
	err = l.store.Update(
		l.after(ctx, &event),
		tailnet,
		l.poolOptions(request.Space, ActionAllocate),
		func(tx Tx) error {
			space, readErr := readPools(tx, request.Space)
			if readErr != nil {
				return readErr
			}
			liveTaken, readErr := space.liveTaken(live, request.LiveRead)
			if readErr != nil {
				return readErr
			}
			if liveTaken, readErr = space.sourceTaken(liveTaken, request.SourcesRead); readErr != nil {
				return readErr
			}
			if replay, ok := findTicketReplay(space.Pools, pool, site, metadata.Ticket); ok {
				cidr = replay.CIDR
				result = PoolResult{SubnetPoolEntry: space.entry(cidr, space.Pools[cidr])}
				event = "subnet-pool allocation replayed by ticket"
				return nil
			}
			taken, readErr := appendReserved(liveTaken, space.Pools)
			if readErr != nil {
				return readErr
			}
			block, ok := ipcalc.NextFree(pool, request.Size, taken)
			if !ok {
				return &SubnetPoolExhaustedError{Pool: pool.String(), Size: request.Size}
			}
			cidr = block.String()
			newEntry, _ := resolvePoolEntry(PoolEntry{}, false, site, usage, metadata, l.now)
			if putErr := tx.PutSubnetPool(request.Space, cidr, newEntry); putErr != nil {
				return fmt.Errorf("allocating subnet CIDR %s: %w", cidr, putErr)
			}
			result = PoolResult{SubnetPoolEntry: space.entry(cidr, newEntry), Changed: true}
			event = "subnet-pool allocation written"
			return nil
		},
	)
	if err = wrapCommit(err, "allocating subnet CIDR %s: %w", cidr); err != nil {
		return PoolResult{}, err
	}
	return result, nil
}

// ReleaseSubnetPool removes cidr. An absent reservation is a no-op.
func (l *Ledger) ReleaseSubnetPool(
	ctx context.Context, tailnet string, space SpaceRef, cidr string,
) (string, bool, error) {
	return l.ReleaseSubnetPoolMatching(ctx, tailnet, space, cidr, "")
}

// ReleaseSubnetPoolMatching is ReleaseSubnetPool that refuses, with a
// StaleError, a stored pool whose fingerprint is not ifMatch.
func (l *Ledger) ReleaseSubnetPoolMatching(
	ctx context.Context, tailnet string, space SpaceRef, cidr, ifMatch string,
) (string, bool, error) {
	cidr, err := NormalizeSubnetCIDR(cidr)
	if err != nil {
		return "", false, err
	}
	changed, err := l.release(ctx, tailnet, "releasing subnet CIDR "+cidr, "subnet-pool", func(tx Tx) (bool, error) {
		if gone, goneErr := scopeGone(tx, space, ifMatch); gone || goneErr != nil {
			return false, goneErr
		}
		if knownErr := knownSpace(tx, space); knownErr != nil {
			return false, knownErr
		}
		if matchErr := matchPool(tx, space, cidr, ifMatch); matchErr != nil {
			return false, matchErr
		}
		return tx.DeleteSubnetPool(space, cidr)
	})
	if err != nil {
		return "", false, err
	}
	return cidr, changed, nil
}

// ListSubnetPools returns the reservations of one space sorted by network
// address.
func (l *Ledger) ListSubnetPools(ctx context.Context, tailnet string, space SpaceRef) ([]SubnetPoolEntry, error) {
	var entries []SubnetPoolEntry
	err := l.store.View(ctx, tailnet, TxOptions{Require: poolMaps(space)}, func(snap Snapshot) error {
		read, readErr := readPools(snap, space)
		if readErr != nil {
			return readErr
		}
		l.logLoaded(snap, false)
		entries = sortedSubnetPoolEntries(read.Pools)
		for index, entry := range entries {
			entries[index] = read.entry(entry.CIDR, read.Pools[entry.CIDR])
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

// poolOptions creates a missing registry for the default space only: a named
// space cannot exist in one, and a mistyped name must create nothing.
func (l *Ledger) poolOptions(space SpaceRef, action Action) TxOptions {
	return TxOptions{
		CreateIfMissing: space.IsDefault(),
		Require:         poolMaps(space),
		Action:          action,
		Now:             l.now,
	}
}

func poolMaps(space SpaceRef) []MapKind {
	if space.IsDefault() {
		return []MapKind{MapSubnetPools}
	}
	return nil
}

// spacePools is what the pool rules need to know about one space.
type spacePools struct {
	SpaceEntry

	ref SpaceRef
}

// readPools reads a known space. The default space maps no site ID.
func readPools(snap Snapshot, ref SpaceRef) (spacePools, error) {
	if err := knownSpace(snap, ref); err != nil {
		return spacePools{}, err
	}
	read := spacePools{ref: ref}
	if !ref.IsDefault() {
		tenant, _, err := snap.Tenant(ref.Tenant)
		read.SpaceEntry = tenant.Spaces[ref.Name]
		return read, err
	}
	var err error
	read.Pools, err = snap.SubnetPools(ref)
	return read, err
}

func (s spacePools) entry(cidr string, entry PoolEntry) SubnetPoolEntry {
	out := SubnetPoolEntry{
		Space: s.ref, CIDR: cidr, Site: entry.Site, Usage: entry.Usage, ReservationMetadata: entry.ReservationMetadata,
	}
	if prefix, err := netip.ParsePrefix(cidr); err == nil {
		out.Mappings = addrplan.PoolMappings(s.Sites, entry.Site, prefix)
	}
	return out
}

// liveTaken returns the live prefixes that occupy the space: every route in the
// default space, the decoded via routes of a mapped one, and none otherwise.
func (s spacePools) liveTaken(routes []netip.Prefix, read bool) ([]netip.Prefix, error) {
	if s.ref.IsDefault() {
		return routes, nil
	}
	if len(s.Sites) == 0 {
		return nil, nil
	}
	if !read {
		return nil, invalidInput(fmt.Errorf(
			"space %q maps a site ID, so allocating in it needs a live read of device routes", s.ref.Name,
		))
	}
	return addrplan.Taken(s.Sites, routes), nil
}

// sourceTaken adds what a space's sources reported, after checking that the
// declarations and mapping they were read under still hold.
// A read is checked even when the space now declares none, because removing its
// last source mid-read would otherwise drop what that source reported.
func (s spacePools) sourceTaken(taken []netip.Prefix, read *SourcesRead) ([]netip.Prefix, error) {
	if read == nil {
		if len(s.Sources) == 0 {
			return taken, nil
		}
		return nil, invalidInput(fmt.Errorf(
			"space %q declares sources, so allocating in it needs a read of them", s.ref.Name,
		))
	}
	if !maps.EqualFunc(s.Sources, read.Sources, SourceEntry.Equal) || !maps.Equal(s.Sites, read.Sites) {
		return nil, &SourcesChangedError{Space: s.ref}
	}
	for _, prefix := range read.Taken {
		taken = AppendTaken(taken, prefix)
	}
	return taken, nil
}

func appendReserved(taken []netip.Prefix, pools map[string]PoolEntry) ([]netip.Prefix, error) {
	for reserved := range pools {
		prefix, err := netip.ParsePrefix(reserved)
		if err != nil {
			return nil, fmt.Errorf("stored subnet CIDR %s: %w", reserved, err)
		}
		taken = AppendTaken(taken, prefix)
	}
	return taken, nil
}

func normalizePoolFields(
	site, usage string, metadata ReservationMetadata,
) (string, string, ReservationMetadata, error) {
	site, err := NormalizeSiteName(site)
	if err != nil {
		return "", "", ReservationMetadata{}, err
	}
	usage, err = NormalizeUsage(usage)
	if err != nil {
		return "", "", ReservationMetadata{}, err
	}
	metadata, err = normalizeMetadata(metadata)
	return site, usage, metadata, err
}
