package hujsonstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/tailscale/hujson"

	"github.com/rshade/tsipam/internal/registry"
)

// tenantDoc is one tenant of the document. An invalid tenant keeps only err.
type tenantDoc struct {
	entry registry.TenantEntry
	err   error
	// claims is, for a tenant that failed to load, the site IDs its spaces still
	// map, by space name: they keep another tenant from mapping the same ID.
	claims        map[string][]string
	spacesPresent bool
	spaces        map[string]*spaceDoc
}

// spaceDoc is the file bookkeeping of one space: which of its maps exist, and
// the spellings of their keys.
type spaceDoc struct {
	sitesPresent   bool
	poolsPresent   bool
	sourcesPresent bool
	siteRawKeys    map[string]string
	poolRawKeys    map[string]string
}

func (doc *document) loadTenants(object *hujson.Object) {
	tenants, err := tenantsObject(object)
	if err != nil {
		doc.tenantsErr = fmt.Errorf(decodingRegistryPrefix, err)
		return
	}
	if tenants == nil {
		return
	}
	doc.tenantsPresent = true
	if err = checkNames(tenants, "tenant", registry.ValidateStoredTenantName); err != nil {
		doc.tenantsErr = fmt.Errorf(decodingRegistryPrefix, err)
		return
	}
	doc.tenants = make(map[string]*tenantDoc, len(tenants.Members))
	for i := range tenants.Members {
		name, _ := literalName(tenants.Members[i].Name.Value)
		tenant, loadErr := loadTenant(tenants.Members[i].Value)
		if loadErr != nil {
			claims := claimedSiteIDs(tenants.Members[i].Value)
			tenant = &tenantDoc{
				err: &registry.InvalidTenantError{
					Err:    fmt.Errorf(decodingRegistryPrefix, fmt.Errorf("tenant %q: %w", name, loadErr)),
					Claims: claims,
				},
				claims: claims,
			}
		}
		doc.tenants[name] = tenant
	}
	doc.rejectRepeatedSiteIDs()
}

func tenantsObject(object *hujson.Object) (*hujson.Object, error) {
	idx, err := memberIndex(object, tenantsKey)
	if err != nil || idx < 0 {
		return nil, err
	}
	return childObject(object.Members[idx].Value, tenantsKey)
}

// childObject returns the object at value, or nil when it is null.
func childObject(value hujson.Value, key string) (*hujson.Object, error) {
	child, ok := value.Value.(*hujson.Object)
	if ok {
		return child, nil
	}
	if hujsonNull(value) {
		return nil, nil //nolint:nilnil // null is an absent map, not an error
	}
	return nil, fmt.Errorf("%q must be an object or null", key)
}

// checkNames rejects names that are invalid, repeated, or differ only in case.
func checkNames(object *hujson.Object, kind string, validate func(string) error) error {
	seen := make(map[string]string, len(object.Members))
	for i := range object.Members {
		name, _ := literalName(object.Members[i].Name.Value)
		if err := validate(name); err != nil {
			return fmt.Errorf("invalid %s key %q: %w", kind, name, err)
		}
		folded := strings.ToLower(name)
		if first, duplicate := seen[folded]; duplicate {
			return fmt.Errorf("%s is defined twice, as %q and %q", kind, first, name)
		}
		seen[folded] = name
	}
	return nil
}

// fields returns the members of object named in known. Other members are left
// alone, except a misspelling of a known one, which would be read as absent.
func fields(object *hujson.Object, known ...string) (map[string]hujson.Value, error) {
	out := make(map[string]hujson.Value, len(known))
	for _, key := range known {
		for i := range object.Members {
			name, _ := literalName(object.Members[i].Name.Value)
			if !strings.EqualFold(name, key) {
				continue
			}
			if name != key {
				return nil, fmt.Errorf("key %q must be spelled %q", name, key)
			}
			if _, duplicate := out[key]; duplicate {
				return nil, fmt.Errorf("duplicate key %q", key)
			}
			out[key] = object.Members[i].Value
		}
	}
	return out, nil
}

func loadTenant(value hujson.Value) (*tenantDoc, error) {
	object, ok := value.Value.(*hujson.Object)
	if !ok {
		return nil, errors.New("tenant must be an object")
	}
	members, err := fields(object, append(metadataKeys(), addressSpacesKey)...)
	if err != nil {
		return nil, err
	}
	tenant := &tenantDoc{
		entry:  registry.TenantEntry{Spaces: map[string]registry.SpaceEntry{}},
		spaces: map[string]*spaceDoc{},
	}
	if tenant.entry.ReservationMetadata, err = loadMetadata(members); err != nil {
		return nil, err
	}
	spaces, exists := members[addressSpacesKey]
	if !exists {
		return tenant, nil
	}
	return tenant, tenant.loadSpaces(spaces)
}

func (tenant *tenantDoc) loadSpaces(value hujson.Value) error {
	object, err := childObject(value, addressSpacesKey)
	if err != nil || object == nil {
		return err
	}
	tenant.spacesPresent = true
	if err = checkNames(object, "space", registry.ValidateStoredSpaceName); err != nil {
		return err
	}
	for i := range object.Members {
		name, _ := literalName(object.Members[i].Name.Value)
		entry, space, loadErr := loadSpace(object.Members[i].Value)
		if loadErr != nil {
			return fmt.Errorf("space %q: %w", name, loadErr)
		}
		tenant.entry.Spaces[name] = entry
		tenant.spaces[name] = space
	}
	return nil
}

func loadSpace(value hujson.Value) (registry.SpaceEntry, *spaceDoc, error) {
	var entry registry.SpaceEntry
	object, ok := value.Value.(*hujson.Object)
	if !ok {
		return entry, nil, errors.New("space must be an object")
	}
	members, err := fields(object, append(metadataKeys(), sitesKey, subnetPoolsKey, sourcesKey)...)
	if err != nil {
		return entry, nil, err
	}
	if entry.ReservationMetadata, err = loadMetadata(members); err != nil {
		return entry, nil, err
	}
	space := &spaceDoc{}
	if sites, exists := members[sitesKey]; exists {
		if entry.Sites, err = space.loadSites(sites); err != nil {
			return entry, nil, err
		}
	}
	if pools, exists := members[subnetPoolsKey]; exists {
		if entry.Pools, err = space.loadPools(pools); err != nil {
			return entry, nil, err
		}
	}
	if declared, exists := members[sourcesKey]; exists {
		if entry.Sources, err = space.loadSources(declared); err != nil {
			return entry, nil, err
		}
	}
	return entry, space, nil
}

func (space *spaceDoc) loadSites(value hujson.Value) (map[string]string, error) {
	object, err := childObject(value, sitesKey)
	if err != nil || object == nil {
		return nil, err
	}
	space.sitesPresent = true
	space.siteRawKeys = make(map[string]string, len(object.Members))
	sites := make(map[string]string, len(object.Members))
	for i := range object.Members {
		rawID, _ := literalName(object.Members[i].Name.Value)
		id, normErr := registry.NormalizeSiteID(rawID)
		if normErr != nil {
			return nil, fmt.Errorf("invalid site ID key %q: %w", rawID, registry.StoredStateError(normErr))
		}
		if firstRaw, duplicate := space.siteRawKeys[id]; duplicate {
			return nil, fmt.Errorf("site ID %s is mapped twice, as %q and %q", id, firstRaw, rawID)
		}
		var site string
		if err = json.Unmarshal(object.Members[i].Value.Pack(), &site); err != nil {
			return nil, fmt.Errorf("site of site ID %s must be a string: %w", id, err)
		}
		if site, normErr = registry.NormalizeSiteName(site); normErr != nil {
			return nil, fmt.Errorf("site ID %s: %w", id, registry.StoredStateError(normErr))
		}
		sites[id] = site
		space.siteRawKeys[id] = rawID
	}
	return sites, nil
}

func (space *spaceDoc) loadPools(value hujson.Value) (map[string]registry.PoolEntry, error) {
	object, err := childObject(value, subnetPoolsKey)
	if err != nil || object == nil {
		return nil, err
	}
	space.poolsPresent = true
	if err = duplicateKey(object, subnetPoolsKey); err != nil {
		return nil, err
	}
	var raw map[string]registry.PoolEntry
	if err = json.Unmarshal(value.Pack(), &raw); err != nil {
		return nil, fmt.Errorf("%q: %w", subnetPoolsKey, err)
	}
	pools, rawKeys, err := canonicalizeSubnetPools(raw)
	space.poolRawKeys = rawKeys
	return pools, err
}

func loadMetadata(members map[string]hujson.Value) (registry.ReservationMetadata, error) {
	var metadata registry.ReservationMetadata
	for key, target := range metadataFields(&metadata) {
		value, exists := members[key]
		if !exists {
			continue
		}
		if err := json.Unmarshal(value.Pack(), target); err != nil {
			return metadata, fmt.Errorf("%q must be a string: %w", key, err)
		}
	}
	return metadata, registry.StoredStateError(registry.ValidateStoredReservationMetadata(metadata))
}

func metadataKeys() []string {
	return []string{ownerKey, descriptionKey, ticketKey, reservedAtKey}
}

func metadataFields(metadata *registry.ReservationMetadata) map[string]*string {
	return map[string]*string{
		ownerKey:       &metadata.Owner,
		descriptionKey: &metadata.Description,
		ticketKey:      &metadata.Ticket,
		reservedAtKey:  &metadata.ReservedAt,
	}
}

// rejectRepeatedSiteIDs makes every tenant that maps a site ID another space
// also maps invalid: neither mapping can be trusted. A tenant that failed to
// load still counts with the IDs it claims.
func (doc *document) rejectRepeatedSiteIDs() {
	owners := map[string][]registry.SpaceRef{}
	for _, tenantName := range slices.Sorted(maps.Keys(doc.tenants)) {
		spaces := doc.tenants[tenantName].siteIDsBySpace()
		for _, spaceName := range slices.Sorted(maps.Keys(spaces)) {
			for _, id := range spaces[spaceName] {
				owners[id] = append(owners[id], registry.SpaceRef{Tenant: tenantName, Name: spaceName})
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(owners)) {
		refs := owners[id]
		if len(refs) < 2 { //nolint:mnd // one owner is the valid case
			continue
		}
		err := fmt.Errorf(decodingRegistryPrefix, fmt.Errorf(
			"site ID %s is mapped by space %q of tenant %q and by space %q of tenant %q",
			id, refs[0].Name, refs[0].Tenant, refs[1].Name, refs[1].Tenant,
		))
		for _, ref := range refs {
			if tenant := doc.tenants[ref.Tenant]; tenant.err == nil {
				tenant.claims = tenant.siteIDsBySpace()
				tenant.err = &registry.InvalidTenantError{Err: err, Claims: tenant.claims}
			}
		}
	}
}

// allTenantsError is the error of the first invalid tenant.
func (doc *document) allTenantsError() error {
	if doc.tenantsErr != nil {
		return doc.tenantsErr
	}
	for _, name := range slices.Sorted(maps.Keys(doc.tenants)) {
		if err := doc.tenants[name].err; err != nil {
			return err
		}
	}
	return nil
}

// tenant returns a valid tenant, or nil when it is absent.
func (doc *document) tenant(name string) (*tenantDoc, error) {
	if doc.tenantsErr != nil {
		return nil, doc.tenantsErr
	}
	tenant, exists := doc.tenants[name]
	if !exists {
		return nil, nil //nolint:nilnil // absent is an answer, not an error
	}
	return tenant, tenant.err
}

func (s snapshot) Tenants() ([]string, error) {
	if s.doc.tenantsErr != nil {
		return nil, s.doc.tenantsErr
	}
	return slices.Sorted(maps.Keys(s.doc.tenants)), nil
}

func (s snapshot) Tenant(name string) (registry.TenantEntry, bool, error) {
	tenant, err := s.doc.tenant(name)
	if err != nil || tenant == nil {
		return registry.TenantEntry{}, false, err
	}
	return tenant.entry, true, nil
}

func (s snapshot) spacePools(ref registry.SpaceRef) (map[string]registry.PoolEntry, error) {
	tenant, err := s.doc.tenant(ref.Tenant)
	if err != nil || tenant == nil {
		return nil, err
	}
	return tenant.entry.Spaces[ref.Name].Pools, nil
}

// siteIDsBySpace lists the site IDs each space of tenant maps, in ID order.
func (tenant *tenantDoc) siteIDsBySpace() map[string][]string {
	if tenant.err != nil {
		return tenant.claims
	}
	spaces := make(map[string][]string, len(tenant.entry.Spaces))
	for name, space := range tenant.entry.Spaces {
		spaces[name] = slices.Sorted(maps.Keys(space.Sites))
	}
	return spaces
}

// claimedSiteIDs reads, as far as it can, the site IDs the spaces of a tenant
// that failed to load map. Anything that does not parse is skipped: the tenant
// is invalid already, and only a readable ID can collide with another.
func claimedSiteIDs(value hujson.Value) map[string][]string {
	tenant, ok := value.Value.(*hujson.Object)
	if !ok {
		return nil
	}
	spaces := memberObject(tenant, addressSpacesKey)
	if spaces == nil {
		return nil
	}
	claims := map[string][]string{}
	for i := range spaces.Members {
		spaceName, _ := literalName(spaces.Members[i].Name.Value)
		space, isObject := spaces.Members[i].Value.Value.(*hujson.Object)
		if !isObject {
			continue
		}
		sites := memberObject(space, sitesKey)
		if sites == nil {
			continue
		}
		ids := map[string]bool{}
		for j := range sites.Members {
			rawID, _ := literalName(sites.Members[j].Name.Value)
			if id, err := registry.NormalizeSiteID(rawID); err == nil {
				ids[id] = true
			}
		}
		if len(ids) > 0 {
			claims[spaceName] = slices.Sorted(maps.Keys(ids))
		}
	}
	return claims
}

// memberObject is the object under key in object, or nil when it is absent or
// not an object.
func memberObject(object *hujson.Object, key string) *hujson.Object {
	idx, err := memberIndex(object, key)
	if err != nil || idx < 0 {
		return nil
	}
	child, _ := object.Members[idx].Value.Value.(*hujson.Object)
	return child
}
