package webui

import (
	"context"
	"errors"
	"net/netip"
	"time"

	ipam "github.com/rshade/tsipam/gen/ipam"
)

// API is the read side of the ipam service. Both ipam.Service and the
// generated *ipam.Client satisfy it. A server passes a client over the
// authorized endpoints, so a page shows a caller exactly what the API would.
type API interface {
	ListTenants(ctx context.Context, p *ipam.ListTenantsPayload) ([]*ipam.TenantRecord, error)
	ListSpaces(ctx context.Context, p *ipam.ListSpacesPayload) ([]*ipam.SpaceRecord, error)
	ListSubnetPools(ctx context.Context, p *ipam.ListSubnetPoolsPayload) ([]*ipam.SubnetPoolReservation, error)
	ListSiteIds(
		ctx context.Context,
		p *ipam.ListSiteIdsPayload,
	) ([]*ipam.SiteIDReservation, error)
	ListServiceAddresses(
		ctx context.Context, p *ipam.ListServiceAddressesPayload,
	) ([]*ipam.ServiceAddressReservation, error)
	ListUDPPorts(ctx context.Context, p *ipam.ListUDPPortsPayload) ([]*ipam.UDPPortReservation, error)
	ListHistory(ctx context.Context, p *ipam.ListHistoryPayload) ([]*ipam.RegistryEvent, error)
}

// DriftSource returns the latest scheduled comparison of a registry tailnet,
// under the same authorization as the drift API method.
type DriftSource interface {
	LatestDrift(ctx context.Context, tailnet string) (Drift, error)
}

// Drift is what the scheduler holds for one registry tailnet.
type Drift struct {
	// Configured is false when the tailnet is not a drift target.
	Configured bool
	// Report is the latest complete comparison; nil before the first one.
	Report *ipam.ComparisonReport
	// Routes are the live routes Report was compared with.
	Routes []netip.Prefix
	// LastRun is the latest run, complete or not; nil before the first one.
	LastRun *Run
	// LastSuccess is when the run behind Report completed.
	LastSuccess time.Time
}

// Run is one scheduled comparison.
type Run struct {
	StartedAt   time.Time
	CompletedAt time.Time
	// Err is the failure message; empty for a run that succeeded.
	Err string
}

const (
	errorForbidden   = "forbidden"
	errorUnsupported = "unsupported"
)

// errorName returns the goa error name of err, or "" for any other error.
func errorName(err error) string {
	named, ok := errors.AsType[interface {
		error
		GoaErrorName() string
	}](err)
	if !ok {
		return ""
	}
	return named.GoaErrorName()
}

// errNoAccess is every refusal of a page, including for a registry that does
// not exist, so the two cannot be told apart.
var errNoAccess = errors.New("no access")

func isForbidden(err error) bool {
	return errorName(err) == errorForbidden
}
