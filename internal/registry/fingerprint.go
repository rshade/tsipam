package registry

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"maps"
	"slices"
)

// A fingerprint is the precondition of a write: a digest of one stored entry,
// taken when a caller read it and compared with the stored entry inside the
// write's transaction. Equal entries have equal fingerprints, and a change to
// any one field changes it.
//
// Every fingerprint hashes the entry's kind, its scope, its key, and then the
// fields it stores, each as a length-prefixed string, so no two entries share
// an encoding. The fields are the stored ones, in their stored form, and a
// caller that rebuilds an entry from a list record must give the same form:
//
//   - A scope is the tenant and the space: the default space is "default" and
//     "tailnet", and a named space of the default tenant is "default" and its
//     name. Flat maps (site IDs, Service addresses, UDP ports) have no scope.
//   - Usage is "" for a routed pool and "external" otherwise.
//   - Metadata is owner, description, ticket, and reserved-at, each as stored,
//     with "" for an absent field.
//   - Settings are listed by key in sorted order, so their order never matters.
//   - A tenant and a space hash their metadata only, never their contents.
//     Their contents change independently, and a release or an update checks
//     the contents itself.

// SiteIDFingerprint fingerprints a site ID's reservation.
func SiteIDFingerprint(id string, entry Entry) string {
	return fingerprint("site_id", "", "", id, entry.Site, metadataParts(entry.ReservationMetadata)...)
}

// SubnetPoolFingerprint fingerprints a subnet pool in a space.
func SubnetPoolFingerprint(space SpaceRef, cidr string, entry PoolEntry) string {
	tenant, name := scopeOf(space)
	parts := append([]string{entry.Usage}, metadataParts(entry.ReservationMetadata)...)
	return fingerprint("subnet_pool", tenant, name, cidr, entry.Site, parts...)
}

// ServiceAddressFingerprint fingerprints a Service address reservation.
func ServiceAddressFingerprint(address string, entry ServiceEntry) string {
	return fingerprint("service_address", "", "", address, entry.Service, metadataParts(entry.ReservationMetadata)...)
}

// UDPPortFingerprint fingerprints a UDP port reservation.
func UDPPortFingerprint(site, port, device string) string {
	return fingerprint("udp_port", "", site, port, device)
}

// TenantFingerprint fingerprints a tenant's metadata.
func TenantFingerprint(name string, metadata ReservationMetadata) string {
	return fingerprint("tenant", "", "", name, "", metadataParts(metadata)...)
}

// SpaceFingerprint fingerprints an address space's metadata.
func SpaceFingerprint(space SpaceRef, metadata ReservationMetadata) string {
	tenant, name := scopeOf(space)
	return fingerprint("address_space", tenant, name, name, "", metadataParts(metadata)...)
}

// SiteMappingFingerprint fingerprints the mapping of a site ID in a space.
func SiteMappingFingerprint(space SpaceRef, id, site string) string {
	tenant, name := scopeOf(space)
	return fingerprint("site_mapping", tenant, name, id, site)
}

// SourceFingerprint fingerprints a source declaration in a space.
func SourceFingerprint(space SpaceRef, name string, entry SourceEntry) string {
	tenant, spaceName := scopeOf(space)
	parts := []string{}
	for _, key := range slices.Sorted(maps.Keys(entry.Settings)) {
		parts = append(parts, key, entry.Settings[key])
	}
	return fingerprint("source", tenant, spaceName, name, entry.Type, parts...)
}

func scopeOf(space SpaceRef) (string, string) {
	if space.IsDefault() {
		return DefaultTenant, DefaultSpace
	}
	if space.Tenant == "" {
		return DefaultTenant, space.Name
	}
	return space.Tenant, space.Name
}

func metadataParts(metadata ReservationMetadata) []string {
	return []string{metadata.Owner, metadata.Description, metadata.Ticket, metadata.ReservedAt}
}

func fingerprint(kind, tenant, space, key, assignment string, rest ...string) string {
	digest := sha256.New()
	for _, field := range append([]string{kind, tenant, space, key, assignment}, rest...) {
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(len(field)))
		digest.Write(length[:])
		digest.Write([]byte(field))
	}
	return base64.RawURLEncoding.EncodeToString(digest.Sum(nil))
}
