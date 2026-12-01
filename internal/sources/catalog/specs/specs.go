// Package specs lists the Descriptor of every compiled-in source plugin. It is
// shared: the registry validates declarations against it without linking any
// plugin. internal/sources/catalog lists the plugins themselves, in the same
// order.
package specs

import (
	"github.com/rshade/tsipam/internal/sources"
	awsvpc "github.com/rshade/tsipam/internal/sources/awsvpc/descriptor"
)

// Descriptors returns every plugin's Descriptor, ordered by type.
func Descriptors() []sources.Descriptor {
	return []sources.Descriptor{
		awsvpc.Descriptor(),
	}
}

// Identifying reports whether a setting's values can identify an account or a
// network, and so are redacted. Only a setting its type declares as an enum or
// bool publishes its values as vocabulary; every other setting, and any of an
// unknown type, is identifying. The answer depends on the setting, never on the
// value alone: a profile named "subnet" is still an identity.
func Identifying(sourceType, setting string) bool {
	descriptor, ok := Lookup(sourceType)
	if !ok {
		return true
	}
	for _, spec := range descriptor.Settings {
		if spec.Name == setting {
			return spec.Kind != sources.KindEnum && spec.Kind != sources.KindBool
		}
	}
	return true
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
