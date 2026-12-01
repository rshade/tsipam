package hujsonstore_test

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/registry/hujsonstore"
)

const secretValue = "SECRETVALUE123"

func TestMalformedSourceInvalidatesItsTenantWithoutItsValue(t *testing.T) {
	t.Parallel()
	for name, sources := range map[string]string{
		"unknown setting":   `{"use1": {"type": "aws-vpc", "settings": {"region": "us-east-1", "secret_access_key": "` + secretValue + `"}}}`,
		"bad setting value": `{"use1": {"type": "aws-vpc", "settings": {"region": "` + secretValue + `"}}}`,
		"missing required":  `{"use1": {"type": "aws-vpc", "settings": {"vpc": "vpc-0a1b2c3d"}}}`,
		"unknown type":      `{"use1": {"type": "gcp-vpc", "settings": {"region": "` + secretValue + `"}}}`,
		"missing type":      `{"use1": {"settings": {"region": "us-east-1"}}}`,
		"type not a string": `{"use1": {"type": 7}}`,
		"repeated setting":  `{"use1": {"type": "aws-vpc", "settings": {"region": "us-east-1", "region": "` + secretValue + `"}}}`,
		"setting number":    `{"use1": {"type": "aws-vpc", "settings": {"region": 7}}}`,
		"settings type":     `{"use1": {"type": "aws-vpc", "settings": ["` + secretValue + `"]}}`,
		"source type":       `{"use1": "aws-vpc"}`,
		"sources type":      `[]`,
		"source name":       `{"a/b": {"type": "aws-vpc", "settings": {"region": "us-east-1"}}}`,
		"case variant":      `{"use1": {"type": "aws-vpc", "settings": {"region": "us-east-1"}}, "USE1": {"type": "aws-vpc", "settings": {"region": "us-east-1"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := seedRegistry(t, `{"tenants": {
				"acme": {"addressSpaces": {"corp": {"sources": `+sources+`}}},
				"globex": {"addressSpaces": {"corp": {}}},
			}}`)
			err := viewFile(path, func(snap registry.Snapshot) error {
				_, _, tenantErr := snap.Tenant("acme")
				return tenantErr
			})
			if err == nil {
				t.Fatal("the tenant with a malformed source was readable")
			}
			if strings.Contains(err.Error(), secretValue) {
				t.Errorf("error %q contains a setting value", err)
			}
			globex := registry.SpaceRef{Tenant: "globex", Name: "corp"}
			mustUpdateFile(t, path, func(tx registry.Tx) error {
				return tx.PutSubnetPool(globex, "10.1.0.0/16", registry.PoolEntry{Site: "hq"})
			})
		})
	}
}

func TestSourceEditsKeepComments(t *testing.T) {
	t.Parallel()
	path := seedRegistry(t, `{"tenants": {"acme": {"addressSpaces": {"corp": {
		"sources": {
			// the production account
			"use1": {"type": "aws-vpc", "settings": {"region": "us-east-1"}},
			"usw2": {"type": "aws-vpc", "settings": {"region": "us-west-2"}},
		},
	}}}}}`)
	west := registry.SourceEntry{
		Type: "aws-vpc", Settings: map[string]string{"region": "eu-west-1", "resource": "subnet"},
	}
	mustUpdateFile(t, path, func(tx registry.Tx) error {
		if err := tx.PutSource(corp, "euw1", west); err != nil {
			return err
		}
		_, err := tx.DeleteSource(corp, "usw2")
		return err
	})
	got := registryText(t, path)
	if !strings.Contains(got, "// the production account") {
		t.Errorf("registry lost its comment:\n%s", got)
	}
	err := viewFile(path, func(snap registry.Snapshot) error {
		tenant, _, tenantErr := snap.Tenant("acme")
		want := map[string]registry.SourceEntry{
			"use1": {Type: "aws-vpc", Settings: map[string]string{"region": "us-east-1"}},
			"euw1": west,
		}
		if !reflect.DeepEqual(tenant.Spaces["corp"].Sources, want) {
			t.Errorf("sources = %+v, want %+v", tenant.Spaces["corp"].Sources, want)
		}
		return tenantErr
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSourcesAreAddedToASpaceWithoutThem(t *testing.T) {
	t.Parallel()
	path := seedRegistry(t, `{"tenants": {"acme": {"addressSpaces": {"corp": {"owner": "netops"}}}}}`)
	mustUpdateFile(t, path, func(tx registry.Tx) error {
		return tx.PutSource(corp, "use1", registry.SourceEntry{
			Type: "aws-vpc", Settings: map[string]string{"region": "us-east-1"},
		})
	})
	want := `"sources":{"use1":{"type":"aws-vpc""settings":{"region":"us-east-1"}}}`
	if got := registryText(t, path); !strings.Contains(unspaced(got), want) {
		t.Errorf("registry = %s, want %s", got, want)
	}
}

func TestIdentityValuesCoverSourcesValidOrNot(t *testing.T) {
	t.Parallel()
	path := seedRegistry(t, `{"tenants": {"acme": {"addressSpaces": {
		"corp": {"sources": {"use1": {"type": "aws-vpc", "settings": {"region": "us-east-1", "profile": "prod-ro"}}}},
		"lab": {"sources": {"bad name!": {"type": "aws-vpc", "settings": {"secret_access_key": "`+secretValue+`"}}}},
	}}}}`)
	got := hujsonstore.New(filepath.Dir(path), nil).IdentityValues(regCtx(), registryTailnet, false)
	for _, want := range []string{"use1", "bad name!"} {
		if !slices.Contains(got.Sources, want) {
			t.Errorf("sources = %v, want %s included", got.Sources, want)
		}
	}
	for _, want := range []string{"us-east-1", "prod-ro", secretValue} {
		if !slices.Contains(got.SettingValues, want) {
			t.Errorf("setting values = %v, want %s included", got.SettingValues, want)
		}
	}
}

func TestListingOneTenantsSourcesIgnoresAnotherInvalidTenant(t *testing.T) {
	t.Parallel()
	path := seedRegistry(t, `{"tenants": {
		"acme": {"addressSpaces": {"prod": {"sources": {"use1": {"type": "aws-vpc", "settings": {"region": "us-east-1"}}}}}},
		"globex": {"addressSpaces": {"prod": {"sources": {"bad": {"type": "gcp-vpc"}}}}},
	}}`)
	ledger := registry.NewLedger(hujsonstore.New(filepath.Dir(path), nil), nil)
	listings, err := ledger.ListSources(regCtx(), registryTailnet, "acme", "")
	if err != nil || len(listings) != 1 || listings[0].Name != "use1" {
		t.Errorf("acme's sources = %+v, %v; want use1 despite globex", listings, err)
	}
	if _, err = ledger.ListSources(regCtx(), registryTailnet, "", ""); err == nil {
		t.Error("listing every tenant passed with an invalid one")
	}
}

func TestAddingToOneTenantIgnoresAnotherInvalidTenant(t *testing.T) {
	t.Parallel()
	path := seedRegistry(t, `{"tenants": {
		"acme": {"addressSpaces": {"corp": {}}},
		"globex": {"addressSpaces": {"prod": {"sources": {"bad": {"type": "gcp-vpc"}}}}},
	}}`)
	ledger := registry.NewLedger(hujsonstore.New(filepath.Dir(path), nil), nil)
	changed, err := ledger.AddSource(regCtx(), registryTailnet, corp, "use1", registry.SourceEntry{
		Type: "aws-vpc", Settings: map[string]string{"region": "us-east-1"},
	})
	if err != nil || !changed {
		t.Errorf("AddSource in acme = %v, %v; want it written despite globex", changed, err)
	}
}
