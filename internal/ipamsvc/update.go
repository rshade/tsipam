package ipamsvc

import (
	"context"
	"errors"

	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/registry"
)

// translateStale returns the goa stale error for a failed precondition, and nil
// for any other error. Every translator calls it first, so a precondition that
// no longer holds never reaches a client as an unclassified failure.
func translateStale(err error) error {
	if stale, ok := errors.AsType[*registry.StaleError](err); ok {
		return ipam.MakeStale(stale)
	}
	return nil
}

// metadataChange builds an update's metadata change from its payload fields.
func metadataChange(
	owner, description, ticket, reservedAt *string, cleared []string,
) registry.MetadataChange {
	fields := make([]registry.MetadataField, len(cleared))
	for i, name := range cleared {
		fields[i] = registry.MetadataField(name)
	}
	return registry.MetadataChange{
		Set:   metadataFromPayload(owner, description, ticket, reservedAt),
		Clear: fields,
	}
}

// UpdateSiteID implements ipam.Service.
func (s *Service) UpdateSiteID(ctx context.Context, p *ipam.UpdateSiteIDPayload) (*ipam.UpdateSiteIDResult, error) {
	entry, changed, err := s.ledger(p.DryRun).UpdateSiteID(ctx, p.Tailnet, p.ID, registry.SiteIDChange{
		Metadata: metadataChange(p.Owner, p.Description, p.Ticket, p.ReservedAt, p.Clear),
		NewSite:  stringOrEmpty(p.NewSite),
	}, stringOrEmpty(p.IfMatch))
	if err != nil {
		return nil, translateSiteIDError(err)
	}
	return &ipam.UpdateSiteIDResult{
		ID: entry.ID, Site: entry.Site, Changed: changed,
		Owner: nonEmptyPtr(entry.Owner), Description: nonEmptyPtr(entry.Description),
		Ticket: nonEmptyPtr(entry.Ticket), ReservedAt: nonEmptyPtr(entry.ReservedAt),
	}, nil
}

// UpdateSubnetPool implements ipam.Service.
func (s *Service) UpdateSubnetPool(
	ctx context.Context, p *ipam.UpdateSubnetPoolPayload,
) (*ipam.UpdateSubnetPoolResult, error) {
	space, err := spaceRef(p.Tenant, p.Space)
	if err != nil {
		return nil, err
	}
	result, err := s.ledger(p.DryRun).UpdateSubnetPool(ctx, p.Tailnet, space, p.CIDR, registry.PoolChange{
		Metadata: metadataChange(p.Owner, p.Description, nil, p.ReservedAt, p.Clear),
		Usage:    stringOrEmpty(p.Usage),
	}, stringOrEmpty(p.IfMatch))
	if err != nil {
		return nil, translateSubnetPoolError(err)
	}
	return &ipam.UpdateSubnetPoolResult{
		CIDR: result.CIDR, Site: result.Site, Changed: result.Changed,
		Tenant: tenantPtr(result.Space), Space: nonEmptyPtr(result.Space.Name),
		Usage: nonEmptyPtr(result.Usage), Mappings: viaMappings(result.Mappings),
		Owner: nonEmptyPtr(result.Owner), Description: nonEmptyPtr(result.Description),
		Ticket: nonEmptyPtr(result.Ticket), ReservedAt: nonEmptyPtr(result.ReservedAt),
	}, nil
}

// UpdateServiceAddress implements ipam.Service.
func (s *Service) UpdateServiceAddress(
	ctx context.Context, p *ipam.UpdateServiceAddressPayload,
) (*ipam.UpdateServiceAddressResult, error) {
	entry, changed, err := s.ledger(p.DryRun).UpdateServiceAddress(ctx, p.Tailnet, p.Address, registry.ServiceChange{
		Metadata:   metadataChange(p.Owner, p.Description, p.Ticket, p.ReservedAt, p.Clear),
		NewService: stringOrEmpty(p.NewService),
	}, stringOrEmpty(p.IfMatch))
	if err != nil {
		return nil, translateServiceAddressError(err)
	}
	return &ipam.UpdateServiceAddressResult{
		Address: entry.Address, Service: entry.Service, Changed: changed,
		Owner: nonEmptyPtr(entry.Owner), Description: nonEmptyPtr(entry.Description),
		Ticket: nonEmptyPtr(entry.Ticket), ReservedAt: nonEmptyPtr(entry.ReservedAt),
	}, nil
}

// UpdateUDPPort implements ipam.Service.
func (s *Service) UpdateUDPPort(
	ctx context.Context, p *ipam.UpdateUDPPortPayload,
) (*ipam.UpdateUDPPortResult, error) {
	entry, changed, err := s.ledger(p.DryRun).UpdateUDPPort(
		ctx, p.Tailnet, p.Site, p.Port, p.NewDevice, stringOrEmpty(p.IfMatch),
	)
	if err != nil {
		return nil, translateUDPPortError(err)
	}
	return &ipam.UpdateUDPPortResult{Site: entry.Site, Port: entry.Port, Device: entry.Device, Changed: changed}, nil
}

// UpdateTenant implements ipam.Service.
func (s *Service) UpdateTenant(ctx context.Context, p *ipam.UpdateTenantPayload) (*ipam.UpdateTenantResult, error) {
	metadata, changed, err := s.ledger(p.DryRun).UpdateTenant(
		ctx, p.Tailnet, p.Name,
		metadataChange(p.Owner, p.Description, p.Ticket, p.ReservedAt, p.Clear),
		stringOrEmpty(p.IfMatch),
	)
	if err != nil {
		return nil, translateSpaceError(err)
	}
	return &ipam.UpdateTenantResult{
		Name: p.Name, Changed: changed,
		Owner: nonEmptyPtr(metadata.Owner), Description: nonEmptyPtr(metadata.Description),
		Ticket: nonEmptyPtr(metadata.Ticket), ReservedAt: nonEmptyPtr(metadata.ReservedAt),
	}, nil
}

// UpdateSpace implements ipam.Service.
func (s *Service) UpdateSpace(ctx context.Context, p *ipam.UpdateSpacePayload) (*ipam.UpdateSpaceResult, error) {
	space, err := spaceRef(p.Tenant, &p.Space)
	if err != nil {
		return nil, err
	}
	metadata, changed, err := s.ledger(p.DryRun).UpdateSpace(
		ctx, p.Tailnet, space,
		metadataChange(p.Owner, p.Description, p.Ticket, p.ReservedAt, p.Clear),
		stringOrEmpty(p.IfMatch),
	)
	if err != nil {
		return nil, translateSpaceError(err)
	}
	return &ipam.UpdateSpaceResult{
		Tenant: tenantPtr(space), Space: space.Name, Changed: changed,
		Owner: nonEmptyPtr(metadata.Owner), Description: nonEmptyPtr(metadata.Description),
		Ticket: nonEmptyPtr(metadata.Ticket), ReservedAt: nonEmptyPtr(metadata.ReservedAt),
	}, nil
}
