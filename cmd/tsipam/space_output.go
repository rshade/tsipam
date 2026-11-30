package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/rshade/tsacl/pkg/policycore/sanitize"

	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/addrplan"
	"github.com/rshade/tsipam/internal/registry"
)

// scopeOutput names the address space of a result. Both fields are absent for
// the default tenant's tailnet space.
type scopeOutput struct {
	Tenant string `json:"tenant,omitempty"`
	Space  string `json:"space,omitempty"`
}

func scopeFrom(tenant, space *string) scopeOutput {
	return scopeOutput{Tenant: stringValue(tenant), Space: stringValue(space)}
}

// phrase is the words a message adds for a named space.
func (o scopeOutput) phrase() string {
	switch {
	case o.Space == "":
		return ""
	case o.Tenant == "":
		return fmt.Sprintf(" in space %q", o.Space)
	default:
		return fmt.Sprintf(" in space %q of tenant %q", o.Space, o.Tenant)
	}
}

func (o scopeOutput) sanitized(output *sanitize.Sanitizer) scopeOutput {
	return scopeOutput{Tenant: sanitizeTenant(o.Tenant, output), Space: output.Value(kindSpace, o.Space)}
}

// sanitizeTenant leaves the implicit tenant visible: its name is tsipam's own.
func sanitizeTenant(name string, output *sanitize.Sanitizer) string {
	if name == registry.DefaultTenant {
		return name
	}
	return output.Value(kindTenant, name)
}

// mappingOutput is a pool's or route's 4via6 identity.
type mappingOutput struct {
	Label  string `json:"label"`
	SiteID string `json:"site_id"`
	Site   string `json:"site"`
	CIDR   string `json:"cidr"`
	Route  string `json:"route"`
}

func mappingsFrom(mappings []*ipam.ViaMapping) []mappingOutput {
	if len(mappings) == 0 {
		return nil
	}
	out := make([]mappingOutput, len(mappings))
	for index, mapping := range mappings {
		out[index] = mappingOutput{
			Label: mapping.Label, SiteID: mapping.SiteID, Site: mapping.Site, CIDR: mapping.CIDR, Route: mapping.Route,
		}
	}
	return out
}

// sanitizeMappings rebuilds each label from its sanitized parts, so that it
// still lines up with the site and cidr fields beside it.
func sanitizeMappings(mappings []mappingOutput, output *sanitize.Sanitizer) []mappingOutput {
	if mappings == nil {
		return nil
	}
	out := make([]mappingOutput, len(mappings))
	for index, mapping := range mappings {
		site := output.Value(kindSite, mapping.Site)
		cidr := output.Value(kindCIDR, mapping.CIDR)
		out[index] = mappingOutput{
			Label: addrplan.Label(mapping.SiteID, site, cidr), SiteID: mapping.SiteID, Site: site, CIDR: cidr,
			Route: output.Value(kindCIDR, mapping.Route),
		}
	}
	return out
}

func formatMappings(mappings []mappingOutput) string {
	parts := make([]string, len(mappings))
	for index, mapping := range mappings {
		parts[index] = mapping.Label + " via=" + mapping.Route
	}
	return strings.Join(parts, " ")
}

type tenantOutput struct {
	reservationMetadataOutput

	Name       string `json:"name"`
	SpaceCount int    `json:"space_count"`
}

type spaceMappingOutput struct {
	SiteID    string `json:"site_id"`
	Site      string `json:"site"`
	PoolCount int    `json:"pool_count"`
}

type spaceOutput struct {
	reservationMetadataOutput

	Tenant    string               `json:"tenant,omitempty"`
	Name      string               `json:"name"`
	PoolCount int                  `json:"pool_count"`
	Mappings  []spaceMappingOutput `json:"mappings"`
}

func renderTenants(writer io.Writer, entries []tenantOutput) error {
	for _, entry := range entries {
		target := fmt.Sprintf("spaces=%d", entry.SpaceCount)
		if err := renderReservationLine(writer, entry.Name, target, entry.reservationMetadataOutput); err != nil {
			return err
		}
	}
	return nil
}

// renderSpaces writes name, pool count, and mappings. A mapping is
// <site ID>:<site>(<IPv4 pools of the site>).
func renderSpaces(writer io.Writer, entries []spaceOutput) error {
	for _, entry := range entries {
		mappings := make([]string, len(entry.Mappings))
		for index, mapping := range entry.Mappings {
			mappings[index] = fmt.Sprintf("%s:%s(%d)", mapping.SiteID, mapping.Site, mapping.PoolCount)
		}
		maps := absentColumn
		if len(mappings) > 0 {
			maps = strings.Join(mappings, ",")
		}
		target := fmt.Sprintf("pools=%d\tmaps=%s", entry.PoolCount, maps)
		if err := renderReservationLine(writer, entry.Name, target, entry.reservationMetadataOutput); err != nil {
			return err
		}
	}
	return nil
}

func registerScope(scope scopeOutput, output *sanitize.Sanitizer) {
	scope.sanitized(output)
}

func registerSpaceIdentities(input *outputEnvelope, output *sanitize.Sanitizer) {
	registerScope(input.scopeOutput, output)
	sanitizeMappings(input.Mappings, output)
	if input.Tenants != nil {
		sanitizeTenants(*input.Tenants, output)
	}
	if input.Spaces != nil {
		sanitizeSpaces(*input.Spaces, output)
	}
}

// sanitizeScopeLists copies input's tenant and space lists into result, sanitized.
func sanitizeScopeLists(input, result *outputEnvelope, output *sanitize.Sanitizer) {
	if input.Tenants != nil {
		entries := sanitizeTenants(*input.Tenants, output)
		result.Tenants = &entries
	}
	if input.Spaces != nil {
		entries := sanitizeSpaces(*input.Spaces, output)
		result.Spaces = &entries
	}
}

func sanitizeTenants(entries []tenantOutput, output *sanitize.Sanitizer) []tenantOutput {
	out := make([]tenantOutput, len(entries))
	for index, entry := range entries {
		out[index] = tenantOutput{
			Name: sanitizeTenant(entry.Name, output), SpaceCount: entry.SpaceCount,
			reservationMetadataOutput: sanitizeMetadata(entry.reservationMetadataOutput, output),
		}
	}
	return out
}

func sanitizeSpaces(entries []spaceOutput, output *sanitize.Sanitizer) []spaceOutput {
	out := make([]spaceOutput, len(entries))
	for index, entry := range entries {
		out[index] = spaceOutput{
			Tenant: sanitizeTenant(entry.Tenant, output), Name: output.Value(kindSpace, entry.Name),
			PoolCount: entry.PoolCount, Mappings: make([]spaceMappingOutput, len(entry.Mappings)),
			reservationMetadataOutput: sanitizeMetadata(entry.reservationMetadataOutput, output),
		}
		for mappingIndex, mapping := range entry.Mappings {
			out[index].Mappings[mappingIndex] = spaceMappingOutput{
				SiteID: mapping.SiteID, Site: output.Value(kindSite, mapping.Site), PoolCount: mapping.PoolCount,
			}
		}
	}
	return out
}
