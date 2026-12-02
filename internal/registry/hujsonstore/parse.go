package hujsonstore

import (
	"bytes"
	"cmp"
	"slices"
	"strings"

	"github.com/tailscale/hujson"

	"github.com/rshade/tsipam/internal/registry"
)

// RawKey is a key a source document spells other than canonically. Tenant,
// Space, and Site place it as an [registry.Event] does.
type RawKey struct {
	Kind      registry.MapKind
	Tenant    string
	Space     string
	Site      string
	Raw       string
	Canonical string
}

// Dropped is what a source document holds that its contents do not carry.
type Dropped struct {
	// Comments reports whether the document holds any comment.
	Comments bool
	// RawKeys are the keys spelled other than canonically, by kind and scope.
	RawKeys []RawKey
	// UnknownKeys are the top-level keys the format does not know, in document
	// order. A caller decides whether they refuse an import.
	UnknownKeys []string
}

// knownTopLevelKeys are the maps a registry document may hold.
func knownTopLevelKeys() []string {
	return []string{siteIDsKey, subnetPoolsKey, tenantsKey, serviceAddressesKey, udpPortsKey}
}

// ParseSourceDocument reads a registry document with every rule the loader
// applies. Every map is optional, and each one present must validate, every
// tenant included. It returns the reservations and what the document holds
// beyond them.
func ParseSourceDocument(raw []byte) (registry.Contents, Dropped, error) {
	doc, err := loadBytes(raw)
	if err != nil {
		return registry.Contents{}, Dropped{}, err
	}
	if err = requireMaps(doc, []registry.MapKind{
		registry.MapSiteIDs, registry.MapSubnetPools, registry.MapServiceAddresses,
		registry.MapUDPPorts, registry.MapTenants,
	}); err != nil {
		return registry.Contents{}, Dropped{}, err
	}
	contents, err := registry.ContentsOf(snapshot{doc: doc})
	if err != nil {
		return registry.Contents{}, Dropped{}, err
	}
	dropped := Dropped{RawKeys: doc.rawKeyChanges()}
	// The loader has already parsed raw, so this parse cannot fail.
	if value, parseErr := hujson.Parse(bytes.Clone(raw)); parseErr == nil {
		dropped.Comments = hasComment(&value)
		dropped.UnknownKeys = unknownTopLevelKeys(&value)
	}
	return contents, dropped, nil
}

func hasComment(value *hujson.Value) bool {
	for v := range value.All() {
		if !v.BeforeExtra.IsStandard() || !v.AfterExtra.IsStandard() {
			return true
		}
		switch composite := v.Value.(type) {
		case *hujson.Object:
			if !composite.AfterExtra.IsStandard() {
				return true
			}
		case *hujson.Array:
			if !composite.AfterExtra.IsStandard() {
				return true
			}
		}
	}
	return false
}

// unknownTopLevelKeys lists the members no known map claims. A spelling of a
// known key in another case is the loader's error, not an unknown key.
func unknownTopLevelKeys(value *hujson.Value) []string {
	object, ok := value.Value.(*hujson.Object)
	if !ok {
		return nil
	}
	var unknown []string
	for i := range object.Members {
		name, _ := literalName(object.Members[i].Name.Value)
		known := slices.ContainsFunc(knownTopLevelKeys(), func(key string) bool { return strings.EqualFold(key, name) })
		if !known && !slices.Contains(unknown, name) {
			unknown = append(unknown, name)
		}
	}
	return unknown
}

// rawKeyChanges lists every key the document spells other than canonically.
func (doc *document) rawKeyChanges() []RawKey {
	var out []RawKey
	add := func(kind registry.MapKind, scope RawKey, rawKeys map[string]string) {
		for canonical, raw := range rawKeys {
			if raw != "" && raw != canonical {
				scope.Kind, scope.Raw, scope.Canonical = kind, raw, canonical
				out = append(out, scope)
			}
		}
	}
	add(registry.MapSiteIDs, RawKey{}, doc.rawKeys)
	add(registry.MapSubnetPools, RawKey{}, doc.subnetPoolRawKeys)
	add(registry.MapServiceAddresses, RawKey{}, doc.serviceAddressRawKeys)
	add(registry.MapUDPPorts, RawKey{}, doc.udpPortSiteRawKeys)
	for site, ports := range doc.udpPortRawKeys {
		add(registry.MapUDPPorts, RawKey{Site: site}, ports)
	}
	for tenantName, tenant := range doc.tenants {
		for spaceName, space := range tenant.spaces {
			ref := registry.SpaceRef{Tenant: tenantName, Name: spaceName}
			scope := RawKey{Tenant: ref.EventTenant(), Space: spaceName}
			add(registry.MapSiteMappings, scope, space.siteRawKeys)
			add(registry.MapSubnetPools, scope, space.poolRawKeys)
		}
	}
	slices.SortFunc(out, func(a, b RawKey) int {
		return cmp.Or(
			cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Tenant, b.Tenant), cmp.Compare(a.Space, b.Space),
			cmp.Compare(a.Site, b.Site), cmp.Compare(a.Canonical, b.Canonical),
		)
	})
	return out
}
