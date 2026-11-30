// Package sources is the contract between tsipam and its live-source plugins.
//
// Apart from the Plugin interface it is plain data: a Descriptor, Settings,
// Observations, and the reason of a CollectionError all encode as JSON, so an
// out-of-process adapter could implement Plugin without changing the contract.
// The package does no I/O and imports no plugin.
package sources

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Plugin reads one kind of network and reports the prefixes in use there.
// Collect is only called with settings that Descriptor().Validate accepted.
type Plugin interface {
	Descriptor() Descriptor
	Collect(ctx context.Context, settings Settings) ([]Observation, error)
}

// SettingKind is how a setting's value is checked.
type SettingKind string

const (
	// KindString accepts any value that is not empty.
	KindString SettingKind = "string"
	// KindEnum accepts one of Allowed.
	KindEnum SettingKind = "enum"
	// KindPattern accepts a value that Pattern matches in full.
	KindPattern SettingKind = "pattern"
	// KindBool accepts "true" or "false".
	KindBool SettingKind = "bool"
)

// Descriptor describes a plugin as data: its type, its settings, and the kinds
// of resource it reports.
type Descriptor struct {
	Type     string        `json:"type"`
	Summary  string        `json:"summary"`
	Settings []SettingSpec `json:"settings"`
	Evidence []string      `json:"evidence"`
}

// SettingSpec describes one setting of a plugin.
type SettingSpec struct {
	Name     string      `json:"name"`
	Kind     SettingKind `json:"kind"`
	Required bool        `json:"required,omitempty"`
	Allowed  []string    `json:"allowed,omitempty"`
	Pattern  string      `json:"pattern,omitempty"`
	Default  string      `json:"default,omitempty"`
}

// Settings are the values a declaration gives a plugin, by setting name.
type Settings map[string]string

// Observation is one prefix in use, and the resource that holds it.
type Observation struct {
	Prefix   netip.Prefix `json:"prefix"`
	Resource string       `json:"resource"`
}

// ErrInvalidSettings is the sentinel every Validate failure wraps.
var ErrInvalidSettings = errors.New("invalid source settings")

// Validate checks settings against d. Its errors name settings but never
// their values, which can identify an account or a network.
func (d Descriptor) Validate(settings Settings) error {
	known := make(map[string]SettingSpec, len(d.Settings))
	for _, spec := range d.Settings {
		known[spec.Name] = spec
	}
	names := make([]string, 0, len(settings))
	for name := range settings {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		spec, ok := known[name]
		if !ok {
			return fmt.Errorf("%w: %s has no setting %q", ErrInvalidSettings, d.Type, name)
		}
		if err := spec.check(settings[name]); err != nil {
			return fmt.Errorf("%w: %s setting %q %w", ErrInvalidSettings, d.Type, name, err)
		}
	}
	for _, spec := range d.Settings {
		if _, ok := settings[spec.Name]; spec.Required && !ok {
			return fmt.Errorf("%w: %s requires setting %q", ErrInvalidSettings, d.Type, spec.Name)
		}
	}
	return nil
}

// ParseSettings reads key=value pairs. A pair without "=" or a key given twice
// is refused; the error names the key and never the value.
func ParseSettings(pairs []string) (Settings, error) {
	settings := make(Settings, len(pairs))
	for _, pair := range pairs {
		name, value, ok := strings.Cut(pair, "=")
		if !ok || name == "" {
			return nil, fmt.Errorf("%w: a setting must be key=value", ErrInvalidSettings)
		}
		if _, repeated := settings[name]; repeated {
			return nil, fmt.Errorf("%w: setting %q is given twice", ErrInvalidSettings, name)
		}
		settings[name] = value
	}
	return settings, nil
}

var errValue = errors.New("has a value it does not accept")

func (s SettingSpec) check(value string) error {
	switch s.Kind {
	case KindString:
		if value == "" {
			return errors.New("is empty")
		}
	case KindEnum:
		if !slices.Contains(s.Allowed, value) {
			return fmt.Errorf("%w; allowed: %v", errValue, s.Allowed)
		}
	case KindPattern:
		pattern, err := regexp.Compile(`^(?:` + s.Pattern + `)$`)
		if err != nil {
			return fmt.Errorf("has an invalid pattern: %w", err)
		}
		if !pattern.MatchString(value) {
			return errValue
		}
	case KindBool:
		if value != "true" && value != "false" {
			return fmt.Errorf("%w; allowed: [true false]", errValue)
		}
	default:
		return fmt.Errorf("has unknown kind %q", s.Kind)
	}
	return nil
}

// Reason classifies a collection failure.
type Reason string

const (
	// ReasonCredentials means no usable credentials were found.
	ReasonCredentials Reason = "credentials"
	// ReasonDenied means the credentials lack a permission.
	ReasonDenied Reason = "denied"
	// ReasonThrottled means the provider refused for rate.
	ReasonThrottled Reason = "throttled"
	// ReasonTimeout means a read ran out of time.
	ReasonTimeout Reason = "timeout"
	// ReasonFailed is every other failure.
	ReasonFailed Reason = "failed"
)

// CollectionError is a failed read. Its message holds the reason and the
// operation only; the cause, kept for [errors.Is] and [errors.As], can hold
// provider text and is never part of the message.
type CollectionError struct {
	Reason    Reason `json:"reason"`
	Operation string `json:"operation,omitempty"`

	cause error
}

// NewCollectionError returns a CollectionError that keeps cause for Unwrap.
func NewCollectionError(reason Reason, operation string, cause error) *CollectionError {
	return &CollectionError{Reason: reason, Operation: operation, cause: cause}
}

func (e *CollectionError) Error() string {
	if e.Operation == "" {
		return "source read " + string(e.Reason)
	}
	return e.Operation + ": source read " + string(e.Reason)
}

func (e *CollectionError) Unwrap() error { return e.cause }
