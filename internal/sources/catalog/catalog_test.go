package catalog_test

import (
	"reflect"
	"testing"

	"github.com/rshade/tsipam/internal/sources/catalog"
	"github.com/rshade/tsipam/internal/sources/catalog/specs"
)

// TestCatalogsAgree keeps the server's plugins and the shared descriptors the
// registry validates against in step: the same types, in the same order, with
// each plugin describing itself as its specs entry does.
func TestCatalogsAgree(t *testing.T) {
	t.Parallel()
	plugins, descriptors := catalog.Plugins(), specs.Descriptors()
	if len(plugins) != len(descriptors) {
		t.Fatalf("%d plugins, %d descriptors", len(plugins), len(descriptors))
	}
	for index, plugin := range plugins {
		if got := plugin.Descriptor(); !reflect.DeepEqual(got, descriptors[index]) {
			t.Errorf("plugin %d describes itself as %+v, specs says %+v", index, got, descriptors[index])
		}
		sourceType := descriptors[index].Type
		if found, ok := catalog.Lookup(sourceType); !ok || found.Descriptor().Type != sourceType {
			t.Errorf("Lookup(%q) found nothing", sourceType)
		}
	}
}
