package main

import (
	"github.com/spf13/cobra"

	"github.com/rshade/tsacl/pkg/policycore/sanitize"

	"github.com/rshade/tsipam/internal/registry"
)

const (
	tenantFlag = "tenant"
	spaceFlag  = "space"
	usageFlag  = "usage"
)

// scopeFlags selects an address space. Empty values select the default tenant
// and its tailnet space.
type scopeFlags struct {
	tenant string
	space  string
}

func addTenantFlag(cmd *cobra.Command, flags *scopeFlags) {
	cmd.Flags().StringVar(&flags.tenant, tenantFlag, "", "tenant that owns the address space (default \"default\")")
}

func addScopeFlags(cmd *cobra.Command, flags *scopeFlags) {
	addTenantFlag(cmd, flags)
	cmd.Flags().StringVar(&flags.space, spaceFlag, "",
		"address space (default \"tailnet\"; required with a named tenant)")
}

func addUsageFlag(cmd *cobra.Command, usage *string) {
	cmd.Flags().StringVar(usage, usageFlag, "",
		"routed, or external for space no tailnet route may use (omitted keeps the stored usage)")
}

// resolve registers the selection for the error sweep and validates it.
func (f scopeFlags) resolve(sanitizer *sanitize.Sanitizer) (registry.SpaceRef, error) {
	f.register(sanitizer)
	return registry.NormalizeSpaceRef(f.tenant, f.space)
}

// resolveTenant is resolve for a command that takes no space flag.
func (f scopeFlags) resolveTenant(sanitizer *sanitize.Sanitizer) (string, error) {
	f.register(sanitizer)
	return registry.NormalizeTenantName(f.tenant)
}

func (f scopeFlags) register(sanitizer *sanitize.Sanitizer) {
	if f.tenant != registry.DefaultTenant {
		registerSweepValue(sanitizer, kindTenant, f.tenant)
	}
	if f.space != registry.DefaultSpace {
		registerSweepValue(sanitizer, kindSpace, f.space)
	}
}

// tenantPointer is the tenant attribute of a payload: absent for the default.
func tenantPointer(ref registry.SpaceRef) *string {
	return optionalString(ref.EventTenant())
}

// spacePointer is the space attribute of a payload: absent for the default.
func spacePointer(ref registry.SpaceRef) *string {
	return optionalString(ref.Name)
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
