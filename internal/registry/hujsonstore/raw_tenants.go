package hujsonstore

import (
	"encoding/json"
	"strings"

	"github.com/tailscale/hujson"

	"github.com/rshade/tsipam/internal/registry"
)

// addRawTenants adds the identity spellings of every tenant, valid or not. It
// reads every spelling of each key, because a repeated or misspelled map is an
// error whose text may echo either one.
func addRawTenants(object *hujson.Object, out *registry.Identities) {
	for _, tenants := range foldedObjects(object, tenantsKey) {
		for i := range tenants.Members {
			name, _ := literalName(tenants.Members[i].Name.Value)
			out.Tenants = append(out.Tenants, name)
			if tenant, ok := tenants.Members[i].Value.Value.(*hujson.Object); ok {
				addRawTenant(tenant, out)
			}
		}
	}
}

func addRawTenant(tenant *hujson.Object, out *registry.Identities) {
	out.Owners = append(out.Owners, foldedStrings(tenant, ownerKey)...)
	for _, spaces := range foldedObjects(tenant, addressSpacesKey) {
		for i := range spaces.Members {
			name, _ := literalName(spaces.Members[i].Name.Value)
			out.Spaces = append(out.Spaces, name)
			if space, ok := spaces.Members[i].Value.Value.(*hujson.Object); ok {
				addRawSpace(space, out)
			}
		}
	}
}

func addRawSpace(space *hujson.Object, out *registry.Identities) {
	out.Owners = append(out.Owners, foldedStrings(space, ownerKey)...)
	addRawSources(space, out)
	for _, sites := range foldedObjects(space, sitesKey) {
		for i := range sites.Members {
			id, _ := literalName(sites.Members[i].Name.Value)
			// A key that is no site ID may be a site written on the wrong side.
			if _, err := registry.NormalizeSiteID(id); err != nil {
				out.Sites = append(out.Sites, id)
			}
			out.Sites = append(out.Sites, rawString(sites.Members[i].Value))
		}
	}
	for _, pools := range foldedObjects(space, subnetPoolsKey) {
		for i := range pools.Members {
			cidr, _ := literalName(pools.Members[i].Name.Value)
			site, owner := rawSubject(pools.Members[i].Value.Pack(), "site")
			out.CIDRs = append(out.CIDRs, cidr)
			out.Sites = append(out.Sites, site)
			out.Owners = append(out.Owners, owner)
		}
	}
}

func foldedObjects(object *hujson.Object, key string) []*hujson.Object {
	var out []*hujson.Object
	for i := range object.Members {
		name, _ := literalName(object.Members[i].Name.Value)
		if child, ok := object.Members[i].Value.Value.(*hujson.Object); ok && strings.EqualFold(name, key) {
			out = append(out, child)
		}
	}
	return out
}

func foldedStrings(object *hujson.Object, key string) []string {
	var out []string
	for i := range object.Members {
		if name, _ := literalName(object.Members[i].Name.Value); strings.EqualFold(name, key) {
			out = append(out, rawString(object.Members[i].Value))
		}
	}
	return out
}

func rawString(value hujson.Value) string {
	var text string
	if err := json.Unmarshal(value.Pack(), &text); err != nil {
		return ""
	}
	return text
}
