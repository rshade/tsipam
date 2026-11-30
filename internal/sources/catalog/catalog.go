// Package catalog lists every compiled-in source plugin, in the order and with
// the types of internal/sources/catalog/specs. It is the server's side of the
// catalog: it links each plugin's implementation.
package catalog

import (
	"github.com/rshade/tsipam/internal/sources"
	"github.com/rshade/tsipam/internal/sources/awsvpc"
)

// Plugins returns every plugin, ordered by type.
func Plugins() []sources.Plugin {
	return []sources.Plugin{
		awsvpc.New(),
	}
}

// Lookup returns the plugin of a source type.
func Lookup(sourceType string) (sources.Plugin, bool) {
	for _, plugin := range Plugins() {
		if plugin.Descriptor().Type == sourceType {
			return plugin, true
		}
	}
	return nil, false
}
