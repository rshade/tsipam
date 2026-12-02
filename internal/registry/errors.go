package registry

import (
	"errors"
	"fmt"
	"maps"
	"slices"
)

// ErrNotFound is the sentinel for an absent registry. Backends wrap it so
// [errors.Is] matches; the HuJSON backend also matches [os.ErrNotExist] and
// keeps the directory-versus-file message text.
var ErrNotFound = errors.New("registry not found")

// CommitError is a failure while making an Update's mutations durable.
// The ledger adds the operation prefix callers already see.
type CommitError struct {
	Err error
}

func (e *CommitError) Error() string {
	if e == nil || e.Err == nil {
		return "registry commit failed"
	}
	return e.Err.Error()
}

func (e *CommitError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// StoredStateError strips an InvalidInputError marker so a stored-key
// failure is not classified as caller input. Backends that canonicalize
// stored keys use it. Other errors are returned unchanged.
func StoredStateError(err error) error {
	if invalid, ok := errors.AsType[*InvalidInputError](err); ok {
		return invalid.Unwrap()
	}
	return err
}

// NameCollisionError reports a tenant or space name that differs only in case
// from an existing one.
type NameCollisionError struct {
	Kind     string
	Name     string
	Existing string
}

func (e *NameCollisionError) Error() string {
	return fmt.Sprintf("%s %q differs only in case from %q", e.Kind, e.Name, e.Existing)
}

// MappingCollisionError reports a site ID that is already mapped, to another
// space or another site.
type MappingCollisionError struct {
	ID    string
	Space SpaceRef
	Site  string
}

func (e *MappingCollisionError) Error() string {
	return fmt.Sprintf(
		"site ID %s is already mapped to site %q in space %q of tenant %q", e.ID, e.Site, e.Space.Name, e.Space.Tenant,
	)
}

// InvalidTenantError is a tenant that failed validation. Claims holds, by space,
// the site IDs it still maps as far as they could be read, so that a release
// does not leave it a mapping to nothing. Its text is Err's.
type InvalidTenantError struct {
	Err    error
	Claims map[string][]string
}

func (e *InvalidTenantError) Error() string { return e.Err.Error() }

func (e *InvalidTenantError) Unwrap() error { return e.Err }

// ClaimingSpace returns the first space, by name, that claims site ID id.
func (e *InvalidTenantError) ClaimingSpace(id string) (string, bool) {
	for _, space := range slices.Sorted(maps.Keys(e.Claims)) {
		if slices.Contains(e.Claims[space], id) {
			return space, true
		}
	}
	return "", false
}

// InUseError reports a release refused because something depends on it.
type InUseError struct {
	Subject string
	Reason  string
	// Action is what was refused, in the past tense. "" means released.
	Action string
}

func (e *InUseError) Error() string {
	action := e.Action
	if action == "" {
		action = "released"
	}
	return fmt.Sprintf("%s cannot be %s: %s", e.Subject, action, e.Reason)
}

// StaleError reports a write that carried a precondition the stored entry no
// longer meets: the entry changed since the caller read it, or an update's
// entry was removed. Nothing was written.
type StaleError struct {
	Subject string
}

func (e *StaleError) Error() string {
	return fmt.Sprintf("%s changed since it was read", e.Subject)
}
