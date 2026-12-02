// Package precondition computes the if_match value of a write from a list
// record, so a caller sends back what it read and the service refuses a write
// when the entry has changed since.
//
// It rebuilds each stored entry from the record a list method returned, and
// hands it to the fingerprint function of internal/registry, which the service
// also uses on the stored entry inside the write's transaction. A record omits
// what a stored entry holds in its default form (the default tenant, the routed
// usage) and carries what is computed (mappings and counts); this package maps
// one onto the other, and the loopback tests round-trip every kind through the
// real list methods to keep the two in step.
package precondition

import (
	"maps"

	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/registry"
)

// SiteID is the precondition of a site ID reservation.
func SiteID(record *ipam.SiteIDReservation) string {
	return registry.SiteIDFingerprint(record.ID, registry.Entry{
		Site:                record.Site,
		ReservationMetadata: metadata(record.Owner, record.Description, record.Ticket, record.ReservedAt),
	})
}

// SubnetPool is the precondition of a subnet pool.
func SubnetPool(record *ipam.SubnetPoolReservation) string {
	return registry.SubnetPoolFingerprint(space(record.Tenant, record.Space), record.CIDR, registry.PoolEntry{
		Site:                record.Site,
		ReservationMetadata: metadata(record.Owner, record.Description, record.Ticket, record.ReservedAt),
		Usage:               value(record.Usage),
	})
}

// ServiceAddress is the precondition of a Service address reservation.
func ServiceAddress(record *ipam.ServiceAddressReservation) string {
	return registry.ServiceAddressFingerprint(record.Address, registry.ServiceEntry{
		Service:             record.Service,
		ReservationMetadata: metadata(record.Owner, record.Description, record.Ticket, record.ReservedAt),
	})
}

// UDPPort is the precondition of a UDP port reservation.
func UDPPort(record *ipam.UDPPortReservation) string {
	return registry.UDPPortFingerprint(record.Site, record.Port, record.Device)
}

// Tenant is the precondition of a tenant. It covers the tenant's metadata only.
func Tenant(record *ipam.TenantRecord) string {
	return registry.TenantFingerprint(
		record.Name, metadata(record.Owner, record.Description, record.Ticket, record.ReservedAt),
	)
}

// Space is the precondition of an address space. It covers the space's metadata
// only.
func Space(record *ipam.SpaceRecord) string {
	return registry.SpaceFingerprint(
		space(
			record.Tenant,
			&record.Name,
		),
		metadata(record.Owner, record.Description, record.Ticket, record.ReservedAt),
	)
}

// SiteMapping is the precondition of one site ID a space maps.
func SiteMapping(record *ipam.SpaceRecord, mapping *ipam.SpaceMapping) string {
	return registry.SiteMappingFingerprint(space(record.Tenant, &record.Name), mapping.SiteID, mapping.Site)
}

// Source is the precondition of a source declaration.
func Source(record *ipam.SourceRecord) string {
	return registry.SourceFingerprint(space(record.Tenant, &record.Space), record.Name, registry.SourceEntry{
		Type:     record.Type,
		Settings: maps.Clone(record.Settings),
	})
}

func space(tenant, name *string) registry.SpaceRef {
	return registry.SpaceRef{Tenant: value(tenant), Name: value(name)}
}

func metadata(owner, description, ticket, reservedAt *string) registry.ReservationMetadata {
	return registry.ReservationMetadata{
		Owner: value(owner), Description: value(description), Ticket: value(ticket), ReservedAt: value(reservedAt),
	}
}

func value(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}
