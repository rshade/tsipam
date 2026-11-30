// Package usage computes how full the pools of one address space are. It holds
// no state and reads none. Pools of different spaces may overlap, so callers
// pass one space at a time.
package usage

import (
	"cmp"
	"math"
	"math/big"
	"net/netip"
	"slices"

	"github.com/rshade/tsacl/pkg/ipcalc"

	"github.com/rshade/tsipam/internal/addrplan"
)

// Root is a reserved pool that no other reservation contains, with the
// reservations inside it in address order.
type Root struct {
	Prefix netip.Prefix
	Nested []netip.Prefix
}

// Roots groups the pools of one space under their root pools, in address order.
func Roots(pools []netip.Prefix) []Root {
	ordered := make([]netip.Prefix, len(pools))
	for i, pool := range pools {
		ordered[i] = addrplan.Normalize(pool)
	}
	slices.SortFunc(ordered, func(a, b netip.Prefix) int {
		return cmp.Or(a.Addr().Compare(b.Addr()), cmp.Compare(a.Bits(), b.Bits()))
	})
	var roots []Root
	for _, pool := range ordered {
		if last := len(roots) - 1; last >= 0 && contains(roots[last].Prefix, pool) {
			roots[last].Nested = append(roots[last].Nested, pool)
			continue
		}
		roots = append(roots, Root{Prefix: pool})
	}
	return roots
}

// Utilization is the fraction of the root's addresses that the reservations
// inside it cover.
func (r Root) Utilization() float64 {
	covered := 0.0
	for _, prefix := range ipcalc.Aggregate(r.Nested) {
		covered += math.Exp2(float64(r.Prefix.Bits() - prefix.Bits()))
	}
	return covered
}

// FreeBlocks counts the aligned blocks of the given prefix length in pool that
// overlap nothing in taken. ok is false when the pool is smaller than a block or
// its family has no such length. It is a float64 because an IPv6 pool can hold
// more blocks than an int64 can count; the count is exact until that last
// conversion, so a nearly full huge pool does not lose its few free blocks.
func FreeBlocks(pool netip.Prefix, size int, taken []netip.Prefix) (float64, bool) {
	pool = addrplan.Normalize(pool)
	if size < pool.Bits() || size > pool.Addr().BitLen() {
		return 0, false
	}
	free := blocks(size - pool.Bits())
	partial := make(map[netip.Prefix]bool)
	for _, prefix := range aggregate(taken) {
		switch {
		case !prefix.Overlaps(pool):
		case prefix.Bits() <= pool.Bits():
			return 0, true
		case prefix.Bits() <= size:
			free.Sub(free, blocks(size-prefix.Bits()))
		default:
			partial[netip.PrefixFrom(prefix.Addr(), size).Masked()] = true
		}
	}
	free.Sub(free, big.NewInt(int64(len(partial))))
	count, _ := new(big.Float).SetInt(free).Float64()
	return count, true
}

// blocks is 2^bits, the number of blocks a prefix holds bits below its length.
func blocks(bits int) *big.Int {
	return new(big.Int).Lsh(big.NewInt(1), uint(bits))
}

// aggregate returns disjoint prefixes, so no address is counted twice.
func aggregate(prefixes []netip.Prefix) []netip.Prefix {
	normalized := make([]netip.Prefix, len(prefixes))
	for i, prefix := range prefixes {
		normalized[i] = addrplan.Normalize(prefix)
	}
	return ipcalc.Aggregate(normalized)
}

func contains(outer, inner netip.Prefix) bool {
	return outer.Bits() <= inner.Bits() && outer.Contains(inner.Addr())
}
