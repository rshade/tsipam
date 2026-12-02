package registry

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

// MetadataField names a metadata field an update can clear.
type MetadataField string

// The fields an update can clear.
const (
	FieldOwner       MetadataField = "owner"
	FieldDescription MetadataField = "description"
	FieldTicket      MetadataField = "ticket"
	FieldReservedAt  MetadataField = "reserved_at"
)

// MetadataChange is what an update does to an entry's metadata: it sets each
// non-empty field of Set, clears each field of Clear, and keeps the rest.
type MetadataChange struct {
	Set   ReservationMetadata
	Clear []MetadataField
}

func (c MetadataChange) clears(field MetadataField) bool {
	return slices.Contains(c.Clear, field)
}

func (c MetadataChange) isZero() bool {
	return c.Set.isZero() && len(c.Clear) == 0
}

// normalize validates the change as caller input: Set as a reserve validates its
// metadata, every cleared name is a field, and no field is both set and cleared.
func (c MetadataChange) normalize() (MetadataChange, error) {
	set, err := normalizeMetadata(c.Set)
	if err != nil {
		return MetadataChange{}, err
	}
	var cleared []MetadataField
	for _, field := range c.Clear {
		if !isField(field) {
			return MetadataChange{}, invalidInput(fmt.Errorf(
				"cannot clear %q; the fields are owner, description, ticket, and reserved_at", string(field),
			))
		}
		if !slices.Contains(cleared, field) {
			cleared = append(cleared, field)
		}
	}
	for _, field := range cleared {
		if *metadataField(&set, field) != "" {
			return MetadataChange{}, invalidInput(fmt.Errorf("%s cannot be both set and cleared", string(field)))
		}
	}
	return MetadataChange{Set: set, Clear: cleared}, nil
}

func isField(field MetadataField) bool {
	switch field {
	case FieldOwner, FieldDescription, FieldTicket, FieldReservedAt:
		return true
	}
	return false
}

func metadataField(m *ReservationMetadata, field MetadataField) *string {
	switch field {
	case FieldOwner:
		return &m.Owner
	case FieldDescription:
		return &m.Description
	case FieldTicket:
		return &m.Ticket
	case FieldReservedAt:
	}
	return &m.ReservedAt
}

// apply returns existing with the change made. An update that introduces an
// owner, description, or ticket stamps the current time when the entry has no
// reserved-at, unless the update supplied or cleared one. It never overwrites
// or removes a stored reserved-at otherwise.
func (c MetadataChange) apply(existing ReservationMetadata, now func() time.Time) ReservationMetadata {
	merged := mergeMetadataInto(existing, c.Set)
	for _, field := range c.Clear {
		*metadataField(&merged, field) = ""
	}
	if c.clears(FieldReservedAt) {
		return merged
	}
	return stampReservedAt(c.Set, merged, now)
}

// refuseTicket refuses a change to a pool's ticket. Allocation replay matches a
// pool on its site and ticket, so a pool keeps both.
func (c MetadataChange) refuseTicket() error {
	if c.Set.Ticket != "" || c.clears(FieldTicket) {
		return invalidInput(errors.New(
			"a pool's ticket does not change; release the pool and reserve it again to change its site or ticket",
		))
	}
	return nil
}

// nothingToChange is the refusal of an update that changes nothing.
func nothingToChange() error {
	return invalidInput(errors.New("nothing to update: give a value to set or a field to clear"))
}

// absent is the answer to an update of a key that is not reserved: stale when
// the caller held a precondition on it, invalid input otherwise.
func absent(subject, ifMatch string) error {
	if ifMatch != "" {
		return &StaleError{Subject: subject}
	}
	return invalidInput(fmt.Errorf("%s is not reserved", subject))
}

// scopeExists reports whether the space a precondition names is still there. It
// is false for a tenant or space that was removed, which for a caller that holds
// a precondition is a change, not a mistake.
func scopeExists(snap Snapshot, space SpaceRef) (bool, error) {
	if space.IsDefault() {
		return true, nil
	}
	tenant, _, err := snap.Tenant(space.Tenant)
	if err != nil {
		return false, err
	}
	_, found := tenant.Spaces[space.Name]
	return found, nil
}

// matches refuses a stored entry whose fingerprint differs from the caller's.
// An empty ifMatch means the caller holds no precondition.
func matches(ifMatch, stored, subject string) error {
	if ifMatch != "" && ifMatch != stored {
		return &StaleError{Subject: subject}
	}
	return nil
}

// scopeGone reports that a removal's precondition names a space that is no
// longer there: the removal is then already done. Without a precondition it
// reports false, and the usual refusal of a space that does not exist applies.
func scopeGone(tx Tx, space SpaceRef, ifMatch string) (bool, error) {
	if ifMatch == "" {
		return false, nil
	}
	present, err := scopeExists(tx, space)
	return !present && err == nil, err
}

// matchPool refuses a stored pool whose fingerprint is not ifMatch.
func matchPool(tx Tx, space SpaceRef, cidr, ifMatch string) error {
	if ifMatch == "" {
		return nil
	}
	pools, err := tx.SubnetPools(space)
	if err != nil {
		return err
	}
	existing, exists := pools[cidr]
	if !exists {
		return nil
	}
	return matches(ifMatch, SubnetPoolFingerprint(space, cidr, existing), "subnet CIDR "+cidr)
}

// matchMapping refuses a stored site mapping whose fingerprint is not ifMatch.
func matchMapping(tx Tx, space SpaceRef, id, ifMatch string) error {
	if ifMatch == "" {
		return nil
	}
	tenant, _, err := tx.Tenant(space.Tenant)
	if err != nil {
		return err
	}
	site, mapped := tenant.Spaces[space.Name].Sites[id]
	if !mapped {
		return nil
	}
	return matches(ifMatch, SiteMappingFingerprint(space, id, site), "site mapping "+id)
}

// matchSource refuses a stored source whose fingerprint is not ifMatch.
func matchSource(tx Tx, space SpaceRef, name, ifMatch string) error {
	if ifMatch == "" {
		return nil
	}
	tenant, _, err := tx.Tenant(space.Tenant)
	if err != nil {
		return err
	}
	source, declared := tenant.Spaces[space.Name].Sources[name]
	if !declared {
		return nil
	}
	return matches(ifMatch, SourceFingerprint(space, name, source), "source "+name)
}
