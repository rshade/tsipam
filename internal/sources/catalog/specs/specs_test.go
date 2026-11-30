package specs_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rshade/tsipam/internal/sources"
	"github.com/rshade/tsipam/internal/sources/catalog/specs"
)

func TestDescriptorsSurviveAJSONRoundTrip(t *testing.T) {
	t.Parallel()
	for _, want := range specs.Descriptors() {
		raw, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		var got sources.Descriptor
		if err = json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s changed in a JSON round trip:\n got %+v\nwant %+v", want.Type, got, want)
		}
	}
}

func TestDescriptorsAreOrderedAndFindable(t *testing.T) {
	t.Parallel()
	descriptors := specs.Descriptors()
	if !slices.IsSortedFunc(descriptors, func(a, b sources.Descriptor) int { return strings.Compare(a.Type, b.Type) }) {
		t.Error("descriptors are not ordered by type")
	}
	for _, descriptor := range descriptors {
		if got, ok := specs.Lookup(descriptor.Type); !ok || got.Type != descriptor.Type {
			t.Errorf("Lookup(%q) = %q, %v", descriptor.Type, got.Type, ok)
		}
		for _, spec := range descriptor.Settings {
			if spec.Kind == sources.KindEnum && spec.Default != "" && !slices.Contains(spec.Allowed, spec.Default) {
				t.Errorf("%s setting %q defaults to a value it does not allow", descriptor.Type, spec.Name)
			}
		}
	}
	if _, ok := specs.Lookup("no-such-type"); ok {
		t.Error("an unknown type was found")
	}
}

func TestVocabularyIsWhatDescriptorsEnumerate(t *testing.T) {
	t.Parallel()
	for value, want := range map[string]bool{
		"vpc": true, "subnet": true, "true": true, "false": true, "us-east-1": false, "prod-ro": false,
	} {
		if got := specs.IsVocabulary(value); got != want {
			t.Errorf("IsVocabulary(%q) = %v, want %v", value, got, want)
		}
	}
}
