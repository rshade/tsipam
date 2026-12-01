package storetest

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/rshade/tsipam/internal/registry"
)

func runSourceRules(t *testing.T, newStore NewStore) {
	t.Helper()
	for _, testCase := range []struct {
		name string
		run  func(*testing.T, *registry.Ledger)
	}{
		{"invalid input contacts nothing", sourceRulesInvalid},
		{"repeats and collisions", sourceRulesRepeats},
		{"a case variant collides", sourceRulesCaseVariant},
		{"removal leaves pools", sourceRulesRemove},
		{"a source keeps its space in use", sourceRulesInUse},
		{"lists", sourceRulesLists},
		{"rehearsal", sourceRulesRehearsal},
	} {
		t.Run("source rules/"+testCase.name, func(t *testing.T) {
			t.Parallel()
			testCase.run(t, spaceLedger(t, newStore(t)))
		})
	}
}

func addSource(led *registry.Ledger, space registry.SpaceRef, name string, entry registry.SourceEntry) (bool, error) {
	return led.AddSource(context.Background(), contractTailnet, space, name, entry)
}

func sourceRulesInvalid(t *testing.T, led *registry.Ledger) {
	t.Helper()
	const secret = "SECRET-VALUE"
	for name, call := range map[string]func() (bool, error){
		"the default space": func() (bool, error) { return addSource(led, registry.SpaceRef{}, use1, eastSource()) },
		"a bad name":        func() (bool, error) { return addSource(led, acmeCorp, "a/b", eastSource()) },
		"an unknown type": func() (bool, error) {
			return addSource(led, acmeCorp, use1, registry.SourceEntry{Type: "gcp-vpc"})
		},
		"a missing required setting": func() (bool, error) {
			return addSource(led, acmeCorp, use1, registry.SourceEntry{Type: awsVPC})
		},
		"a credential": func() (bool, error) {
			return addSource(led, acmeCorp, use1, registry.SourceEntry{
				Type: awsVPC, Settings: map[string]string{region: "us-east-1", "secret_access_key": secret},
			})
		},
		"an absent space": func() (bool, error) {
			return addSource(led, registry.SpaceRef{Tenant: acme, Name: "absent"}, use1, eastSource())
		},
	} {
		changed, err := call()
		if _, invalid := errors.AsType[*registry.InvalidInputError](err); !invalid || changed {
			t.Errorf("%s: changed = %v, error = %v; want invalid input", name, changed, err)
		}
		if err != nil && strings.Contains(err.Error(), secret) {
			t.Errorf("%s: error %q contains a setting value", name, err)
		}
	}
	assertNoSources(t, led)
}

func sourceRulesRepeats(t *testing.T, led *registry.Ledger) {
	t.Helper()
	for index, want := range []bool{true, false} {
		if changed, err := addSource(led, acmeCorp, use1, eastSource()); err != nil || changed != want {
			t.Errorf("add %d: changed = %v, error = %v; want %v", index+1, changed, err, want)
		}
	}
	west := registry.SourceEntry{Type: awsVPC, Settings: map[string]string{region: usWest}}
	_, err := addSource(led, acmeCorp, use1, west)
	if collision, ok := errors.AsType[*registry.SourceCollisionError](err); !ok || collision.Name != use1 {
		t.Errorf("another region under the same name: error = %v, want a source collision", err)
	}
	if err != nil && strings.Contains(err.Error(), usWest) {
		t.Errorf("collision %q contains a setting value", err)
	}
	if changed, addErr := addSource(led, globexCorp, use1, west); addErr != nil || !changed {
		t.Errorf("another tenant's same name: changed = %v, error = %v; want a new declaration", changed, addErr)
	}
	listings := listSources(t, led, acme, "")
	if len(listings) != 1 || !listings[0].Entry.Equal(eastSource()) {
		t.Errorf("acme's sources = %+v, want only the first declaration", listings)
	}
}

func sourceRulesRemove(t *testing.T, led *registry.Ledger) {
	t.Helper()
	ctx := context.Background()
	if _, err := led.ReserveSubnetPool(ctx, contractTailnet, registry.PoolRequest{
		Space: acmeCorp, CIDR: ruleCIDR, Site: boston,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := addSource(led, acmeCorp, use1, eastSource()); err != nil {
		t.Fatal(err)
	}
	for index, want := range []bool{true, false} {
		if changed, err := led.RemoveSource(ctx, contractTailnet, acmeCorp, use1); err != nil || changed != want {
			t.Errorf("remove %d: changed = %v, error = %v; want %v", index+1, changed, err, want)
		}
	}
	pools, err := led.ListSubnetPools(ctx, contractTailnet, acmeCorp)
	if err != nil || len(pools) != 1 || pools[0].CIDR != ruleCIDR {
		t.Errorf("pools after removing the source = %+v, %v; want %s unchanged", pools, err, ruleCIDR)
	}
}

func sourceRulesInUse(t *testing.T, led *registry.Ledger) {
	t.Helper()
	if _, err := addSource(led, acmeLab, use1, eastSource()); err != nil {
		t.Fatal(err)
	}
	_, err := led.ReleaseSpace(context.Background(), contractTailnet, acmeLab)
	if inUse, ok := errors.AsType[*registry.InUseError](err); !ok || !strings.Contains(inUse.Reason, "1 source(s)") {
		t.Errorf("releasing a space with a source: error = %v, want in use for its source", err)
	}
}

func sourceRulesLists(t *testing.T, led *registry.Ledger) {
	t.Helper()
	if got := listSources(t, led, "", ""); got == nil || len(got) != 0 {
		t.Errorf("no sources = %#v, want an empty, non-nil list", got)
	}
	for _, declaration := range []struct {
		space registry.SpaceRef
		name  string
	}{{globexCorp, use1}, {acmeLab, "b"}, {acmeCorp, "z"}, {acmeCorp, "a"}} {
		if _, err := addSource(led, declaration.space, declaration.name, eastSource()); err != nil {
			t.Fatal(err)
		}
	}
	order := func(listings []registry.SourceListing) []string {
		out := make([]string, len(listings))
		for i, listing := range listings {
			out[i] = listing.Space.Tenant + "/" + listing.Space.Name + "/" + listing.Name
		}
		return out
	}
	for _, check := range []struct {
		tenant, space string
		want          []string
	}{
		{"", "", []string{"acme/corp/a", "acme/corp/z", "acme/lab/b", "globex/corp/use1"}},
		{globex, "", []string{"globex/corp/use1"}},
		{acme, "lab", []string{"acme/lab/b"}},
	} {
		if got := order(listSources(t, led, check.tenant, check.space)); !reflect.DeepEqual(got, check.want) {
			t.Errorf("ListSources(%q, %q) = %v, want %v", check.tenant, check.space, got, check.want)
		}
	}
	if _, err := led.ListSources(context.Background(), contractTailnet, acme, "absent"); err == nil {
		t.Error("listing an absent space succeeded")
	}
}

func sourceRulesRehearsal(t *testing.T, led *registry.Ledger) {
	t.Helper()
	rehearsed, err := addSource(led.Rehearsal(), acmeCorp, use1, eastSource())
	if err != nil || !rehearsed {
		t.Fatalf("rehearsed add: changed = %v, error = %v; want a change", rehearsed, err)
	}
	assertNoSources(t, led)
	if committed, addErr := addSource(led, acmeCorp, use1, eastSource()); addErr != nil || committed != rehearsed {
		t.Errorf("committed add = %v, %v; want the rehearsal's %v", committed, addErr, rehearsed)
	}
	removed, removeErr := led.Rehearsal().RemoveSource(context.Background(), contractTailnet, acmeCorp, use1)
	if removeErr != nil || !removed {
		t.Errorf("rehearsed remove = %v, %v; want a change", removed, removeErr)
	}
	if len(listSources(t, led, acme, "")) != 1 {
		t.Error("a rehearsed removal removed the source")
	}
}

func listSources(t *testing.T, led *registry.Ledger, tenant, space string) []registry.SourceListing {
	t.Helper()
	listings, err := led.ListSources(context.Background(), contractTailnet, tenant, space)
	if err != nil {
		t.Fatal(err)
	}
	return listings
}

func assertNoSources(t *testing.T, led *registry.Ledger) {
	t.Helper()
	if got := listSources(t, led, "", ""); len(got) != 0 {
		t.Errorf("sources = %+v, want none", got)
	}
}

func sourceRulesCaseVariant(t *testing.T, led *registry.Ledger) {
	t.Helper()
	if _, err := addSource(led, acmeCorp, use1, eastSource()); err != nil {
		t.Fatal(err)
	}
	_, err := addSource(led, acmeCorp, "USE1", eastSource())
	if collision, ok := errors.AsType[*registry.NameCollisionError](err); !ok || collision.Existing != use1 {
		t.Errorf("a case variant: error = %v, want a name collision with %s", err, use1)
	}
	if got := listSources(t, led, acme, ""); len(got) != 1 {
		t.Errorf("sources = %+v, want only %s", got, use1)
	}
}
