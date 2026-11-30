package registry

import (
	"encoding/json"
	"fmt"
	"time"
)

// Pool usages. Only UsageExternal is stored; an empty usage is routed.
const (
	UsageRouted   = "routed"
	UsageExternal = "external"
)

// PoolEntry is one resolved subnet-pool reservation.
type PoolEntry struct {
	Entry

	// Usage is UsageExternal, or "" for a routed pool.
	Usage string
}

type poolEntryJSON struct {
	entryJSON

	Usage string `json:"usage,omitempty"`
}

// External reports whether no tailnet route may use the pool.
func (e PoolEntry) External() bool {
	return e.Usage == UsageExternal
}

// MarshalJSON renders a routed pool exactly as an [Entry], and adds usage to an
// external one.
func (e PoolEntry) MarshalJSON() ([]byte, error) {
	if e.Usage == "" {
		return e.Entry.MarshalJSON()
	}
	return json.Marshal(poolEntryJSON{entryJSON: e.object(), Usage: e.Usage})
}

// UnmarshalJSON accepts what [Entry.UnmarshalJSON] accepts, plus usage.
func (e *PoolEntry) UnmarshalJSON(data []byte) error {
	var entry Entry
	if err := entry.UnmarshalJSON(data); err != nil {
		return err
	}
	var usage struct {
		Usage *string `json:"usage"`
	}
	if len(data) > 0 && data[0] == '{' {
		if err := json.Unmarshal(data, &usage); err != nil {
			return fmt.Errorf("subnet pool usage must be a string: %w", err)
		}
	}
	*e = PoolEntry{Entry: entry}
	if usage.Usage == nil {
		return nil
	}
	e.Usage = *usage.Usage
	if e.Usage == UsageRouted {
		e.Usage = ""
	}
	if e.Usage == "" && *usage.Usage == "" {
		return fmt.Errorf("subnet pool usage must be %q or %q", UsageRouted, UsageExternal)
	}
	return nil
}

// NormalizeUsage validates a usage. "" is not specified.
func NormalizeUsage(usage string) (string, error) {
	switch usage {
	case "", UsageRouted, UsageExternal:
		return usage, nil
	default:
		return "", invalidInput(fmt.Errorf("usage %q must be %q or %q", usage, UsageRouted, UsageExternal))
	}
}

// ValidateStoredPool checks a pool a backend read, apart from its key.
func ValidateStoredPool(entry PoolEntry) error {
	if entry.Usage != "" && entry.Usage != UsageExternal {
		return fmt.Errorf("usage %q must be %q or %q", entry.Usage, UsageRouted, UsageExternal)
	}
	return storedStateError(ValidateStoredReservationMetadata(entry.ReservationMetadata))
}

// resolvePoolEntry is [resolveReservationEntry] with the usage rule: omitted
// keeps the stored usage, and routed is stored as nothing.
func resolvePoolEntry(
	existing PoolEntry, exists bool, site, usage string, metadata ReservationMetadata, now func() time.Time,
) (PoolEntry, bool) {
	entry, _ := resolveReservationEntry(existing.Entry, exists, site, metadata, now)
	resolved := PoolEntry{Entry: entry, Usage: existing.Usage}
	switch usage {
	case "":
	case UsageRouted:
		resolved.Usage = ""
	default:
		resolved.Usage = usage
	}
	return resolved, exists && resolved == existing
}
