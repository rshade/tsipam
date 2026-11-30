package ipamsvc

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"

	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/sources"
	"github.com/rshade/tsipam/internal/sources/collect"
)

var errNoSourceCollector = errors.New("source collector is not configured")

// ListSources implements ipam.Service.
func (s *Service) ListSources(ctx context.Context, p *ipam.ListSourcesPayload) ([]*ipam.SourceRecord, error) {
	tenant := stringOrEmpty(p.Tenant)
	if p.Space != nil && tenant == "" {
		tenant = registry.DefaultTenant
	}
	listings, err := s.Ledger.ListSources(ctx, p.Tailnet, tenant, stringOrEmpty(p.Space))
	if err != nil {
		return nil, translateSpaceError(err)
	}
	out := make([]*ipam.SourceRecord, len(listings))
	for i, listing := range listings {
		out[i] = sourceRecord(listing.Space, listing.Name, listing.Entry)
	}
	return out, nil
}

// AddSource implements ipam.Service.
func (s *Service) AddSource(ctx context.Context, p *ipam.AddSourcePayload) (*ipam.AddSourceResult, error) {
	space, err := spaceRef(p.Tenant, &p.Space)
	if err != nil {
		return nil, err
	}
	entry := registry.SourceEntry{Type: p.Type, Settings: maps.Clone(p.Settings)}
	changed, err := s.ledger(p.DryRun).AddSource(ctx, p.Tailnet, space, p.Name, entry)
	if err != nil {
		return nil, translateSpaceError(err)
	}
	return &ipam.AddSourceResult{Source: sourceRecord(space, p.Name, entry), Changed: changed}, nil
}

// RemoveSource implements ipam.Service.
func (s *Service) RemoveSource(ctx context.Context, p *ipam.RemoveSourcePayload) (*ipam.RemoveSourceResult, error) {
	space, err := spaceRef(p.Tenant, &p.Space)
	if err != nil {
		return nil, err
	}
	changed, err := s.ledger(p.DryRun).RemoveSource(ctx, p.Tailnet, space, p.Name)
	if err != nil {
		return nil, translateSpaceError(err)
	}
	return &ipam.RemoveSourceResult{Tenant: tenantPtr(space), Space: space.Name, Name: p.Name, Changed: changed}, nil
}

// ListSpaceObservations implements ipam.Service.
func (s *Service) ListSpaceObservations(
	ctx context.Context, p *ipam.ListSpaceObservationsPayload,
) ([]*ipam.SpaceObservation, error) {
	space, err := spaceRef(p.Tenant, &p.Space)
	if err != nil {
		return nil, err
	}
	if space.IsDefault() {
		return []*ipam.SpaceObservation{}, nil
	}
	listings, err := s.Ledger.ListSources(ctx, p.Tailnet, space.Tenant, space.Name)
	if err != nil {
		return nil, translateSpaceError(err)
	}
	results, err := s.collectSources(ctx, listings)
	if err != nil {
		return nil, err
	}
	out := []*ipam.SpaceObservation{}
	for _, result := range results {
		for _, observation := range result.Observations {
			out = append(out, &ipam.SpaceObservation{
				Source: result.Name, Prefix: observation.Prefix.String(), Resource: observation.Resource,
			})
		}
	}
	slices.SortFunc(out, func(a, b *ipam.SpaceObservation) int {
		return cmp.Or(
			cmp.Compare(a.Prefix, b.Prefix), cmp.Compare(a.Source, b.Source), cmp.Compare(a.Resource, b.Resource),
		)
	})
	return out, nil
}

// collectSources reads the declared sources, translating a failure into the
// goa error the CLI tells apart.
func (s *Service) collectSources(ctx context.Context, listings []registry.SourceListing) ([]collect.Result, error) {
	if len(listings) == 0 {
		return nil, nil
	}
	if s.CollectSources == nil {
		return nil, ipam.MakeSourceFailed(errNoSourceCollector)
	}
	declarations := make([]collect.Declaration, len(listings))
	for i, listing := range listings {
		declarations[i] = collect.Declaration{
			Tenant: listing.Space.Tenant, Space: listing.Space.Name, Name: listing.Name,
			Type: listing.Entry.Type, Settings: sources.Settings(listing.Entry.Settings),
		}
	}
	results, err := s.CollectSources(ctx, declarations)
	if err != nil {
		return nil, sourceFailure(err)
	}
	return results, nil
}

func sourceFailure(err error) error {
	if failure, ok := errors.AsType[*sources.CollectionError](err); ok && failure.Reason == sources.ReasonCredentials {
		return ipam.MakeSourceCredentials(err)
	}
	return ipam.MakeSourceFailed(err)
}

func sourceRecord(space registry.SpaceRef, name string, entry registry.SourceEntry) *ipam.SourceRecord {
	settings := maps.Clone(entry.Settings)
	if settings == nil {
		settings = map[string]string{}
	}
	return &ipam.SourceRecord{
		Tenant: tenantPtr(space), Space: space.Name, Name: name, Type: entry.Type, Settings: settings,
	}
}
