package registry

import (
	"context"
	"errors"
	"fmt"
)

// SiteIDChange is an update of a site ID's reservation. An empty NewSite keeps
// the site.
type SiteIDChange struct {
	Metadata MetadataChange
	NewSite  string
}

// ServiceChange is an update of a Service address's reservation. An empty
// NewService keeps the service.
type ServiceChange struct {
	Metadata   MetadataChange
	NewService string
}

// PoolChange is an update of a subnet pool. A pool keeps its site and its
// ticket, so Metadata may not touch the ticket. An empty Usage keeps the stored
// one.
type PoolChange struct {
	Metadata MetadataChange
	Usage    string
}

// runUpdate runs one update in one transaction. An update never creates a
// registry, and is recorded as a reserve, so it puts only a changed value.
func (l *Ledger) runUpdate(
	ctx context.Context,
	tailnet, prefix string,
	require []MapKind,
	fn func(Tx) (bool, string, error),
) (bool, error) {
	var (
		changed bool
		event   string
	)
	err := l.store.Update(l.after(ctx, &event), tailnet, TxOptions{
		Require: require,
		Action:  ActionReserve,
		Now:     l.now,
	}, func(tx Tx) error {
		var fnErr error
		changed, event, fnErr = fn(tx)
		return fnErr
	})
	if err = wrapCommit(err, "%s: %w", prefix); err != nil {
		return false, err
	}
	return changed, nil
}

// UpdateSiteID changes a site ID's metadata, its site, or both. A site ID that
// a space maps keeps its site. ifMatch, when set, is the fingerprint the caller
// read; a different stored entry is a StaleError.
func (l *Ledger) UpdateSiteID(
	ctx context.Context, tailnet, id string, change SiteIDChange, ifMatch string,
) (SiteIDEntry, bool, error) {
	id, err := NormalizeSiteID(id)
	if err != nil {
		return SiteIDEntry{}, false, err
	}
	metadata, err := change.Metadata.normalize()
	if err != nil {
		return SiteIDEntry{}, false, err
	}
	site, err := optionalSiteName(change.NewSite)
	if err != nil {
		return SiteIDEntry{}, false, err
	}
	if metadata.isZero() && site == "" {
		return SiteIDEntry{}, false, nothingToChange()
	}

	var result Entry
	changed, err := l.runUpdate(ctx, tailnet, "updating site ID "+id, []MapKind{MapSiteIDs},
		func(tx Tx) (bool, string, error) {
			updated, changed, event, updateErr := l.siteIDUpdate(tx, id, metadata, site, ifMatch)
			result = updated
			return changed, event, updateErr
		})
	if err != nil {
		return SiteIDEntry{}, false, err
	}
	return SiteIDEntry{ID: id, Site: result.Site, ReservationMetadata: result.ReservationMetadata}, changed, nil
}

// siteIDUpdate decides and writes one site ID update inside a transaction.
func (l *Ledger) siteIDUpdate(
	tx Tx, id string, metadata MetadataChange, site, ifMatch string,
) (Entry, bool, string, error) {
	sites, err := tx.SiteIDs()
	if err != nil {
		return Entry{}, false, "", err
	}
	existing, exists := sites[id]
	subject := "site ID " + id
	if !exists {
		return Entry{}, false, "", absent(subject, ifMatch)
	}
	if matchErr := matches(ifMatch, SiteIDFingerprint(id, existing), subject); matchErr != nil {
		return Entry{}, false, "", matchErr
	}
	updated := Entry{Site: existing.Site, ReservationMetadata: metadata.apply(existing.ReservationMetadata, l.now)}
	if site != "" && site != existing.Site {
		if mappedErr := refuseMappedSiteID(tx, id); mappedErr != nil {
			return Entry{}, false, "", reassignRefusal(mappedErr)
		}
		updated.Site = site
	}
	if updated == existing {
		return updated, false, "site-ID reservation already as requested", nil
	}
	if putErr := tx.PutSiteID(id, updated); putErr != nil {
		return Entry{}, false, "", fmt.Errorf("updating site ID %s: %w", id, putErr)
	}
	return updated, true, "site-ID reservation updated", nil
}

// reassignRefusal words a refusal that was written for a release.
func reassignRefusal(err error) error {
	if inUse, ok := errors.AsType[*InUseError](err); ok {
		inUse.Action = "reassigned"
	}
	return err
}

func optionalSiteName(site string) (string, error) {
	if site == "" {
		return "", nil
	}
	return NormalizeSiteName(site)
}

// UpdateServiceAddress changes a Service address's metadata, its service, or
// both.
func (l *Ledger) UpdateServiceAddress(
	ctx context.Context, tailnet, address string, change ServiceChange, ifMatch string,
) (ServiceAddressEntry, bool, error) {
	address, err := NormalizeServiceAddress(address)
	if err != nil {
		return ServiceAddressEntry{}, false, err
	}
	metadata, err := change.Metadata.normalize()
	if err != nil {
		return ServiceAddressEntry{}, false, err
	}
	service := ""
	if change.NewService != "" {
		if service, err = NormalizeServiceName(change.NewService); err != nil {
			return ServiceAddressEntry{}, false, err
		}
	}
	if metadata.isZero() && service == "" {
		return ServiceAddressEntry{}, false, nothingToChange()
	}

	var result ServiceEntry
	changed, err := l.runUpdate(ctx, tailnet, "updating service address "+address, []MapKind{MapServiceAddresses},
		func(tx Tx) (bool, string, error) {
			addresses, readErr := tx.ServiceAddresses()
			if readErr != nil {
				return false, "", readErr
			}
			existing, exists := addresses[address]
			subject := "service address " + address
			if !exists {
				return false, "", absent(subject, ifMatch)
			}
			if matchErr := matches(ifMatch, ServiceAddressFingerprint(address, existing), subject); matchErr != nil {
				return false, "", matchErr
			}
			updated := ServiceEntry{
				Service: existing.Service, ReservationMetadata: metadata.apply(existing.ReservationMetadata, l.now),
			}
			if service != "" {
				updated.Service = service
			}
			result = updated
			if updated == existing {
				return false, "service-address reservation already as requested", nil
			}
			if putErr := tx.PutServiceAddress(address, updated); putErr != nil {
				return false, "", fmt.Errorf("updating service address %s: %w", address, putErr)
			}
			return true, "service-address reservation updated", nil
		})
	if err != nil {
		return ServiceAddressEntry{}, false, err
	}
	return ServiceAddressEntry{
		Address: address, Service: result.Service, ReservationMetadata: result.ReservationMetadata,
	}, changed, nil
}

// UpdateUDPPort changes the device a UDP port is reserved for. Its site is half
// its key.
func (l *Ledger) UpdateUDPPort(
	ctx context.Context, tailnet, site, port, device, ifMatch string,
) (UDPPortEntry, bool, error) {
	site, err := NormalizeSiteName(site)
	if err != nil {
		return UDPPortEntry{}, false, err
	}
	port, err = NormalizePort(port)
	if err != nil {
		return UDPPortEntry{}, false, err
	}
	device, err = NormalizeDeviceName(device)
	if err != nil {
		return UDPPortEntry{}, false, err
	}
	changed, err := l.runUpdate(ctx, tailnet, "updating UDP port "+port, []MapKind{MapUDPPorts},
		func(tx Tx) (bool, string, error) {
			ports, readErr := tx.UDPPorts()
			if readErr != nil {
				return false, "", readErr
			}
			existing, exists := ports[site][port]
			subject := "UDP port " + port
			if !exists {
				return false, "", absent(subject, ifMatch)
			}
			if matchErr := matches(ifMatch, UDPPortFingerprint(site, port, existing), subject); matchErr != nil {
				return false, "", matchErr
			}
			if existing == device {
				return false, "UDP-port reservation already as requested", nil
			}
			if putErr := tx.PutUDPPort(site, port, device); putErr != nil {
				return false, "", fmt.Errorf("updating UDP port %s: %w", port, putErr)
			}
			return true, "UDP-port reservation updated", nil
		})
	if err != nil {
		return UDPPortEntry{}, false, err
	}
	return UDPPortEntry{Site: site, Port: port, Device: device}, changed, nil
}

// UpdateSubnetPool changes a pool's metadata and usage. A pool keeps its site
// and its ticket, so a change that touches the ticket is refused.
func (l *Ledger) UpdateSubnetPool(
	ctx context.Context, tailnet string, space SpaceRef, cidr string, change PoolChange, ifMatch string,
) (PoolResult, error) {
	cidr, err := NormalizeSubnetCIDR(cidr)
	if err != nil {
		return PoolResult{}, err
	}
	metadata, err := change.Metadata.normalize()
	if err != nil {
		return PoolResult{}, err
	}
	if ticketErr := metadata.refuseTicket(); ticketErr != nil {
		return PoolResult{}, ticketErr
	}
	usage, err := NormalizeUsage(change.Usage)
	if err != nil {
		return PoolResult{}, err
	}
	if metadata.isZero() && usage == "" {
		return PoolResult{}, nothingToChange()
	}

	var result PoolResult
	changed, err := l.runUpdate(ctx, tailnet, "updating subnet CIDR "+cidr, poolMaps(space),
		func(tx Tx) (bool, string, error) {
			updated, changed, event, updateErr := l.poolUpdate(tx, space, cidr, metadata, usage, ifMatch)
			result = updated
			return changed, event, updateErr
		})
	if err != nil {
		return PoolResult{}, err
	}
	result.Changed = changed
	return result, nil
}

// poolUpdate decides and writes one pool update inside a transaction.
func (l *Ledger) poolUpdate(
	tx Tx, space SpaceRef, cidr string, metadata MetadataChange, usage, ifMatch string,
) (PoolResult, bool, string, error) {
	subject := "subnet CIDR " + cidr
	gone, err := scopeGone(tx, space, ifMatch)
	if err != nil {
		return PoolResult{}, false, "", err
	}
	if gone {
		return PoolResult{}, false, "", absent(subject, ifMatch)
	}
	read, readErr := readPools(tx, space)
	if readErr != nil {
		return PoolResult{}, false, "", readErr
	}
	existing, exists := read.Pools[cidr]
	if !exists {
		return PoolResult{}, false, "", absent(subject, ifMatch)
	}
	if matchErr := matches(ifMatch, SubnetPoolFingerprint(space, cidr, existing), subject); matchErr != nil {
		return PoolResult{}, false, "", matchErr
	}
	updated := PoolEntry{
		Site:                existing.Site,
		ReservationMetadata: metadata.apply(existing.ReservationMetadata, l.now),
		Usage:               existing.Usage,
	}
	switch usage {
	case "":
	case UsageRouted:
		updated.Usage = ""
	default:
		updated.Usage = usage
	}
	result := PoolResult{SubnetPoolEntry: read.entry(cidr, updated)}
	if updated == existing {
		return result, false, "subnet-pool reservation already as requested", nil
	}
	if putErr := tx.PutSubnetPool(space, cidr, updated); putErr != nil {
		return PoolResult{}, false, "", fmt.Errorf("updating subnet CIDR %s: %w", cidr, putErr)
	}
	return result, true, "subnet-pool reservation updated", nil
}

// UpdateTenant changes a named tenant's metadata, and nothing it contains.
func (l *Ledger) UpdateTenant(
	ctx context.Context, tailnet, name string, change MetadataChange, ifMatch string,
) (ReservationMetadata, bool, error) {
	name, err := namedTenant(name)
	if err != nil {
		return ReservationMetadata{}, false, err
	}
	metadata, err := change.normalize()
	if err != nil {
		return ReservationMetadata{}, false, err
	}
	if metadata.isZero() {
		return ReservationMetadata{}, false, nothingToChange()
	}
	var result ReservationMetadata
	changed, err := l.runUpdate(ctx, tailnet, "updating tenant "+name, nil,
		func(tx Tx) (bool, string, error) {
			existing, exists, readErr := tx.Tenant(name)
			subject := fmt.Sprintf("tenant %q", name)
			if readErr != nil {
				return false, "", readErr
			}
			if !exists {
				return false, "", absent(subject, ifMatch)
			}
			if matchErr := matches(
				ifMatch,
				TenantFingerprint(name, existing.ReservationMetadata),
				subject,
			); matchErr != nil {
				return false, "", matchErr
			}
			result = metadata.apply(existing.ReservationMetadata, l.now)
			if result == existing.ReservationMetadata {
				return false, "tenant already as requested", nil
			}
			if putErr := tx.PutTenant(name, result); putErr != nil {
				return false, "", fmt.Errorf("updating tenant %s: %w", name, putErr)
			}
			return true, "tenant updated", nil
		})
	if err != nil {
		return ReservationMetadata{}, false, err
	}
	return result, changed, nil
}

// UpdateSpace changes a named space's metadata, and nothing it contains.
func (l *Ledger) UpdateSpace(
	ctx context.Context, tailnet string, space SpaceRef, change MetadataChange, ifMatch string,
) (ReservationMetadata, bool, error) {
	if err := namedSpace(space); err != nil {
		return ReservationMetadata{}, false, err
	}
	metadata, err := change.normalize()
	if err != nil {
		return ReservationMetadata{}, false, err
	}
	if metadata.isZero() {
		return ReservationMetadata{}, false, nothingToChange()
	}
	var result ReservationMetadata
	changed, err := l.runUpdate(ctx, tailnet, "updating space "+space.Name, nil,
		func(tx Tx) (bool, string, error) {
			tenant, _, readErr := tx.Tenant(space.Tenant)
			if readErr != nil {
				return false, "", readErr
			}
			existing, exists := tenant.Spaces[space.Name]
			subject := fmt.Sprintf("space %q", space.Name)
			if !exists {
				return false, "", absent(subject, ifMatch)
			}
			if matchErr := matches(
				ifMatch,
				SpaceFingerprint(space, existing.ReservationMetadata),
				subject,
			); matchErr != nil {
				return false, "", matchErr
			}
			result = metadata.apply(existing.ReservationMetadata, l.now)
			if result == existing.ReservationMetadata {
				return false, "space already as requested", nil
			}
			if putErr := tx.PutAddressSpace(space, result); putErr != nil {
				return false, "", fmt.Errorf("updating space %s: %w", space.Name, putErr)
			}
			return true, "space updated", nil
		})
	if err != nil {
		return ReservationMetadata{}, false, err
	}
	return result, changed, nil
}
