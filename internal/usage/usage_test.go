package usage_test

import (
	"math"
	"net/netip"
	"reflect"
	"testing"

	"github.com/rshade/tsacl/pkg/ipcalc"

	"github.com/rshade/tsipam/internal/usage"
)

func prefixes(texts ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(texts))
	for i, text := range texts {
		out[i] = netip.MustParsePrefix(text)
	}
	return out
}

func TestRootsHoldTheReservationsInsideThem(t *testing.T) {
	t.Parallel()
	got := usage.Roots(prefixes(
		"10.20.1.0/24", "10.20.0.0/16", "10.20.1.128/25", "10.30.0.0/16", "2001:db8::/48", "2001:db8:0:1::/64",
	))
	want := []usage.Root{
		{Prefix: netip.MustParsePrefix("10.20.0.0/16"), Nested: prefixes("10.20.1.0/24", "10.20.1.128/25")},
		{Prefix: netip.MustParsePrefix("10.30.0.0/16")},
		{Prefix: netip.MustParsePrefix("2001:db8::/48"), Nested: prefixes("2001:db8:0:1::/64")},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Roots = %+v, want %+v", got, want)
	}
}

func TestRootsTreatAnIPv4MappedPoolAsIPv4(t *testing.T) {
	t.Parallel()
	got := usage.Roots(prefixes("::ffff:10.20.1.0/120", "10.20.0.0/16"))
	want := []usage.Root{{
		Prefix: netip.MustParsePrefix("10.20.0.0/16"), Nested: prefixes("10.20.1.0/24"),
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Roots = %+v, want %+v", got, want)
	}
}

func TestUtilization(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, root string
		nested     []string
		want       float64
	}{
		{"empty", "10.20.0.0/16", nil, 0},
		{"half", "10.20.0.0/16", []string{"10.20.0.0/17"}, 0.5},
		{"nested reservations count once", "10.20.0.0/16", []string{"10.20.0.0/17", "10.20.1.0/24"}, 0.5},
		{"full", "10.20.0.0/24", []string{"10.20.0.0/25", "10.20.0.128/25"}, 1},
		{"IPv6", "2001:db8::/48", []string{"2001:db8::/50"}, 0.25},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := usage.Root{Prefix: netip.MustParsePrefix(tc.root), Nested: prefixes(tc.nested...)}
			if got := root.Utilization(); got != tc.want {
				t.Errorf("Utilization = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestFreeBlocks(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, pool string
		size       int
		taken      []string
		want       float64
		ok         bool
	}{
		{"nothing taken", "10.20.0.0/22", 24, nil, 4, true},
		{"one block taken", "10.20.0.0/22", 24, []string{"10.20.1.0/24"}, 3, true},
		{"part of a block takes all of it", "10.20.0.0/22", 24, []string{"10.20.1.7/32", "10.20.1.9/32"}, 3, true},
		{"a wider reservation takes several", "10.20.0.0/22", 24, []string{"10.20.0.0/23", "10.20.0.9/32"}, 2, true},
		{"a reservation around the pool takes all", "10.20.0.0/22", 24, []string{"10.0.0.0/8"}, 0, true},
		{"elsewhere and other family", "10.20.0.0/22", 24, []string{"10.99.0.0/16", "2001:db8::/32"}, 4, true},
		{"IPv4-mapped counts as IPv4", "10.20.0.0/22", 24, []string{"::ffff:10.20.1.0/120"}, 3, true},
		{"the pool itself is one block", "10.20.0.0/24", 24, nil, 1, true},
		{"a pool smaller than the size", "10.20.0.0/26", 24, nil, 0, false},
		{"a size the family does not have", "10.20.0.0/22", 64, nil, 0, false},
		{"IPv6", "2001:db8::/48", 64, []string{"2001:db8::/64"}, math.Exp2(16) - 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := usage.FreeBlocks(netip.MustParsePrefix(tc.pool), tc.size, prefixes(tc.taken...))
			if got != tc.want || ok != tc.ok {
				t.Errorf("FreeBlocks = %v, %t, want %v, %t", got, ok, tc.want, tc.ok)
			}
		})
	}
}

// TestFreeBlocksIsExactWhenFewRemainInAHugePool covers a pool with more blocks
// than a float64 counts exactly: taking all but the first /64 of ::/0, in
// address order, must leave exactly one.
func TestFreeBlocksIsExactWhenFewRemainInAHugePool(t *testing.T) {
	t.Parallel()
	var taken []netip.Prefix
	for bits := 1; bits <= 64; bits++ {
		var raw [16]byte
		raw[(bits-1)/8] = 0x80 >> ((bits - 1) % 8)
		taken = append(taken, netip.PrefixFrom(netip.AddrFrom16(raw), bits))
	}
	got, ok := usage.FreeBlocks(netip.MustParsePrefix("::/0"), 64, taken)
	if !ok || got != 1 {
		t.Errorf("FreeBlocks = %v, %v; want 1, true", got, ok)
	}
}

func TestFreeBlocksMatchesWhatAllocationWouldFind(t *testing.T) {
	t.Parallel()
	sets := [][]string{
		nil,
		{"10.20.1.0/24"},
		{"10.20.0.0/25", "10.20.2.64/26", "10.20.3.255/32"},
		{"10.20.0.0/23", "10.20.0.128/25", "10.20.2.0/30"},
		{"10.20.0.0/22"},
	}
	pool := netip.MustParsePrefix("10.20.0.0/22")
	for _, set := range sets {
		for size := pool.Bits(); size <= 28; size++ {
			taken := prefixes(set...)
			counted, ok := usage.FreeBlocks(pool, size, taken)
			found := 0.0
			for {
				block, free := ipcalc.NextFree(pool, size, taken)
				if !free {
					break
				}
				taken = append(taken, block)
				found++
			}
			if !ok || counted != found {
				t.Errorf("FreeBlocks(/%d, %v) = %v, %t; NextFree finds %v", size, set, counted, ok, found)
			}
		}
	}
}
