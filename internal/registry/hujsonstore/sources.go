package hujsonstore

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/tailscale/hujson"

	"github.com/rshade/tsacl/pkg/policycore/hujsonedit"

	"github.com/rshade/tsipam/internal/registry"
)

const (
	sourcesKey        = "sources"
	sourceTypeKey     = "type"
	sourceSettingsKey = "settings"
)

var errDefaultSpaceSource = errors.New("the default space declares no sources")

// sourceObject is the on-file form of one source declaration.
type sourceObject struct {
	Type     string            `json:"type"`
	Settings map[string]string `json:"settings"`
}

func validateStoredSourceName(name string) error {
	_, err := registry.NormalizeSourceName(name)
	return registry.StoredStateError(err)
}

func (space *spaceDoc) loadSources(value hujson.Value) (map[string]registry.SourceEntry, error) {
	object, err := childObject(value, sourcesKey)
	if err != nil || object == nil {
		return nil, err
	}
	space.sourcesPresent = true
	if err = checkNames(object, "source", validateStoredSourceName); err != nil {
		return nil, err
	}
	declared := make(map[string]registry.SourceEntry, len(object.Members))
	for i := range object.Members {
		name, _ := literalName(object.Members[i].Name.Value)
		entry, loadErr := loadSource(object.Members[i].Value)
		if loadErr == nil {
			loadErr = registry.ValidateStoredSource(name, entry)
		}
		if loadErr != nil {
			return nil, fmt.Errorf("source %q: %w", name, loadErr)
		}
		declared[name] = entry
	}
	return declared, nil
}

// loadSource decodes one declaration. Its errors name keys but never a
// setting value.
func loadSource(value hujson.Value) (registry.SourceEntry, error) {
	var entry registry.SourceEntry
	object, ok := value.Value.(*hujson.Object)
	if !ok {
		return entry, errors.New("source must be an object")
	}
	members, err := fields(object, sourceTypeKey, sourceSettingsKey)
	if err != nil {
		return entry, err
	}
	sourceType, exists := members[sourceTypeKey]
	if !exists {
		return entry, fmt.Errorf("%q is required", sourceTypeKey)
	}
	if json.Unmarshal(sourceType.Pack(), &entry.Type) != nil {
		return entry, fmt.Errorf("%q must be a string", sourceTypeKey)
	}
	entry.Settings = map[string]string{}
	settings, exists := members[sourceSettingsKey]
	if !exists {
		return entry, nil
	}
	settingsObject, err := childObject(settings, sourceSettingsKey)
	if err != nil || settingsObject == nil {
		return entry, err
	}
	if err = duplicateKey(settingsObject, sourceSettingsKey); err != nil {
		return entry, err
	}
	for i := range settingsObject.Members {
		name, _ := literalName(settingsObject.Members[i].Name.Value)
		var setting string
		if json.Unmarshal(settingsObject.Members[i].Value.Pack(), &setting) != nil {
			return entry, fmt.Errorf("setting %q must be a string", name)
		}
		entry.Settings[name] = setting
	}
	return entry, nil
}

func (t *bufferTx) PutSource(ref registry.SpaceRef, name string, entry registry.SourceEntry) error {
	if ref.IsDefault() {
		return errDefaultSpaceSource
	}
	_, space, err := t.space(ref)
	if err != nil {
		return err
	}
	if space == nil {
		return errAbsentSpace
	}
	declared := sourceObject{Type: entry.Type, Settings: entry.Settings}
	if declared.Settings == nil {
		declared.Settings = map[string]string{}
	}
	if !space.sourcesPresent {
		value := map[string]sourceObject{name: declared}
		return t.applyTo(ref.Tenant, hujsonedit.PatchAdd(value, spacePath(ref, sourcesKey)...))
	}
	return t.applyTo(ref.Tenant, hujsonedit.PatchAdd(declared, spacePath(ref, sourcesKey, name)...))
}

func (t *bufferTx) DeleteSource(ref registry.SpaceRef, name string) (bool, error) {
	entry, _, err := t.space(ref)
	if err != nil {
		return false, undeterminedErr("source", name, err)
	}
	if _, exists := entry.Sources[name]; !exists {
		return false, nil
	}
	return removed(t.applyTo(ref.Tenant, hujsonedit.PatchRemove(spacePath(ref, sourcesKey, name)...)))
}

// addRawSources adds the source names and setting values a space spells, as
// far as they read, so that an invalid declaration is still redacted.
func addRawSources(space *hujson.Object, out *registry.Identities) {
	for _, declared := range foldedObjects(space, sourcesKey) {
		for i := range declared.Members {
			name, _ := literalName(declared.Members[i].Name.Value)
			out.Sources = append(out.Sources, name)
			source, ok := declared.Members[i].Value.Value.(*hujson.Object)
			if !ok {
				continue
			}
			sourceType := ""
			if types := foldedStrings(source, sourceTypeKey); len(types) > 0 {
				sourceType = types[0]
			}
			for _, settings := range foldedObjects(source, sourceSettingsKey) {
				values := make(map[string]string, len(settings.Members))
				for j := range settings.Members {
					setting, _ := literalName(settings.Members[j].Name.Value)
					values[setting] = rawString(settings.Members[j].Value)
				}
				out.SettingValues = append(out.SettingValues, registry.IdentitySettingValues(sourceType, values)...)
			}
		}
	}
}
