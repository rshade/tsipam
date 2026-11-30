package hujsonstore

import (
	"errors"
	"fmt"
	"slices"

	"github.com/rshade/tsacl/pkg/policycore/hujsonedit"

	"github.com/rshade/tsipam/internal/registry"
)

var (
	errAbsentTenant = errors.New("tenant does not exist")
	errAbsentSpace  = errors.New("address space does not exist")
	errTenantInUse  = errors.New("tenant has address spaces")
	errSpaceInUse   = errors.New("address space has pools, site mappings, or sources")
)

// metadataObject is the on-file form of a new tenant or space.
type metadataObject struct {
	Owner       string `json:"owner,omitempty"`
	Description string `json:"description,omitempty"`
	Ticket      string `json:"ticket,omitempty"`
	ReservedAt  string `json:"reservedAt,omitempty"`
}

func newMetadataObject(metadata registry.ReservationMetadata) metadataObject {
	return metadataObject{
		Owner:       metadata.Owner,
		Description: metadata.Description,
		Ticket:      metadata.Ticket,
		ReservedAt:  metadata.ReservedAt,
	}
}

func spacePath(ref registry.SpaceRef, more ...string) []string {
	return append([]string{tenantsKey, ref.Tenant, addressSpacesKey, ref.Name}, more...)
}

func (t *bufferTx) Tenants() ([]string, error) {
	return (snapshot{doc: t.doc}).Tenants()
}

func (t *bufferTx) Tenant(name string) (registry.TenantEntry, bool, error) {
	return (snapshot{doc: t.doc}).Tenant(name)
}

func (t *bufferTx) PutTenant(name string, metadata registry.ReservationMetadata) error {
	tenant, err := t.doc.tenant(name)
	if err != nil {
		return err
	}
	if tenant == nil {
		return t.addTenant(name, newMetadataObject(metadata))
	}
	return t.applyTo(name, metadataPatch(tenant.entry.ReservationMetadata, metadata, tenantsKey, name)...)
}

func (t *bufferTx) addTenant(name string, value any) error {
	if !t.doc.tenantsPresent {
		return t.applyTo(name, hujsonedit.PatchAdd(map[string]any{name: value}, tenantsKey))
	}
	return t.applyTo(name, hujsonedit.PatchAdd(value, tenantsKey, name))
}

func (t *bufferTx) DeleteTenant(name string) (bool, error) {
	tenant, err := t.doc.tenant(name)
	if err != nil {
		return false, undeterminedErr("tenant", name, err)
	}
	if tenant == nil {
		return false, nil
	}
	if len(tenant.entry.Spaces) > 0 {
		return false, errTenantInUse
	}
	return removed(t.apply(hujsonedit.PatchRemove(tenantsKey, name)))
}

func (t *bufferTx) PutAddressSpace(ref registry.SpaceRef, metadata registry.ReservationMetadata) error {
	tenant, err := t.doc.tenant(ref.Tenant)
	if err != nil {
		return err
	}
	value := map[string]any{ref.Name: newMetadataObject(metadata)}
	if tenant == nil {
		if ref.Tenant != registry.DefaultTenant {
			return errAbsentTenant
		}
		return t.addTenant(ref.Tenant, map[string]any{addressSpacesKey: value})
	}
	if !tenant.spacesPresent {
		return t.applyTo(ref.Tenant, hujsonedit.PatchAdd(value, tenantsKey, ref.Tenant, addressSpacesKey))
	}
	existing, exists := tenant.entry.Spaces[ref.Name]
	if !exists {
		return t.applyTo(ref.Tenant, hujsonedit.PatchAdd(newMetadataObject(metadata), spacePath(ref)...))
	}
	return t.applyTo(ref.Tenant, metadataPatch(existing.ReservationMetadata, metadata, spacePath(ref)...)...)
}

func (t *bufferTx) DeleteAddressSpace(ref registry.SpaceRef) (bool, error) {
	entry, space, err := t.space(ref)
	if err != nil {
		return false, undeterminedErr("space", ref.Name, err)
	}
	if space == nil {
		return false, nil
	}
	if len(entry.Pools) > 0 || len(entry.Sites) > 0 || len(entry.Sources) > 0 {
		return false, errSpaceInUse
	}
	return removed(t.applyTo(ref.Tenant, hujsonedit.PatchRemove(spacePath(ref)...)))
}

func (t *bufferTx) PutSiteMapping(ref registry.SpaceRef, id, site string) error {
	_, space, err := t.space(ref)
	if err != nil {
		return err
	}
	if space == nil {
		return errAbsentSpace
	}
	if !space.sitesPresent {
		return t.applyTo(ref.Tenant, hujsonedit.PatchAdd(map[string]string{id: site}, spacePath(ref, sitesKey)...))
	}
	return t.applyTo(ref.Tenant, hujsonedit.PatchAdd(site, spacePath(ref, sitesKey, rawKey(space.siteRawKeys, id))...))
}

func (t *bufferTx) DeleteSiteMapping(ref registry.SpaceRef, id string) (bool, error) {
	entry, space, err := t.space(ref)
	if err != nil {
		return false, undeterminedErr("site mapping", id, err)
	}
	if _, exists := entry.Sites[id]; !exists {
		return false, nil
	}
	path := spacePath(ref, sitesKey, rawKey(space.siteRawKeys, id))
	return removed(t.applyTo(ref.Tenant, hujsonedit.PatchRemove(path...)))
}

func (t *bufferTx) putSpacePool(ref registry.SpaceRef, cidr string, entry registry.PoolEntry) error {
	_, space, err := t.space(ref)
	if err != nil {
		return err
	}
	if space == nil {
		return errAbsentSpace
	}
	if !space.poolsPresent {
		value := map[string]registry.PoolEntry{cidr: entry}
		return t.applyTo(ref.Tenant, hujsonedit.PatchAdd(value, spacePath(ref, subnetPoolsKey)...))
	}
	path := spacePath(ref, subnetPoolsKey, rawKey(space.poolRawKeys, cidr))
	return t.applyTo(ref.Tenant, hujsonedit.PatchAdd(entry, path...))
}

// deleteSpacePool does not attempt the raw-key repair of the top-level maps: a
// release inside a tenant that cannot be read fails closed.
func (t *bufferTx) deleteSpacePool(ref registry.SpaceRef, cidr string) (bool, error) {
	entry, space, err := t.space(ref)
	if err != nil {
		return false, undeterminedErr("subnet CIDR", cidr, err)
	}
	if _, exists := entry.Pools[cidr]; !exists {
		return false, nil
	}
	path := spacePath(ref, subnetPoolsKey, rawKey(space.poolRawKeys, cidr))
	return removed(t.applyTo(ref.Tenant, hujsonedit.PatchRemove(path...)))
}

// space returns a space of a valid tenant, with a nil spaceDoc when absent.
func (t *bufferTx) space(ref registry.SpaceRef) (registry.SpaceEntry, *spaceDoc, error) {
	tenant, err := t.doc.tenant(ref.Tenant)
	if err != nil || tenant == nil {
		return registry.SpaceEntry{}, nil, err
	}
	return tenant.entry.Spaces[ref.Name], tenant.spaces[ref.Name], nil
}

// applyTo applies ops, and refuses a result that makes the tenant invalid.
func (t *bufferTx) applyTo(tenant string, ops ...hujsonedit.PatchOperation) error {
	if len(ops) == 0 {
		return nil
	}
	before := *t
	if err := t.apply(ops...); err != nil {
		return err
	}
	if _, err := t.doc.tenant(tenant); err != nil {
		*t = before
		return err
	}
	return nil
}

// metadataPatch changes only the fields that differ, so that unknown fields
// and comments beside them survive.
func metadataPatch(
	existing, wanted registry.ReservationMetadata, path ...string,
) []hujsonedit.PatchOperation {
	var ops []hujsonedit.PatchOperation
	before, after := metadataFields(&existing), metadataFields(&wanted)
	for _, key := range metadataKeys() {
		field := append(slices.Clone(path), key)
		switch {
		case *before[key] == *after[key]:
		case *after[key] == "":
			ops = append(ops, hujsonedit.PatchRemove(field...))
		default:
			ops = append(ops, hujsonedit.PatchAdd(*after[key], field...))
		}
	}
	return ops
}

func rawKey(rawKeys map[string]string, key string) string {
	if raw, exists := rawKeys[key]; exists {
		return raw
	}
	return key
}

func undeterminedErr(kind, key string, cause error) error {
	return fmt.Errorf("cannot determine whether %s %s is reserved: %w", kind, key, cause)
}

func removed(err error) (bool, error) {
	return err == nil, err
}
