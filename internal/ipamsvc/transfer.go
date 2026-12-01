package ipamsvc

import (
	"context"
	"errors"
	"fmt"
	"maps"

	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/registry"
)

const errorImportRefused = "import_refused"

// ExportRegistry implements ipam.Service.
func (s *Service) ExportRegistry(
	ctx context.Context, p *ipam.ExportRegistryPayload,
) (*ipam.RegistryContents, error) {
	contents, err := s.Ledger.Export(ctx, p.Tailnet)
	if err != nil {
		return nil, err
	}
	return contentsResult(contents), nil
}

// ImportRegistry implements ipam.Service.
func (s *Service) ImportRegistry(ctx context.Context, p *ipam.ImportRegistryPayload) (*ipam.ImportReport, error) {
	source, err := contentsFromPayload(p.Contents)
	if err != nil {
		return nil, err
	}
	importer := s.Ledger.Import
	if p.Plan {
		importer = s.Ledger.PlanImport
	}
	report, err := importer(ctx, p.Tailnet, source, p.Merge)
	if err != nil {
		return nil, translateImportError(err)
	}
	return reportResult(report), nil
}

func translateImportError(err error) error {
	if refused, ok := errors.AsType[*registry.ImportRefusedError](err); ok {
		return &ipam.ImportRefusal{
			Name: errorImportRefused, Message: refused.Error(),
			Refusal: string(refused.Reason), ConflictCount: refused.Conflicts,
		}
	}
	if _, ok := errors.AsType[*registry.InvalidInputError](err); ok {
		return ipam.MakeInvalidInput(err)
	}
	return err
}

func contentsResult(contents registry.Contents) *ipam.RegistryContents {
	out := &ipam.RegistryContents{
		SiteIDs:          make([]*ipam.SiteIDReservation, len(contents.SiteIDs)),
		Tenants:          make([]*ipam.TenantReservation, len(contents.Tenants)),
		AddressSpaces:    make([]*ipam.AddressSpaceReservation, len(contents.Spaces)),
		Sources:          make([]*ipam.SourceRecord, len(contents.Sources)),
		SiteMappings:     make([]*ipam.SiteMappingReservation, len(contents.SiteMappings)),
		SubnetPools:      make([]*ipam.SubnetPoolReservation, len(contents.SubnetPools)),
		ServiceAddresses: make([]*ipam.ServiceAddressReservation, len(contents.ServiceAddresses)),
		UDPPorts:         make([]*ipam.UDPPortReservation, len(contents.UDPPorts)),
	}
	for i, entry := range contents.SiteIDs {
		out.SiteIDs[i] = &ipam.SiteIDReservation{
			ID: entry.ID, Site: entry.Site,
			Owner: nonEmptyPtr(entry.Owner), Description: nonEmptyPtr(entry.Description),
			Ticket: nonEmptyPtr(entry.Ticket), ReservedAt: nonEmptyPtr(entry.ReservedAt),
		}
	}
	for i, entry := range contents.Tenants {
		out.Tenants[i] = &ipam.TenantReservation{
			Name:  entry.Name,
			Owner: nonEmptyPtr(entry.Owner), Description: nonEmptyPtr(entry.Description),
			Ticket: nonEmptyPtr(entry.Ticket), ReservedAt: nonEmptyPtr(entry.ReservedAt),
		}
	}
	for i, entry := range contents.Spaces {
		out.AddressSpaces[i] = &ipam.AddressSpaceReservation{
			Tenant: tenantPtr(entry.Space), Name: entry.Space.Name,
			Owner: nonEmptyPtr(entry.Owner), Description: nonEmptyPtr(entry.Description),
			Ticket: nonEmptyPtr(entry.Ticket), ReservedAt: nonEmptyPtr(entry.ReservedAt),
		}
	}
	for i, entry := range contents.Sources {
		out.Sources[i] = sourceRecord(entry.Space, entry.Name, entry.Entry)
	}
	for i, entry := range contents.SiteMappings {
		out.SiteMappings[i] = &ipam.SiteMappingReservation{
			Tenant: tenantPtr(entry.Space), Space: entry.Space.Name, SiteID: entry.SiteID, Site: entry.Site,
		}
	}
	for i, entry := range contents.SubnetPools {
		out.SubnetPools[i] = &ipam.SubnetPoolReservation{
			CIDR: entry.CIDR, Site: entry.Site,
			Tenant: tenantPtr(entry.Space), Space: nonEmptyPtr(entry.Space.Name), Usage: nonEmptyPtr(entry.Usage),
			Owner: nonEmptyPtr(entry.Owner), Description: nonEmptyPtr(entry.Description),
			Ticket: nonEmptyPtr(entry.Ticket), ReservedAt: nonEmptyPtr(entry.ReservedAt),
		}
	}
	for i, entry := range contents.ServiceAddresses {
		out.ServiceAddresses[i] = &ipam.ServiceAddressReservation{
			Address: entry.Address, Service: entry.Service,
			Owner: nonEmptyPtr(entry.Owner), Description: nonEmptyPtr(entry.Description),
			Ticket: nonEmptyPtr(entry.Ticket), ReservedAt: nonEmptyPtr(entry.ReservedAt),
		}
	}
	for i, entry := range contents.UDPPorts {
		out.UDPPorts[i] = &ipam.UDPPortReservation{Site: entry.Site, Port: entry.Port, Device: entry.Device}
	}
	return out
}

// contentsFromPayload reads a payload as given. A tenant or space spelled
// wrongly is the import's invalid input, so no name is normalized here. A null
// array element, which goa's validation lets through, is invalid input too.
func contentsFromPayload(payload *ipam.RegistryContents) (registry.Contents, error) {
	var out registry.Contents
	if payload == nil {
		return out, nil
	}
	err := errors.Join(
		appendEach("site_ids", payload.SiteIDs, &out.SiteIDs, func(e *ipam.SiteIDReservation) registry.SiteIDEntry {
			return registry.SiteIDEntry{
				ID: e.ID, Site: e.Site,
				ReservationMetadata: metadataFromPayload(e.Owner, e.Description, e.Ticket, e.ReservedAt),
			}
		}),
		appendEach("tenants", payload.Tenants, &out.Tenants, func(e *ipam.TenantReservation) registry.TenantRecord {
			return registry.TenantRecord{
				Name: e.Name, ReservationMetadata: metadataFromPayload(e.Owner, e.Description, e.Ticket, e.ReservedAt),
			}
		}),
		appendEach("address_spaces", payload.AddressSpaces, &out.Spaces,
			func(e *ipam.AddressSpaceReservation) registry.SpaceRecord {
				return registry.SpaceRecord{
					Space:               payloadSpace(e.Tenant, e.Name),
					ReservationMetadata: metadataFromPayload(e.Owner, e.Description, e.Ticket, e.ReservedAt),
				}
			}),
		appendEach("sources", payload.Sources, &out.Sources, func(e *ipam.SourceRecord) registry.SourceListing {
			return registry.SourceListing{
				Space: payloadSpace(e.Tenant, e.Space), Name: e.Name,
				Entry: registry.SourceEntry{Type: e.Type, Settings: maps.Clone(e.Settings)},
			}
		}),
		appendEach("site_mappings", payload.SiteMappings, &out.SiteMappings,
			func(e *ipam.SiteMappingReservation) registry.SiteMappingRecord {
				return registry.SiteMappingRecord{
					Space:  payloadSpace(e.Tenant, e.Space),
					SiteID: e.SiteID,
					Site:   e.Site,
				}
			}),
		appendEach("subnet_pools", payload.SubnetPools, &out.SubnetPools,
			func(e *ipam.SubnetPoolReservation) registry.SubnetPoolEntry {
				return registry.SubnetPoolEntry{
					Space: payloadSpace(e.Tenant, stringOrEmpty(e.Space)), CIDR: e.CIDR, Site: e.Site,
					Usage:               stringOrEmpty(e.Usage),
					ReservationMetadata: metadataFromPayload(e.Owner, e.Description, e.Ticket, e.ReservedAt),
				}
			}),
		appendEach("service_addresses", payload.ServiceAddresses, &out.ServiceAddresses,
			func(e *ipam.ServiceAddressReservation) registry.ServiceAddressEntry {
				return registry.ServiceAddressEntry{
					Address: e.Address, Service: e.Service,
					ReservationMetadata: metadataFromPayload(e.Owner, e.Description, e.Ticket, e.ReservedAt),
				}
			}),
		appendEach(
			"udp_ports",
			payload.UDPPorts,
			&out.UDPPorts,
			func(e *ipam.UDPPortReservation) registry.UDPPortEntry {
				return registry.UDPPortEntry{Site: e.Site, Port: e.Port, Device: e.Device}
			},
		),
	)
	if err != nil {
		return registry.Contents{}, err
	}
	return out, nil
}

// appendEach converts one payload array, refusing a null element.
func appendEach[P, R any](field string, in []*P, out *[]R, convert func(*P) R) error {
	for i, entry := range in {
		if entry == nil {
			return ipam.MakeInvalidInput(fmt.Errorf("contents.%s[%d] is null", field, i))
		}
		*out = append(*out, convert(entry))
	}
	return nil
}

// payloadSpace places an entry the way a result does: an absent tenant is the
// default one, and an absent space with it is the tailnet space.
func payloadSpace(tenant *string, space string) registry.SpaceRef {
	if space == "" && tenant == nil {
		return registry.SpaceRef{}
	}
	name := stringOrEmpty(tenant)
	if name == "" {
		name = registry.DefaultTenant
	}
	return registry.SpaceRef{Tenant: name, Name: space}
}

func reportResult(report registry.ImportReport) *ipam.ImportReport {
	out := &ipam.ImportReport{
		Mode: string(report.Mode), Planned: report.Planned, Changed: report.Changed,
		Counts:  make([]*ipam.ImportKindCounts, len(report.Counts)),
		Entries: make([]*ipam.ImportEntry, len(report.Entries)),
		Refusal: nonEmptyPtr(string(report.Refusal)),
	}
	for i, counts := range report.Counts {
		out.Counts[i] = &ipam.ImportKindCounts{
			Kind: counts.Kind.String(), Add: counts.Add, Unchanged: counts.Unchanged,
			Update: counts.Update, Conflict: counts.Conflict,
		}
	}
	for i, entry := range report.Entries {
		out.Entries[i] = &ipam.ImportEntry{
			Kind: entry.Kind.String(), Key: entry.Key, Target: nonEmptyPtr(entry.Target),
			Site: nonEmptyPtr(entry.Site), Tenant: nonEmptyPtr(entry.Tenant), Space: nonEmptyPtr(entry.Space),
			Settings: maps.Clone(entry.Settings), Action: string(entry.Action),
			Existing: nonEmptyPtr(entry.Existing), Reason: nonEmptyPtr(entry.Reason),
		}
	}
	return out
}
