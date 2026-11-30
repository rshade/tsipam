package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/rshade/tsacl/pkg/policycore/sanitize"

	ipam "github.com/rshade/tsipam/gen/ipam"
)

// The entry kinds that sanitization treats specially. They are the API's
// values, and must match the ones internal/planner reports.
const (
	comparisonKindSiteID         = "site_id"
	comparisonKindServiceAddress = "service_address"
	originSources                = "sources"
	excludedSourcesPrefix        = "sources:"
	excludedUDPPort              = "udp_port"
)

type comparisonEntryOutput struct {
	scopeOutput

	Kind     string          `json:"kind"`
	State    string          `json:"state"`
	Key      string          `json:"key"`
	Expected string          `json:"expected,omitempty"`
	Observed []string        `json:"observed"`
	Routes   []string        `json:"routes"`
	Mappings []mappingOutput `json:"mappings,omitempty"`
	Origin   string          `json:"origin,omitempty"`
}

type comparisonOutput struct {
	LiveTailnet string                  `json:"live_tailnet"`
	DriftCount  int                     `json:"drift_count"`
	Entries     []comparisonEntryOutput `json:"entries"`
	Excluded    []string                `json:"excluded"`
}

func comparisonEnvelope(command, tailnet string, report *ipam.ComparisonReport) *outputEnvelope {
	status := statusOK
	if report.DriftCount > 0 {
		status = statusDrift
	}
	result := newOutput(command, status, fmt.Sprintf("found %d allocation drift(s)", report.DriftCount), tailnet)
	comparison := &comparisonOutput{
		LiveTailnet: report.LiveTailnet, DriftCount: report.DriftCount, Excluded: report.Excluded,
		Entries: make([]comparisonEntryOutput, len(report.Entries)),
	}
	for index, entry := range report.Entries {
		comparison.Entries[index] = comparisonEntryOutput{
			scopeOutput: scopeFrom(entry.Tenant, entry.Space), Kind: entry.Kind, State: entry.State, Key: entry.Key,
			Observed: append([]string{}, entry.Observed...), Routes: append([]string{}, entry.Routes...),
			Mappings: mappingsFrom(entry.Mappings),
		}
		if entry.Origin != nil {
			comparison.Entries[index].Origin = *entry.Origin
		}
		if entry.Expected != nil {
			comparison.Entries[index].Expected = *entry.Expected
		}
	}
	result.Comparison = comparison
	return result
}

func renderComparison(writer io.Writer, tailnet string, report *comparisonOutput) error {
	if _, err := fmt.Fprintf(writer, "registry=%+q live_tailnet=%+q\n", tailnet, report.LiveTailnet); err != nil {
		return err
	}
	for _, entry := range report.Entries {
		if _, err := fmt.Fprintf(writer, "%s\t%s\t%s\texpected=%+q\tobserved=%+q\troutes=%+q%s\n",
			entry.Kind, entry.State, entry.Key, entry.Expected, entry.Observed, entry.Routes,
			comparisonColumns(entry.scopeOutput, entry.Mappings, entry.Origin)); err != nil {
			return err
		}
	}
	reason := "no live counterpart"
	if len(report.Excluded) != 1 || report.Excluded[0] != excludedUDPPort {
		reason = "not compared"
	}
	_, err := fmt.Fprintf(writer, "drift_count=%d excluded=%s (%s)\n",
		report.DriftCount, strings.Join(report.Excluded, ","), reason)
	return err
}

// comparisonColumns appends a named space's tenant and space, a row's 4via6
// labels, and the origin of a row compared with sources, as tab-separated
// columns. A default-space tailnet row without mappings gets none, so its line
// keeps its bytes.
func comparisonColumns(scope scopeOutput, mappings []mappingOutput, origin string) string {
	var columns strings.Builder
	if scope.Tenant != "" {
		fmt.Fprintf(&columns, "\ttenant=%+q", scope.Tenant)
	}
	if scope.Space != "" {
		fmt.Fprintf(&columns, "\tspace=%+q", scope.Space)
	}
	if len(mappings) > 0 {
		labels := make([]string, len(mappings))
		for index, mapping := range mappings {
			labels[index] = mapping.Label
		}
		fmt.Fprintf(&columns, "\tmappings=%+q", labels)
	}
	if origin != "" {
		fmt.Fprintf(&columns, "\torigin=%s", origin)
	}
	return columns.String()
}

func sanitizeComparison(input *comparisonOutput, output *sanitize.Sanitizer) *comparisonOutput {
	if input == nil {
		return nil
	}
	result := &comparisonOutput{
		LiveTailnet: output.Value(kindTailnet, input.LiveTailnet), DriftCount: input.DriftCount,
		Excluded: sanitizeExcluded(input.Excluded, output), Entries: make([]comparisonEntryOutput, len(input.Entries)),
	}
	for index, entry := range input.Entries {
		keyKind, expectedKind, observedKind := comparisonIdentityKinds(entry.Kind)
		key := entry.Key
		if entry.Kind != comparisonKindSiteID {
			key = output.Value(keyKind, key)
		}
		observed := make([]string, len(entry.Observed))
		for ownerIndex, owner := range entry.Observed {
			if entry.Origin == originSources {
				observed[ownerIndex] = sanitizeSourceEvidence(owner, output)
				continue
			}
			observed[ownerIndex] = output.Value(observedKind, owner)
		}
		result.Entries[index] = comparisonEntryOutput{
			scopeOutput: entry.scopeOutput.sanitized(output),
			Kind:        entry.Kind, State: entry.State, Key: key, Expected: output.Value(expectedKind, entry.Expected),
			Observed: observed, Routes: sanitizeNetworkValues(entry.Routes, output),
			Mappings: sanitizeMappings(entry.Mappings, output), Origin: entry.Origin,
		}
	}
	return result
}

// sanitizeSourceEvidence redacts <source>/<resource> part by part, so that the
// shape of the evidence stays readable.
func sanitizeSourceEvidence(evidence string, output *sanitize.Sanitizer) string {
	source, resource, _ := strings.Cut(evidence, "/")
	return output.Value(kindSource, source) + "/" + output.Value(kindResource, resource)
}

// sanitizeExcluded redacts the tenant and space a sources:<space> or
// sources:<tenant>/<space> exclusion names; tailnet and udp_port are not
// identities.
func sanitizeExcluded(excluded []string, output *sanitize.Sanitizer) []string {
	out := make([]string, len(excluded))
	for index, value := range excluded {
		scope, isSources := strings.CutPrefix(value, excludedSourcesPrefix)
		if !isSources {
			out[index] = value
			continue
		}
		if tenant, space, named := strings.Cut(scope, "/"); named {
			out[index] = excludedSourcesPrefix + output.Value(kindTenant, tenant) + "/" + output.Value(kindSpace, space)
			continue
		}
		out[index] = excludedSourcesPrefix + output.Value(kindSpace, scope)
	}
	return out
}

func comparisonIdentityKinds(kind string) (string, string, string) {
	if kind == comparisonKindServiceAddress {
		return kindIP, kindService, kindService
	}
	return kindCIDR, kindSite, kindHostname
}
