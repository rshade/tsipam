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
			comparisonColumns(entry.scopeOutput, entry.Mappings)); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(writer, "drift_count=%d excluded=%s (no live counterpart)\n",
		report.DriftCount, strings.Join(report.Excluded, ","))
	return err
}

// comparisonColumns appends a named space's tenant and space, and a row's 4via6
// labels, as tab-separated columns. A default-space row without mappings gets
// none, so its line keeps its bytes.
func comparisonColumns(scope scopeOutput, mappings []mappingOutput) string {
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
	return columns.String()
}

func sanitizeComparison(input *comparisonOutput, output *sanitize.Sanitizer) *comparisonOutput {
	if input == nil {
		return nil
	}
	result := &comparisonOutput{
		LiveTailnet: output.Value(kindTailnet, input.LiveTailnet), DriftCount: input.DriftCount,
		Excluded: append([]string{}, input.Excluded...), Entries: make([]comparisonEntryOutput, len(input.Entries)),
	}
	for index, entry := range input.Entries {
		keyKind, expectedKind, observedKind := comparisonIdentityKinds(entry.Kind)
		key := entry.Key
		if entry.Kind != comparisonKindSiteID {
			key = output.Value(keyKind, key)
		}
		observed := make([]string, len(entry.Observed))
		for ownerIndex, owner := range entry.Observed {
			observed[ownerIndex] = output.Value(observedKind, owner)
		}
		result.Entries[index] = comparisonEntryOutput{
			scopeOutput: entry.scopeOutput.sanitized(output),
			Kind:        entry.Kind, State: entry.State, Key: key, Expected: output.Value(expectedKind, entry.Expected),
			Observed: observed, Routes: sanitizeNetworkValues(entry.Routes, output),
			Mappings: sanitizeMappings(entry.Mappings, output),
		}
	}
	return result
}

func comparisonIdentityKinds(kind string) (string, string, string) {
	if kind == comparisonKindServiceAddress {
		return kindIP, kindService, kindService
	}
	return kindCIDR, kindSite, kindHostname
}
