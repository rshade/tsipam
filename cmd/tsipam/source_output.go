package main

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/rshade/tsacl/pkg/policycore/sanitize"

	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/sources/catalog/specs"
)

// sourceOutput is one live-source declaration. The type and setting names are
// vocabulary and stay visible; the tenant, space, name, and setting values are
// identities.
type sourceOutput struct {
	Tenant   string            `json:"tenant,omitempty"`
	Space    string            `json:"space"`
	Name     string            `json:"name"`
	Type     string            `json:"type"`
	Settings map[string]string `json:"settings"`
}

func sourceOutputFrom(record *ipam.SourceRecord) sourceOutput {
	settings := maps.Clone(record.Settings)
	if settings == nil {
		settings = map[string]string{}
	}
	return sourceOutput{
		Tenant: stringValue(record.Tenant), Space: record.Space, Name: record.Name, Type: record.Type,
		Settings: settings,
	}
}

// sourceNoun names a source in an outcome message, with its space and tenant.
func sourceNoun(o *outputEnvelope) string {
	if o.Source == nil {
		return "source"
	}
	noun := fmt.Sprintf("source %q in space %q", o.Source.Name, o.Source.Space)
	if o.Source.Tenant != "" {
		noun += fmt.Sprintf(" of tenant %q", o.Source.Tenant)
	}
	return noun
}

func sourceAddMessage(o *outputEnvelope) string {
	return outcomeMessage(o, "declared", "declare", sourceNoun(o), sourceNoun(o)+" already declared")
}

func sourceRemoveMessage(o *outputEnvelope) string {
	return outcomeMessage(o, "removed", "remove", sourceNoun(o), sourceNoun(o)+" was not declared")
}

// renderSources writes one declaration a line: its space (tenant/space for a
// named tenant), name, type, and settings in name order.
func renderSources(writer io.Writer, entries []sourceOutput) error {
	for _, entry := range entries {
		space := entry.Space
		if entry.Tenant != "" {
			space = entry.Tenant + "/" + entry.Space
		}
		if _, err := fmt.Fprintf(writer, "%s\t%s\ttype=%s\tsettings=%s\n",
			space, entry.Name, entry.Type, formatSettings(entry.Settings)); err != nil {
			return err
		}
	}
	return nil
}

func formatSettings(settings map[string]string) string {
	if len(settings) == 0 {
		return absentColumn
	}
	pairs := make([]string, 0, len(settings))
	for _, name := range slices.Sorted(maps.Keys(settings)) {
		pairs = append(pairs, name+"="+settings[name])
	}
	return strings.Join(pairs, ",")
}

func sanitizeSource(entry sourceOutput, output *sanitize.Sanitizer) sourceOutput {
	return sourceOutput{
		Tenant: sanitizeTenant(entry.Tenant, output), Space: output.Value(kindSpace, entry.Space),
		Name: output.Value(kindSource, entry.Name), Type: entry.Type,
		Settings: sanitizeSettings(entry.Type, entry.Settings, output),
	}
}

// sanitizeSettings redacts the values of identifying settings. The values of
// an enum or bool setting its type declares name nothing and stay visible.
func sanitizeSettings(sourceType string, settings map[string]string, output *sanitize.Sanitizer) map[string]string {
	if settings == nil {
		return nil
	}
	out := make(map[string]string, len(settings))
	for name, value := range settings {
		if !specs.Identifying(sourceType, name) {
			out[name] = value
			continue
		}
		out[name] = output.Value(kindSetting, value)
	}
	return out
}

// sanitizeSourceFields copies input's source fields into result, sanitized.
func sanitizeSourceFields(input, result *outputEnvelope, output *sanitize.Sanitizer) {
	if input.Source != nil {
		entry := sanitizeSource(*input.Source, output)
		result.Source = &entry
	}
	if input.Sources != nil {
		entries := make([]sourceOutput, len(*input.Sources))
		for index, entry := range *input.Sources {
			entries[index] = sanitizeSource(entry, output)
		}
		result.Sources = &entries
	}
}
