package ipamsvc_test

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	goa "goa.design/goa/v3/pkg"

	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/ipamsvc"
	"github.com/rshade/tsipam/internal/sources"
	"github.com/rshade/tsipam/internal/sources/collect"
)

const sourcedProd = `{"tenants": {"acme": {"addressSpaces": {"prod": {
	"sources": {"use1": {"type": "aws-vpc", "settings": {"region": "us-east-1"}}},
}}}}}`

// allocationService serves a registry with one sourced space. During each
// collection it runs during, then reports a VPC at 10.0.0.0/16 or fails.
func allocationService(
	t *testing.T, during func(context.Context, *ipamsvc.Service) error, fail error,
) *ipamsvc.Service {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "alias.ipam.hujson")
	if err := os.WriteFile(path, []byte(sourcedProd), 0o600); err != nil {
		t.Fatal(err)
	}
	svc := &ipamsvc.Service{Ledger: testLedger(dir)}
	svc.CollectSources = func(ctx context.Context, declarations []collect.Declaration) ([]collect.Result, error) {
		if during != nil {
			if err := during(ctx, svc); err != nil {
				return nil, err
			}
		}
		if fail != nil {
			return nil, fail
		}
		return []collect.Result{{Declaration: declarations[0], Observations: []sources.Observation{
			{Prefix: netip.MustParsePrefix("10.0.0.0/16"), Resource: "vpc-0a"},
		}}}, nil
	}
	return svc
}

func allocateInProd(ctx context.Context, svc *ipamsvc.Service) (*ipam.AllocateSubnetPoolResult, error) {
	return svc.AllocateSubnetPool(ctx, &ipam.AllocateSubnetPoolPayload{
		Tailnet: "alias", Tenant: new("acme"), Space: new("prod"), Pool: "10.0.0.0/8", Size: 16, Site: "east",
	})
}

func TestAllocationSkipsALiveVPC(t *testing.T) {
	t.Parallel()
	svc := allocationService(t, nil, nil)
	result, err := allocateInProd(t.Context(), svc)
	if err != nil || result.CIDR != "10.1.0.0/16" {
		t.Fatalf("allocation = %+v, %v; want 10.1.0.0/16", result, err)
	}
}

func TestAllocationHoldsNoLockWhileReadingSources(t *testing.T) {
	t.Parallel()
	wrote := make(chan error, 1)
	svc := allocationService(t, func(ctx context.Context, svc *ipamsvc.Service) error {
		go func() {
			_, err := svc.ReserveTenant(ctx, &ipam.ReserveTenantPayload{Tailnet: "alias", Name: "globex"})
			wrote <- err
		}()
		select {
		case err := <-wrote:
			return err
		case <-time.After(5 * time.Second):
			return errors.New("a write during the source read waited for the registry lock")
		}
	}, nil)
	if _, err := allocateInProd(t.Context(), svc); err != nil {
		t.Fatal(err)
	}
}

func TestAllocationRefusesWhenSourcesChangeOrFail(t *testing.T) {
	t.Parallel()
	addSource := func(ctx context.Context, svc *ipamsvc.Service) error {
		_, err := svc.AddSource(ctx, &ipam.AddSourcePayload{
			Tailnet: "alias", Tenant: new("acme"), Space: "prod", Name: "usw2", Type: "aws-vpc",
			Settings: map[string]string{"region": "us-west-2"},
		})
		return err
	}
	denied := &collect.Error{
		Tenant: "acme", Space: "prod", Name: "use1", Type: "aws-vpc",
		Err: sources.NewCollectionError(sources.ReasonDenied, "DescribeVpcs", errors.New("denied")),
	}
	removeSource := func(ctx context.Context, svc *ipamsvc.Service) error {
		_, err := svc.RemoveSource(ctx, &ipam.RemoveSourcePayload{
			Tailnet: "alias", Tenant: new("acme"), Space: "prod", Name: "use1",
		})
		return err
	}
	for name, check := range map[string]struct {
		during func(context.Context, *ipamsvc.Service) error
		fail   error
	}{
		"a declaration changed":     {during: addSource},
		"the last source went away": {during: removeSource},
		"a source failed":           {fail: denied},
	} {
		svc := allocationService(t, check.during, check.fail)
		_, err := allocateInProd(t.Context(), svc)
		if named, ok := errors.AsType[*goa.ServiceError](err); !ok || named.Name != "source_failed" {
			t.Errorf("%s: error = %v, want source_failed", name, err)
		}
		pools, listErr := svc.ListSubnetPools(t.Context(), &ipam.ListSubnetPoolsPayload{
			Tailnet: "alias", Tenant: new("acme"), Space: new("prod"),
		})
		if listErr != nil || len(pools) != 0 {
			t.Errorf("%s: pools = %+v, %v; want none written", name, pools, listErr)
		}
	}
}
