package ipamsvc

import (
	"context"
	"errors"

	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/addrplan"
	"github.com/rshade/tsipam/internal/registry"
)

// ListTenants implements ipam.Service.
func (s *Service) ListTenants(ctx context.Context, p *ipam.ListTenantsPayload) ([]*ipam.TenantRecord, error) {
	tenants, err := s.Ledger.ListTenants(ctx, p.Tailnet)
	if err != nil {
		return nil, err
	}
	out := make([]*ipam.TenantRecord, len(tenants))
	for i, tenant := range tenants {
		out[i] = &ipam.TenantRecord{
			Name: tenant.Name, SpaceCount: tenant.SpaceCount,
			Owner: nonEmptyPtr(tenant.Owner), Description: nonEmptyPtr(tenant.Description),
			Ticket: nonEmptyPtr(tenant.Ticket), ReservedAt: nonEmptyPtr(tenant.ReservedAt),
		}
	}
	return out, nil
}

// ReserveTenant implements ipam.Service.
func (s *Service) ReserveTenant(ctx context.Context, p *ipam.ReserveTenantPayload) (*ipam.ReserveTenantResult, error) {
	name, metadata, changed, err := s.ledger(p.DryRun).ReserveTenant(
		ctx, p.Tailnet, p.Name, metadataFromPayload(p.Owner, p.Description, p.Ticket, p.ReservedAt),
	)
	if err != nil {
		return nil, translateSpaceError(err)
	}
	return &ipam.ReserveTenantResult{
		Name: name, Changed: changed,
		Owner: nonEmptyPtr(metadata.Owner), Description: nonEmptyPtr(metadata.Description),
		Ticket: nonEmptyPtr(metadata.Ticket), ReservedAt: nonEmptyPtr(metadata.ReservedAt),
	}, nil
}

// ReleaseTenant implements ipam.Service.
func (s *Service) ReleaseTenant(ctx context.Context, p *ipam.ReleaseTenantPayload) (*ipam.ReleaseTenantResult, error) {
	name, changed, err := s.ledger(p.DryRun).ReleaseTenantMatching(ctx, p.Tailnet, p.Name, stringOrEmpty(p.IfMatch))
	if err != nil {
		return nil, translateSpaceError(err)
	}
	return &ipam.ReleaseTenantResult{Name: name, Changed: changed}, nil
}

// ListSpaces implements ipam.Service.
func (s *Service) ListSpaces(ctx context.Context, p *ipam.ListSpacesPayload) ([]*ipam.SpaceRecord, error) {
	spaces, err := s.Ledger.ListSpaces(ctx, p.Tailnet, stringOrEmpty(p.Tenant))
	if err != nil {
		return nil, translateSpaceError(err)
	}
	out := make([]*ipam.SpaceRecord, len(spaces))
	for i, space := range spaces {
		out[i] = &ipam.SpaceRecord{
			Tenant: tenantPtr(space.Space), Name: space.Space.Name, PoolCount: space.PoolCount,
			Mappings: make([]*ipam.SpaceMapping, len(space.Mappings)),
			Owner:    nonEmptyPtr(space.Owner), Description: nonEmptyPtr(space.Description),
			Ticket: nonEmptyPtr(space.Ticket), ReservedAt: nonEmptyPtr(space.ReservedAt),
		}
		for j, mapping := range space.Mappings {
			out[i].Mappings[j] = &ipam.SpaceMapping{
				SiteID: mapping.SiteID, Site: mapping.Site, PoolCount: mapping.PoolCount,
			}
		}
	}
	return out, nil
}

// ReserveSpace implements ipam.Service.
func (s *Service) ReserveSpace(ctx context.Context, p *ipam.ReserveSpacePayload) (*ipam.ReserveSpaceResult, error) {
	space, err := spaceRef(p.Tenant, &p.Space)
	if err != nil {
		return nil, err
	}
	metadata, changed, err := s.ledger(p.DryRun).ReserveSpace(
		ctx, p.Tailnet, space, metadataFromPayload(p.Owner, p.Description, p.Ticket, p.ReservedAt),
	)
	if err != nil {
		return nil, translateSpaceError(err)
	}
	return &ipam.ReserveSpaceResult{
		Tenant: tenantPtr(space), Space: space.Name, Changed: changed,
		Owner: nonEmptyPtr(metadata.Owner), Description: nonEmptyPtr(metadata.Description),
		Ticket: nonEmptyPtr(metadata.Ticket), ReservedAt: nonEmptyPtr(metadata.ReservedAt),
	}, nil
}

// ReleaseSpace implements ipam.Service.
func (s *Service) ReleaseSpace(ctx context.Context, p *ipam.ReleaseSpacePayload) (*ipam.ReleaseSpaceResult, error) {
	space, err := spaceRef(p.Tenant, &p.Space)
	if err != nil {
		return nil, err
	}
	changed, err := s.ledger(p.DryRun).ReleaseSpaceMatching(ctx, p.Tailnet, space, stringOrEmpty(p.IfMatch))
	if err != nil {
		return nil, translateSpaceError(err)
	}
	return &ipam.ReleaseSpaceResult{Tenant: tenantPtr(space), Space: space.Name, Changed: changed}, nil
}

// MapSpace implements ipam.Service.
func (s *Service) MapSpace(ctx context.Context, p *ipam.MapSpacePayload) (*ipam.MapSpaceResult, error) {
	space, err := spaceRef(p.Tenant, &p.Space)
	if err != nil {
		return nil, err
	}
	id, site, changed, err := s.ledger(p.DryRun).MapSite(ctx, p.Tailnet, space, p.SiteID, stringOrEmpty(p.Site))
	if err != nil {
		return nil, translateSpaceError(err)
	}
	return &ipam.MapSpaceResult{
		Tenant: tenantPtr(space), Space: space.Name, SiteID: id, Site: site, Changed: changed,
	}, nil
}

// UnmapSpace implements ipam.Service.
func (s *Service) UnmapSpace(ctx context.Context, p *ipam.UnmapSpacePayload) (*ipam.UnmapSpaceResult, error) {
	space, err := spaceRef(p.Tenant, &p.Space)
	if err != nil {
		return nil, err
	}
	id, changed, err := s.ledger(p.DryRun).UnmapSiteMatching(
		ctx, p.Tailnet, space, p.SiteID, stringOrEmpty(p.IfMatch),
	)
	if err != nil {
		return nil, translateSpaceError(err)
	}
	return &ipam.UnmapSpaceResult{Tenant: tenantPtr(space), Space: space.Name, SiteID: id, Changed: changed}, nil
}

// spaceRef reads the space a payload selects.
func spaceRef(tenant, space *string) (registry.SpaceRef, error) {
	ref, err := registry.NormalizeSpaceRef(stringOrEmpty(tenant), stringOrEmpty(space))
	if err != nil {
		return registry.SpaceRef{}, ipam.MakeInvalidInput(err)
	}
	return ref, nil
}

// tenantPtr is the tenant attribute of a result: absent for the default one.
func tenantPtr(space registry.SpaceRef) *string {
	return nonEmptyPtr(space.EventTenant())
}

func viaMappings(mappings []addrplan.Mapping) []*ipam.ViaMapping {
	if len(mappings) == 0 {
		return nil
	}
	out := make([]*ipam.ViaMapping, len(mappings))
	for i, mapping := range mappings {
		out[i] = &ipam.ViaMapping{
			Label: mapping.Label, SiteID: mapping.SiteID, Site: mapping.Site, CIDR: mapping.CIDR, Route: mapping.Route,
		}
	}
	return out
}

func translateSpaceError(err error) error {
	if stale := translateStale(err); stale != nil {
		return stale
	}
	if collision, ok := errors.AsType[*registry.NameCollisionError](err); ok {
		return ipam.MakeCollision(collision)
	}
	if collision, ok := errors.AsType[*registry.MappingCollisionError](err); ok {
		return ipam.MakeCollision(collision)
	}
	if collision, ok := errors.AsType[*registry.SourceCollisionError](err); ok {
		return ipam.MakeCollision(collision)
	}
	if inUse, ok := errors.AsType[*registry.InUseError](err); ok {
		return ipam.MakeCollision(inUse)
	}
	if _, ok := errors.AsType[*registry.InvalidInputError](err); ok {
		return ipam.MakeInvalidInput(err)
	}
	return err
}
