package sqlitestore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/rshade/tsipam/internal/registry"
)

const tableSpaceSources = "space_sources"

var errDefaultSpaceSource = errors.New("the default space declares no sources")

func (s *snapshot) loadSpaceSources(tenant string, spaces map[string]registry.SpaceEntry) error {
	return s.each(`SELECT space, name, type, settings
		FROM space_sources WHERE tailnet_id = ? AND tenant = ?`, func(rows *sql.Rows) error {
		var space, name, rawSettings string
		var entry registry.SourceEntry
		if err := rows.Scan(&space, &name, &entry.Type, &rawSettings); err != nil {
			return err
		}
		if json.Unmarshal([]byte(rawSettings), &entry.Settings) != nil {
			return fmt.Errorf("space %q: source %q: settings must map names to strings", space, name)
		}
		if err := registry.ValidateStoredSource(name, entry); err != nil {
			return fmt.Errorf("space %q: source %q: %w", space, name, err)
		}
		spaceEntry, exists := spaces[space]
		if !exists {
			return fmt.Errorf("source %q is in space %q, which does not exist", name, space)
		}
		spaceEntry.Sources[name] = entry
		return nil
	}, tenant)
}

func (t *writeTx) PutSource(ref registry.SpaceRef, name string, entry registry.SourceEntry) error {
	if ref.IsDefault() {
		return errDefaultSpaceSource
	}
	space, exists, err := t.space(ref)
	if err != nil {
		return err
	}
	if !exists {
		return errAbsentSpace
	}
	settings := entry.Settings
	if settings == nil {
		settings = map[string]string{}
	}
	encoded, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	if err = t.exec(`INSERT INTO space_sources (tailnet_id, tenant, space, name, type, settings)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (tailnet_id, tenant, space, name) DO UPDATE SET type = excluded.type, settings = excluded.settings`,
		t.tailnetID, ref.Tenant, ref.Name, name, entry.Type, string(encoded),
	); err != nil {
		return err
	}
	prior, existed := space.Sources[name]
	return t.record(registry.Event{
		Kind: registry.MapSources, Key: name, Tenant: ref.EventTenant(), Space: ref.Name,
		Before: sourceValue(prior, existed), After: sourceValue(entry, true),
	}, registry.ActionReserve)
}

func (t *writeTx) DeleteSource(ref registry.SpaceRef, name string) (bool, error) {
	space, _, err := t.space(ref)
	if err != nil {
		return false, undetermined("source "+name, err)
	}
	prior, exists := space.Sources[name]
	if !exists {
		return false, nil
	}
	if err = t.exec(`DELETE FROM space_sources WHERE tailnet_id = ? AND tenant = ? AND space = ? AND name = ?`,
		t.tailnetID, ref.Tenant, ref.Name, name,
	); err != nil {
		return false, err
	}
	return t.recordRelease(registry.Event{
		Kind: registry.MapSources, Key: name, Tenant: ref.EventTenant(), Space: ref.Name,
		Before: sourceValue(prior, true),
	})
}

func sourceValue(entry registry.SourceEntry, exists bool) *registry.EventValue {
	if !exists {
		return nil
	}
	return &registry.EventValue{Target: entry.Type, Settings: entry.Settings}
}

// sourceSettingValues lists the identifying setting values of every stored
// source, as far as they read, for redaction.
func sourceSettingValues(ctx context.Context, db querier, tailnet string) []string {
	rows, err := db.QueryContext(ctx, `SELECT type, settings FROM space_sources
		WHERE tailnet_id = (SELECT id FROM tailnets WHERE key = ?)`, tailnet)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var values []string
	for rows.Next() {
		var sourceType, raw string
		var settings map[string]string
		if rows.Scan(&sourceType, &raw) != nil || json.Unmarshal([]byte(raw), &settings) != nil {
			continue
		}
		values = append(values, registry.IdentitySettingValues(sourceType, settings)...)
	}
	_ = rows.Err()
	return values
}
