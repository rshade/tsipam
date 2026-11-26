package hujsonstore_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tailscale/hujson"

	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/registry/hujsonstore"
)

//nolint:gochecknoglobals // immutable fixture
var corp = registry.SpaceRef{Tenant: "acme", Name: "corp"}

// seedRegistry writes content as the HuJSON formatter lays it out, because
// every edit formats the whole file.
func seedRegistry(t *testing.T, content string) string {
	t.Helper()
	formatted, err := hujson.Format([]byte(content))
	if err != nil {
		t.Fatal(err)
	}
	path := regPath(t)
	if err = os.WriteFile(path, formatted, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func registryText(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// unspaced drops the layout and commas, which the formatter changes when a
// neighbor grows.
func unspaced(text string) string {
	return strings.NewReplacer(" ", "", "\t", "", "\n", "", ",", "").Replace(text)
}

func updateFile(path string, fn func(registry.Tx) error) error {
	store := hujsonstore.New(filepath.Dir(path), nil)
	return store.Update(regCtx(), registryTailnet, registry.TxOptions{}, fn)
}

func mustUpdateFile(t *testing.T, path string, fn func(registry.Tx) error) {
	t.Helper()
	if err := updateFile(path, fn); err != nil {
		t.Fatal(err)
	}
}

func viewFile(path string, fn func(registry.Snapshot) error) error {
	store := hujsonstore.New(filepath.Dir(path), nil)
	return store.View(regCtx(), registryTailnet, registry.TxOptions{}, fn)
}

func reservePool(tx registry.Tx) error {
	return tx.PutSubnetPool(
		registry.SpaceRef{}, "10.9.0.0/16", registry.PoolEntry{Site: "hq"},
	)
}

func TestMalformedTenantsMapIsolatesTheDefaultSpace(t *testing.T) {
	t.Parallel()
	for name, tenants := range map[string]string{
		"not an object":     `"tenants": [1, 2]`,
		"duplicate":         `"tenants": {"acme": {}, "acme": {}}`,
		"case variant":      `"tenants": {"acme": {}, "Acme": {}}`,
		"invalid name":      `"tenants": {"a:b": {}}`,
		"reserved variant":  `"tenants": {"Default": {}}`,
		"misspelled map":    `"Tenants": {"acme": {}}`,
		"two spellings":     `"tenants": {}, "TENANTS": {}`,
		"non-object string": `"tenants": "acme"`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := seedRegistry(t, "{\n\t// keep\n\t"+tenants+",\n}\n")
			before := strings.TrimSuffix(registryText(t, path), "}\n")
			mustUpdateFile(t, path, reservePool)
			if got := registryText(t, path); !strings.HasPrefix(got, before) || !strings.Contains(got, "10.9.0.0/16") {
				t.Errorf("registry = %s, want the pool and the malformed bytes unchanged", got)
			}
			err := viewFile(path, func(snap registry.Snapshot) error {
				_, tenantsErr := snap.Tenants()
				return tenantsErr
			})
			if err == nil {
				t.Error("a malformed tenants map was readable")
			}
			err = updateFile(path, func(tx registry.Tx) error {
				_, deleteErr := tx.DeleteSubnetPool(corp, "10.1.0.0/16")
				return deleteErr
			})
			if err == nil || !strings.Contains(err.Error(), "cannot determine whether") {
				t.Errorf("release inside a malformed map = %v, want it to fail closed", err)
			}
		})
	}
}

func TestMalformedTenantIsolatesTheOthers(t *testing.T) {
	t.Parallel()
	for name, tenant := range map[string]string{
		"not an object":         `[]`,
		"null":                  `null`,
		"metadata type":         `{"owner": 3}`,
		"metadata control char": `{"owner": "a\u0007b"}`,
		"reserved-at":           `{"reservedAt": "yesterday"}`,
		"misspelled field":      `{"addressspaces": {}}`,
		"duplicate field":       `{"owner": "a", "owner": "b"}`,
		"spaces type":           `{"addressSpaces": 1}`,
		"space type":            `{"addressSpaces": {"corp": "x"}}`,
		"reserved space":        `{"addressSpaces": {"tailnet": {}}}`,
		"space case variant":    `{"addressSpaces": {"corp": {}, "Corp": {}}}`,
		"space name":            `{"addressSpaces": {"a/b": {}}}`,
		"sites type":            `{"addressSpaces": {"corp": {"sites": []}}}`,
		"site ID":               `{"addressSpaces": {"corp": {"sites": {"70000": "Boston"}}}}`,
		"site ID twice":         `{"addressSpaces": {"corp": {"sites": {"3": "Boston", "03": "Boston"}}}}`,
		"site ID in two spaces": `{"addressSpaces": {"corp": {"sites": {"3": "B"}}, "lab": {"sites": {"3": "B"}}}}`,
		"site value":            `{"addressSpaces": {"corp": {"sites": {"3": null}}}}`,
		"pool key":              `{"addressSpaces": {"corp": {"subnetPools": {"10.0.0.1/8": "a"}}}}`,
		"pool overlap":          `{"addressSpaces": {"corp": {"subnetPools": {"10.0.0.0/8": "a", "10.1.0.0/16": "b"}}}}`,
		"pool usage":            `{"addressSpaces": {"corp": {"subnetPools": {"10.0.0.0/8": {"site": "a", "usage": "x"}}}}}`,
		"pool site":             `{"addressSpaces": {"corp": {"subnetPools": {"10.0.0.0/8": ""}}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := seedRegistry(t, "{\n\"tenants\": {\n\"acme\": "+tenant+
				",\n\"globex\": {\"addressSpaces\": {\"corp\": {}}},\n},\n}\n")
			globex := registry.SpaceRef{Tenant: "globex", Name: "corp"}
			mustUpdateFile(t, path, func(tx registry.Tx) error {
				return tx.PutSubnetPool(globex, "10.1.0.0/16", registry.PoolEntry{Site: "hq"})
			})
			if got := registryText(t, path); !strings.Contains(unspaced(got), unspaced(`"acme":`+tenant)) {
				t.Errorf("registry = %s, want the malformed tenant unchanged", got)
			}
			err := viewFile(path, func(snap registry.Snapshot) error {
				if names, namesErr := snap.Tenants(); namesErr != nil || len(names) != 2 {
					t.Errorf("Tenants() = %v, %v; want both names", names, namesErr)
				}
				_, _, tenantErr := snap.Tenant("acme")
				if _, poolsErr := snap.SubnetPools(corp); poolsErr == nil {
					t.Error("pools of the malformed tenant were readable")
				}
				return tenantErr
			})
			if err == nil {
				t.Error("the malformed tenant was readable")
			}
			store := hujsonstore.New(filepath.Dir(path), nil)
			opts := registry.TxOptions{Require: []registry.MapKind{registry.MapTenants}}
			err = store.View(regCtx(), registryTailnet, opts, func(registry.Snapshot) error { return nil })
			if err == nil {
				t.Error("a Require of every tenant passed")
			}
		})
	}
}

// A tenant that is invalid for another reason still claims the site IDs it maps,
// as the SQLite backend's key would: the other mapping cannot be trusted either.
func TestSiteIDMappedByAnInvalidTenantStillCounts(t *testing.T) {
	t.Parallel()
	path := seedRegistry(t, `{"tenants": {
		"acme": {"addressSpaces": {"corp": {"sites": {"3": "Boston"}, "subnetPools": {"10.44.0.1/16": "Boston"}}}},
		"globex": {"addressSpaces": {"corp": {"sites": {"3": "Chicago"}}}},
		"initech": {"addressSpaces": {"corp": {"sites": {"4": "Boston"}}}},
	}}`)
	for tenant, wantErr := range map[string]bool{"acme": true, "globex": true, "initech": false} {
		err := viewFile(path, func(snap registry.Snapshot) error {
			_, _, tenantErr := snap.Tenant(tenant)
			return tenantErr
		})
		if (err != nil) != wantErr {
			t.Errorf("tenant %s error = %v, want an error: %t", tenant, err, wantErr)
		}
	}
}

func TestSiteIDMappedByTwoTenantsMakesBothInvalid(t *testing.T) {
	t.Parallel()
	path := seedRegistry(t, `{"tenants": {
		"acme": {"addressSpaces": {"corp": {"sites": {"3": "Boston"}}}},
		"globex": {"addressSpaces": {"corp": {"sites": {"03": "Boston"}}}},
		"initech": {"addressSpaces": {"corp": {"sites": {"4": "Boston"}}}},
	}}`)
	for tenant, wantErr := range map[string]bool{"acme": true, "globex": true, "initech": false} {
		err := viewFile(path, func(snap registry.Snapshot) error {
			_, _, tenantErr := snap.Tenant(tenant)
			return tenantErr
		})
		if (err != nil) != wantErr {
			t.Errorf("tenant %s error = %v, want an error: %t", tenant, err, wantErr)
		}
	}
}

func TestSpaceEditsKeepUnknownFieldsAndComments(t *testing.T) {
	t.Parallel()
	const seed = `{
	"tenants": {
		"acme": {
			// why acme exists
			"owner": "old",
			"tenantFuture": {"a": 1},
			"addressSpaces": {
				"corp": {
					"ticket": "T-1",
					"spaceFuture": [1, 2],
					"sites": {
						// the first router
						"03": "Boston",
					},
					"subnetPools": {
						// the first pool
						"10.1.0.0/16": "Boston",
					},
				},
			},
		},
	},
}
`
	keep := []string{
		"// why acme exists", `"tenantFuture": {"a": 1}`, `"spaceFuture": [1, 2]`,
		"// the first router\n\t\t\t\t\t\t\"03\": \"Boston\"",
		"// the first pool\n\t\t\t\t\t\t\"10.1.0.0/16\": \"Boston\"",
	}
	for name, edit := range map[string]func(registry.Tx) error{
		"tenant metadata": func(tx registry.Tx) error {
			return tx.PutTenant("acme", registry.ReservationMetadata{Owner: "new", Ticket: "T-9"})
		},
		"space metadata": func(tx registry.Tx) error {
			return tx.PutAddressSpace(corp, registry.ReservationMetadata{Owner: "new"})
		},
		"map":   func(tx registry.Tx) error { return tx.PutSiteMapping(corp, "4", "Chicago") },
		"remap": func(tx registry.Tx) error { return tx.PutSiteMapping(corp, "3", "Boston") },
		"unmap": func(tx registry.Tx) error {
			if err := tx.PutSiteMapping(corp, "4", "Chicago"); err != nil {
				return err
			}
			_, err := tx.DeleteSiteMapping(corp, "4")
			return err
		},
		"pool": func(tx registry.Tx) error {
			return tx.PutSubnetPool(corp, "10.2.0.0/16", registry.PoolEntry{
				Site: "Chicago", Usage: registry.UsageExternal,
			})
		},
		"another tenant": func(tx registry.Tx) error {
			return errors.Join(
				tx.PutTenant("globex", registry.ReservationMetadata{}),
				tx.PutAddressSpace(
					registry.SpaceRef{Tenant: registry.DefaultTenant, Name: "corp"}, registry.ReservationMetadata{},
				),
			)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := seedRegistry(t, seed)
			before := registryText(t, path)
			mustUpdateFile(t, path, edit)
			got := registryText(t, path)
			for _, want := range keep {
				if !strings.Contains(got, want) {
					t.Errorf("registry lost %q:\n%s", want, got)
				}
			}
			if name != "remap" && name != "unmap" && got == before {
				t.Error("the edit changed nothing")
			}
		})
	}
}

func TestSpacePutThatWouldInvalidateTheTenantChangesNothing(t *testing.T) {
	t.Parallel()
	const seed = `{"tenants": {"acme": {"addressSpaces": {"corp": {"subnetPools": {"10.0.0.0/8": "a"}}}}}}`
	path := seedRegistry(t, seed)
	before := registryText(t, path)
	err := updateFile(path, func(tx registry.Tx) error {
		putErr := tx.PutSubnetPool(corp, "10.1.0.0/16", registry.PoolEntry{Site: "b"})
		if putErr == nil {
			t.Error("an overlapping pool was accepted")
		}
		if tenant, _, readErr := tx.Tenant("acme"); readErr != nil || len(tenant.Spaces["corp"].Pools) != 1 {
			t.Errorf("after the refusal, tenant = %+v, %v", tenant, readErr)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := registryText(t, path); got != before {
		t.Errorf("registry = %s, want it unchanged", got)
	}
}

func TestNullTenantMapsAreAbsent(t *testing.T) {
	t.Parallel()
	for name, seed := range map[string]string{
		"tenants": `{"tenants": null}`,
		"spaces":  `{"tenants": {"acme": {"addressSpaces": null}}}`,
		"contents": `{"tenants": {"acme": {"addressSpaces": {
			"corp": {"sites": null, "subnetPools": null}}}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := seedRegistry(t, seed)
			mustUpdateFile(t, path, func(tx registry.Tx) error {
				return errors.Join(
					tx.PutTenant("acme", registry.ReservationMetadata{}),
					tx.PutAddressSpace(corp, registry.ReservationMetadata{}),
					tx.PutSiteMapping(corp, "3", "Boston"),
					tx.PutSubnetPool(corp, "10.1.0.0/16", registry.PoolEntry{Site: "Boston"}),
				)
			})
		})
	}
}

func TestPoolUsage(t *testing.T) {
	t.Parallel()
	const seed = "{\"subnetPools\":{\"10.0.0.0/24\":\"hq\",\"10.1.0.0/24\":{\"site\":\"hq\",\"usage\":\"external\"}," +
		"\"10.2.0.0/24\":{\"site\":\"hq\",\"usage\":\"routed\"}}}\n"
	path := seedRegistry(t, seed)
	err := viewFile(path, func(snap registry.Snapshot) error {
		pools, readErr := snap.SubnetPools(registry.SpaceRef{})
		for cidr, external := range map[string]bool{
			"10.0.0.0/24": false, "10.1.0.0/24": true, "10.2.0.0/24": false,
		} {
			if pools[cidr].External() != external {
				t.Errorf("%s external = %t, want %t", cidr, !external, external)
			}
		}
		return readErr
	})
	if err != nil {
		t.Fatal(err)
	}
	mustUpdateFile(t, path, reservePool)
	got := registryText(t, path)
	for _, want := range []string{`"10.0.0.0/24": "hq",`, `"10.9.0.0/16": "hq"`} {
		if !strings.Contains(got, want) {
			t.Errorf("registry = %s, want %s", got, want)
		}
	}
}

func TestUnknownPoolUsageIsRefused(t *testing.T) {
	t.Parallel()
	for _, usage := range []string{`"transit"`, `""`, `"External"`, `3`} {
		path := seedRegistry(t, `{"subnetPools": {"10.0.0.0/24": {"site": "hq", "usage": `+usage+`}}}`)
		err := viewFile(path, func(snap registry.Snapshot) error {
			_, readErr := snap.SubnetPools(registry.SpaceRef{})
			return readErr
		})
		if err == nil {
			t.Errorf("usage %s was accepted", usage)
		}
		if _, err = registry.NormalizeUsage(strings.Trim(usage, `"`)); usage != `""` && err == nil {
			t.Errorf("caller usage %s was accepted", usage)
		}
	}
}

func TestIdentityValuesCoverTenantsValidOrNot(t *testing.T) {
	t.Parallel()
	path := seedRegistry(t, `{"tenants": {
		"acme": {"owner": "tenant-owner", "addressSpaces": {
			"corp": {"Owner": "space-owner", "sites": {"3": "Boston", "swapped-site": "4"}, "subnetPools": {
				"10.0.0.1/8": {"site": "pool-site", "owner": "pool-owner"}, "10.2.0.0/16": "Chicago",
			}},
		}},
		"bad tenant!": {"AddressSpaces": {"lab": {"Sites": {"5": "Austin"}, "subnetpools": {"10.3.0.0/16": "Denver"}}}},
		"scalar": 7,
	}, "Tenants": {"second": {}}}`)
	got := hujsonstore.New(filepath.Dir(path), nil).IdentityValues(regCtx(), registryTailnet, false)
	for _, check := range []struct {
		kind   string
		values []string
		want   []string
	}{
		{"tenants", got.Tenants, []string{"acme", "bad tenant!", "scalar", "second"}},
		{"spaces", got.Spaces, []string{"corp", "lab"}},
		{"sites", got.Sites, []string{"Boston", "swapped-site", "pool-site", "Chicago", "Austin", "Denver"}},
		{"CIDRs", got.CIDRs, []string{"10.0.0.1/8", "10.2.0.0/16", "10.3.0.0/16"}},
		{"owners", got.Owners, []string{"tenant-owner", "space-owner", "pool-owner"}},
	} {
		for _, want := range check.want {
			if !slices.Contains(check.values, want) {
				t.Errorf("%s = %v, want %s included", check.kind, check.values, want)
			}
		}
	}
}

func TestMalformedTenantDoesNotBlockTheLedger(t *testing.T) {
	t.Parallel()
	for name, tenants := range map[string]string{
		"map":    `"tenants": [],`,
		"tenant": `"tenants": {"acme": {"owner": 3}, "globex": {"addressSpaces": {"corp": {}}}},`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := seedRegistry(t, `{"siteIDs": {"3": "Boston"}, `+tenants+`}`)
			led := ledgerAt(path)
			if _, changed, err := led.ReleaseSiteID(regCtx(), registryTailnet, "3"); err != nil || !changed {
				t.Errorf("ReleaseSiteID = %t, %v; want the reservation removed", changed, err)
			}
			if _, err := led.ListTenants(regCtx(), registryTailnet); err == nil {
				t.Error("a list of every tenant passed")
			}
			_, _, _, err := led.MapSite(
				regCtx(),
				registryTailnet,
				registry.SpaceRef{Tenant: "globex", Name: "corp"},
				"3",
				"",
			)
			if err == nil || strings.Contains(err.Error(), "not reserved") {
				t.Errorf("MapSite = %v, want it refused because a tenant cannot be read", err)
			}
			if name == "map" {
				return
			}
			spaces, err := led.ListSpaces(regCtx(), registryTailnet, "globex")
			if err != nil || len(spaces) != 1 {
				t.Errorf("spaces of globex = %+v, %v", spaces, err)
			}
		})
	}
}
