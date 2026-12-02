package hujsonstore

import (
	"errors"

	"github.com/rshade/tsipam/internal/registry"
)

// renderedPath names the document in a render error, which has no file.
const renderedPath = "registry document"

// RenderDocument writes contents as a registry document. It replays the
// contents through the file store's own writes, in the order an import plans
// them, onto an empty document. The bytes are therefore exactly the file an
// import of contents into an empty file registry writes. Contents the loader
// would refuse fail the render, so it never returns a document that does not
// load.
func RenderDocument(contents registry.Contents) ([]byte, error) {
	doc, err := loadBytes([]byte(emptyDocument))
	if err != nil {
		return nil, err
	}
	tx := &bufferTx{
		doc: doc, path: renderedPath, original: []byte(emptyDocument), pending: []byte(emptyDocument),
	}
	if err = errors.Join(
		each(contents.SiteIDs, func(e registry.SiteIDEntry) error {
			return tx.PutSiteID(e.ID, registry.Entry{Site: e.Site, ReservationMetadata: e.ReservationMetadata})
		}),
		each(contents.Tenants, func(e registry.TenantRecord) error {
			// The default tenant without metadata stays implicit, as an import
			// leaves it: its first space creates it.
			if e.Name == registry.DefaultTenant && e.ReservationMetadata == (registry.ReservationMetadata{}) {
				return nil
			}
			return tx.PutTenant(e.Name, e.ReservationMetadata)
		}),
		each(contents.Spaces, func(e registry.SpaceRecord) error {
			return tx.PutAddressSpace(e.Space, e.ReservationMetadata)
		}),
		each(contents.Sources, func(e registry.SourceListing) error {
			return tx.PutSource(e.Space, e.Name, e.Entry)
		}),
		each(contents.SiteMappings, func(e registry.SiteMappingRecord) error {
			return tx.PutSiteMapping(e.Space, e.SiteID, e.Site)
		}),
		each(contents.SubnetPools, func(e registry.SubnetPoolEntry) error {
			usage := e.Usage
			if usage == registry.UsageRouted {
				usage = ""
			}
			return tx.PutSubnetPool(e.Space, e.CIDR, registry.PoolEntry{
				Site: e.Site, ReservationMetadata: e.ReservationMetadata, Usage: usage,
			})
		}),
		each(contents.ServiceAddresses, func(e registry.ServiceAddressEntry) error {
			return tx.PutServiceAddress(e.Address, registry.ServiceEntry{
				Service: e.Service, ReservationMetadata: e.ReservationMetadata,
			})
		}),
		each(contents.UDPPorts, func(e registry.UDPPortEntry) error {
			return tx.PutUDPPort(e.Site, e.Port, e.Device)
		}),
	); err != nil {
		return nil, err
	}
	// A write keeps the document structurally sound, but a map that no longer
	// validates is only recorded, as a loaded file's would be.
	if err = requireMaps(tx.doc, []registry.MapKind{
		registry.MapSiteIDs, registry.MapSubnetPools, registry.MapServiceAddresses,
		registry.MapUDPPorts, registry.MapTenants,
	}); err != nil {
		return nil, err
	}
	return tx.pending, nil
}

// each stops at the first entry that cannot be written.
func each[T any](entries []T, write func(T) error) error {
	for _, entry := range entries {
		if err := write(entry); err != nil {
			return err
		}
	}
	return nil
}
