package storetest

import (
	"context"

	"github.com/rshade/tsipam/internal/registry"
)

// ReservePool reserves a routed pool in the default space.
func ReservePool(
	ctx context.Context, led *registry.Ledger, tailnet, cidr, site string, metadata registry.ReservationMetadata,
) (string, string, registry.ReservationMetadata, bool, error) {
	result, err := led.ReserveSubnetPool(ctx, tailnet, registry.PoolRequest{
		CIDR: cidr, Site: site, ReservationMetadata: metadata,
	})
	return result.CIDR, result.Site, result.ReservationMetadata, result.Changed, err
}

// AllocatePool allocates a routed pool in the default space.
func AllocatePool(
	ctx context.Context,
	led *registry.Ledger,
	tailnet, pool string,
	size int,
	site string,
	live []string,
	metadata registry.ReservationMetadata,
) (string, string, registry.ReservationMetadata, bool, error) {
	result, err := led.AllocateSubnetPool(ctx, tailnet, registry.AllocationRequest{
		Pool: pool, Size: size, Site: site, LiveTaken: live, LiveRead: true, ReservationMetadata: metadata,
	})
	return result.CIDR, result.Site, result.ReservationMetadata, result.Changed, err
}
