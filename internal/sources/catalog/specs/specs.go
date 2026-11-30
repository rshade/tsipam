// Package specs lists the Descriptor of every compiled-in source plugin. It is
// shared: the registry validates declarations against it without linking any
// plugin. internal/sources/catalog lists the plugins themselves, in the same
// order.
package specs

import (
	"slices"

	"github.com/rshade/tsipam/internal/sources"
	awsvpc "github.com/rshade/tsipam/internal/sources/awsvpc/descriptor"
)

// Descriptors returns every plugin's Descriptor, ordered by type.
func Descriptors() []sources.Descriptor {
	return []sources.Descriptor{
		awsvpc.Descriptor(),
	}
}

// IsVocabulary reports whether a descriptor publishes value as one of its
// enum or bool values. Such a value names no account or network, so it is not
// an identity to redact, and redacting it would break the visible type names
// it is part of, such as "vpc" in "aws-vpc".
func IsVocabulary(value string) bool {
	if value == "true" || value == "false" {
		return true
	}
	for _, descriptor := range Descriptors() {
		for _, spec := range descriptor.Settings {
			if spec.Kind == sources.KindEnum && slices.Contains(spec.Allowed, value) {
				return true
			}
		}
	}
	return false
}

// Lookup returns the Descriptor of a source type.
func Lookup(sourceType string) (sources.Descriptor, bool) {
	for _, descriptor := range Descriptors() {
		if descriptor.Type == sourceType {
			return descriptor, true
		}
	}
	return sources.Descriptor{}, false
}
