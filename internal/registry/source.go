package registry

import (
	"fmt"
	"maps"

	"github.com/rshade/tsipam/internal/sources"
	"github.com/rshade/tsipam/internal/sources/catalog/specs"
)

// SourceEntry is one live-source declaration of a named space: a plugin type
// and the settings it was declared with.
type SourceEntry struct {
	Type     string
	Settings map[string]string
}

// Equal reports whether e and other declare the same type and settings.
func (e SourceEntry) Equal(other SourceEntry) bool {
	return e.Type == other.Type && maps.Equal(e.Settings, other.Settings)
}

// NormalizeSourceName validates a source name, which follows the space-name
// grammar.
func NormalizeSourceName(name string) (string, error) {
	if err := checkScopeName("source", name); err != nil {
		return "", err
	}
	return name, nil
}

// ValidateSource checks a declaration against the compiled-in plugin
// descriptors. It contacts nothing, and its errors name the type and settings
// but never a setting value.
func ValidateSource(entry SourceEntry) error {
	descriptor, ok := specs.Lookup(entry.Type)
	if !ok {
		return invalidInput(fmt.Errorf("source type %q is not known; known types: %v", entry.Type, sourceTypes()))
	}
	if err := descriptor.Validate(sources.Settings(entry.Settings)); err != nil {
		return invalidInput(err)
	}
	return nil
}

// ValidateStoredSource checks a declaration a backend read.
func ValidateStoredSource(name string, entry SourceEntry) error {
	if _, err := NormalizeSourceName(name); err != nil {
		return storedStateError(err)
	}
	if err := ValidateSource(entry); err != nil {
		return storedStateError(err)
	}
	return nil
}

func sourceTypes() []string {
	descriptors := specs.Descriptors()
	types := make([]string, len(descriptors))
	for i, descriptor := range descriptors {
		types[i] = descriptor.Type
	}
	return types
}

// AddSourceEventIdentities adds the name and setting values a source event
// holds, so that a released source is redacted in history like a live one.
func AddSourceEventIdentities(event Event, out *Identities) {
	if event.Kind != MapSources {
		return
	}
	out.Sources = append(out.Sources, event.Key)
	for _, value := range []*EventValue{event.Before, event.After} {
		if value != nil {
			out.SettingValues = append(out.SettingValues, IdentitySettingValues(value.Target, value.Settings)...)
		}
	}
}

// IdentitySettingValues returns the values of a source's identifying settings:
// every setting but the enum and bool ones its type declares.
func IdentitySettingValues(sourceType string, settings map[string]string) []string {
	var out []string
	for name, value := range settings {
		if specs.Identifying(sourceType, name) {
			out = append(out, value)
		}
	}
	return out
}

// CloneSources copies a space's declarations, settings included.
func CloneSources(in map[string]SourceEntry) map[string]SourceEntry {
	out := make(map[string]SourceEntry, len(in))
	for name, entry := range in {
		entry.Settings = maps.Clone(entry.Settings)
		out[name] = entry
	}
	return out
}
