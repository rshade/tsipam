package registry

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const (
	// DefaultTenant is the implicit tenant that owns the default space.
	DefaultTenant = "default"
	// DefaultSpace is the default tenant's space of directly routed pools.
	DefaultSpace = "tailnet"

	maxScopeNameLength = 63
)

var scopeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// SpaceRef identifies an address space. The zero value is the default space;
// any other value names both the tenant and the space.
type SpaceRef struct {
	Tenant string
	Name   string
}

// IsDefault reports whether r is the default space.
func (r SpaceRef) IsDefault() bool {
	return r == SpaceRef{}
}

// EventTenant is the tenant an event inside r carries: "" for the default one.
func (r SpaceRef) EventTenant() string {
	if r.Tenant == DefaultTenant {
		return ""
	}
	return r.Tenant
}

// TenantEntry is one stored tenant with its spaces.
type TenantEntry struct {
	ReservationMetadata

	Spaces map[string]SpaceEntry
}

// SpaceEntry is one stored address space. Sites binds each mapped site ID to
// the site its routes serve. Sources holds its live-source declarations, by
// name.
type SpaceEntry struct {
	ReservationMetadata

	Sites   map[string]string
	Pools   map[string]PoolEntry
	Sources map[string]SourceEntry
}

// NormalizeTenantName validates a tenant name. "" is the default tenant.
func NormalizeTenantName(name string) (string, error) {
	if name == "" {
		return DefaultTenant, nil
	}
	if err := checkScopeName("tenant", name); err != nil {
		return "", err
	}
	if name != DefaultTenant && strings.EqualFold(name, DefaultTenant) {
		return "", invalidInput(fmt.Errorf("tenant name %q is reserved; use %q", name, DefaultTenant))
	}
	return name, nil
}

// NormalizeSpaceRef validates a tenant and space. "" selects the default of
// each. Only the default tenant has the default space.
func NormalizeSpaceRef(tenant, space string) (SpaceRef, error) {
	tenant, err := NormalizeTenantName(tenant)
	if err != nil {
		return SpaceRef{}, err
	}
	if space == "" || space == DefaultSpace {
		if tenant == DefaultTenant {
			return SpaceRef{}, nil
		}
		return SpaceRef{}, invalidInput(fmt.Errorf(
			"tenant %q has no %q space; name one of its spaces with --space", tenant, DefaultSpace,
		))
	}
	if err = checkScopeName("space", space); err != nil {
		return SpaceRef{}, err
	}
	if strings.EqualFold(space, DefaultSpace) {
		return SpaceRef{}, invalidInput(fmt.Errorf("space name %q is reserved; use %q", space, DefaultSpace))
	}
	return SpaceRef{Tenant: tenant, Name: space}, nil
}

// ValidateStoredTenantName checks a tenant name a backend read.
func ValidateStoredTenantName(name string) error {
	canonical, err := NormalizeTenantName(name)
	if err != nil {
		return storedStateError(err)
	}
	if canonical != name {
		return errors.New("tenant name must not be empty")
	}
	return nil
}

// ValidateStoredSpaceName checks the name of a named space a backend read.
func ValidateStoredSpaceName(name string) error {
	ref, err := NormalizeSpaceRef(DefaultTenant, name)
	if err != nil {
		return storedStateError(err)
	}
	if ref.IsDefault() {
		return fmt.Errorf("space name %q is reserved", name)
	}
	return nil
}

func checkScopeName(kind, name string) error {
	if len(name) > maxScopeNameLength || !scopeName.MatchString(name) {
		return invalidInput(fmt.Errorf(
			"%s name %q must be 1 to %d ASCII letters, digits, '.', '_', or '-', starting with a letter or digit",
			kind, name, maxScopeNameLength,
		))
	}
	return nil
}
