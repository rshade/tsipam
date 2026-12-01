package storetest

import (
	"reflect"
	"testing"

	"github.com/rshade/tsipam/internal/registry"
)

const (
	use1   = "use1"
	awsVPC = "aws-vpc"
	region = "region"
	usWest = "us-west-2"
)

func eastSource() registry.SourceEntry {
	return registry.SourceEntry{Type: awsVPC, Settings: map[string]string{region: "us-east-1"}}
}

func runSources(t *testing.T, newStore NewStore) {
	t.Helper()
	for _, testCase := range []struct {
		name string
		run  func(*testing.T, registry.Store)
	}{
		{"round trip", sourcesRoundTrip},
		{"two tenants name a source alike", sourcesTwoTenants},
		{"only named spaces declare sources", sourcesContainment},
		{"a source keeps its space in use", sourcesKeepSpaceInUse},
	} {
		t.Run("sources/"+testCase.name, func(t *testing.T) {
			t.Parallel()
			testCase.run(t, newStore(t))
		})
	}
}

func sources(t *testing.T, store registry.Store, ref registry.SpaceRef) map[string]registry.SourceEntry {
	t.Helper()
	return tenants(t, store)[ref.Tenant].Spaces[ref.Name].Sources
}

func sourcesRoundTrip(t *testing.T, store registry.Store) {
	t.Helper()
	seedSpaces(t, store)
	west := registry.SourceEntry{
		Type: awsVPC, Settings: map[string]string{region: usWest, "resource": "subnet"},
	}
	update(t, store, func(tx registry.Tx) error {
		if err := tx.PutSource(acmeCorp, use1, eastSource()); err != nil {
			return err
		}
		return tx.PutSource(acmeCorp, "usw2", west)
	})
	want := map[string]registry.SourceEntry{use1: eastSource(), "usw2": west}
	if got := sources(t, store, acmeCorp); !reflect.DeepEqual(got, want) {
		t.Errorf("sources = %+v, want %+v", got, want)
	}
	update(t, store, func(tx registry.Tx) error { return tx.PutSource(acmeCorp, use1, west) })
	if got := sources(t, store, acmeCorp)[use1]; !got.Equal(west) {
		t.Errorf("replaced source = %+v, want %+v", got, west)
	}
	var removed, again bool
	update(t, store, func(tx registry.Tx) error {
		var err error
		if removed, err = tx.DeleteSource(acmeCorp, use1); err != nil {
			return err
		}
		again, err = tx.DeleteSource(acmeCorp, use1)
		return err
	})
	if !removed || again {
		t.Errorf("DeleteSource = %v then %v, want true then false", removed, again)
	}
	if got := sources(t, store, acmeCorp); len(got) != 1 {
		t.Errorf("sources after one delete = %+v, want only usw2", got)
	}
}

func sourcesTwoTenants(t *testing.T, store registry.Store) {
	t.Helper()
	seedSpaces(t, store)
	west := registry.SourceEntry{Type: awsVPC, Settings: map[string]string{region: usWest}}
	update(t, store, func(tx registry.Tx) error {
		if err := tx.PutSource(acmeCorp, use1, eastSource()); err != nil {
			return err
		}
		return tx.PutSource(globexCorp, use1, west)
	})
	if got := sources(t, store, acmeCorp)[use1]; !got.Equal(eastSource()) {
		t.Errorf("acme's source = %+v, want %+v", got, eastSource())
	}
	if got := sources(t, store, globexCorp)[use1]; !got.Equal(west) {
		t.Errorf("globex's source = %+v, want %+v", got, west)
	}
}

func sourcesContainment(t *testing.T, store registry.Store) {
	t.Helper()
	seedSpaces(t, store)
	refusedUpdate(t, store, "a source in the default space", func(tx registry.Tx) error {
		return tx.PutSource(registry.SpaceRef{}, use1, eastSource())
	})
	refusedUpdate(t, store, "a source in an absent space", func(tx registry.Tx) error {
		return tx.PutSource(registry.SpaceRef{Tenant: acme, Name: "absent"}, use1, eastSource())
	})
	refusedUpdate(t, store, "a source in an absent tenant", func(tx registry.Tx) error {
		return tx.PutSource(registry.SpaceRef{Tenant: nobody, Name: corp}, use1, eastSource())
	})
}

func sourcesKeepSpaceInUse(t *testing.T, store registry.Store) {
	t.Helper()
	seedSpaces(t, store)
	update(t, store, func(tx registry.Tx) error { return tx.PutSource(acmeLab, use1, eastSource()) })
	refusedUpdate(t, store, "releasing a space that declares a source", func(tx registry.Tx) error {
		_, err := tx.DeleteAddressSpace(acmeLab)
		return err
	})
	update(t, store, func(tx registry.Tx) error {
		if _, err := tx.DeleteSource(acmeLab, use1); err != nil {
			return err
		}
		_, err := tx.DeleteAddressSpace(acmeLab)
		return err
	})
	if _, exists := tenants(t, store)[acme].Spaces["lab"]; exists {
		t.Error("the space survived its release")
	}
}
