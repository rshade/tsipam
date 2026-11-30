package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rshade/tsacl/pkg/policycore/sanitize"

	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/registry/sqlitestore"
)

const historyScopeTailnet = "example.ts.net"

// fixedScopeClock stamps every event 2026-03-01T00:00:00Z, so goldens are
// byte-stable.
func fixedScopeClock() func() time.Time {
	stamp := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	return func() time.Time { return stamp }
}

func mustScope(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// seedHistoryScopes writes one history of tenants, spaces, a site mapping and
// its removal, equal CIDRs in two tenants with a usage change, and one
// default-space pool.
func seedHistoryScopes(t *testing.T) string {
	t.Helper()
	url, path := sqliteURL(t)
	store, err := sqlitestore.Open(path, nil)
	mustScope(t, err)
	ledger := registry.NewLedger(store, nil)
	ledger.SetNow(fixedScopeClock())
	ctx := registry.WithActor(t.Context(), "user:carol@example.com")
	owned := registry.ReservationMetadata{Owner: "alice@example.com", Ticket: "OPS-7"}
	acme := registry.SpaceRef{Tenant: "acme", Name: "corp"}
	globex := registry.SpaceRef{Tenant: "globex", Name: "corp"}

	_, _, _, err = ledger.ReserveTenant(ctx, historyScopeTailnet, "acme", owned)
	mustScope(t, err)
	_, _, err = ledger.ReserveSpace(ctx, historyScopeTailnet, acme, owned)
	mustScope(t, err)
	_, _, _, err = ledger.ReserveTenant(ctx, historyScopeTailnet, "globex", registry.ReservationMetadata{})
	mustScope(t, err)
	_, _, err = ledger.ReserveSpace(ctx, historyScopeTailnet, globex, registry.ReservationMetadata{})
	mustScope(t, err)
	_, _, _, _, err = ledger.ReserveSiteID(ctx, historyScopeTailnet, "3", "hq-vpc", owned)
	mustScope(t, err)
	_, _, _, err = ledger.MapSite(ctx, historyScopeTailnet, acme, "3", "Boston")
	mustScope(t, err)
	_, _, err = ledger.UnmapSite(ctx, historyScopeTailnet, acme, "3")
	mustScope(t, err)
	_, err = ledger.ReserveSubnetPool(ctx, historyScopeTailnet, registry.PoolRequest{
		ReservationMetadata: owned, Space: acme, CIDR: "10.0.0.0/24", Site: "Boston",
	})
	mustScope(t, err)
	_, err = ledger.ReserveSubnetPool(ctx, historyScopeTailnet, registry.PoolRequest{
		ReservationMetadata: owned, Space: acme, CIDR: "10.0.0.0/24", Site: "Boston", Usage: registry.UsageExternal,
	})
	mustScope(t, err)
	_, err = ledger.ReserveSubnetPool(ctx, historyScopeTailnet, registry.PoolRequest{
		ReservationMetadata: owned, Space: globex, CIDR: "10.0.0.0/24", Site: "Berlin",
	})
	mustScope(t, err)
	_, _, err = ledger.ReleaseSubnetPool(ctx, historyScopeTailnet, globex, "10.0.0.0/24")
	mustScope(t, err)
	_, err = ledger.ReserveSubnetPool(ctx, historyScopeTailnet, registry.PoolRequest{
		ReservationMetadata: owned, CIDR: "10.30.0.0/24", Site: "hq-vpc",
	})
	mustScope(t, err)
	mustScope(t, store.Close())
	return url
}

func scopeHistory(t *testing.T, env map[string]string, url string, args ...string) backendRun {
	t.Helper()
	all := append([]string{commandRegistry, "history", "--tailnet", historyScopeTailnet, "--registry", url}, args...)
	got := runBackendCLI(t, env, all...)
	if got.code != exitOK {
		t.Fatalf("history %v = %+v", args, got)
	}
	return got
}

func scopeEvents(t *testing.T, url string, args ...string) []eventOutput {
	t.Helper()
	document, _ := runHistoryJSON(
		t,
		nil,
		append([]string{"--tailnet", historyScopeTailnet, "--registry", url}, args...)...)
	if document.Events == nil {
		t.Fatal("events is absent")
	}
	return *document.Events
}

func TestHistoryScopeGoldens(t *testing.T) {
	t.Parallel()
	url := seedHistoryScopes(t)
	cases := []struct {
		name string
		env  map[string]string
	}{
		{"off", map[string]string{sanitize.LevelEnv: string(sanitize.Off)}},
		{"identity", map[string]string{sanitize.LevelEnv: string(sanitize.Identity), sanitize.KeyEnv: testSanitizeKey}},
		{"strict", map[string]string{sanitize.LevelEnv: string(sanitize.Strict), sanitize.KeyEnv: testSanitizeKey}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			jsonRun := scopeHistory(t, tc.env, url, "--format", formatJSON)
			assertGolden(t, "history-scopes-"+tc.name+".golden.json", []byte(maskRun(t, jsonRun.stdout)))
			humanRun := scopeHistory(t, tc.env, url, "--format", formatHuman)
			assertGolden(t, "history-scopes-"+tc.name+".golden.txt", []byte(humanRun.stdout))
		})
	}
}

func TestHistoryScopeMappingAndUnmapping(t *testing.T) {
	t.Parallel()
	url := seedHistoryScopes(t)
	events := scopeEvents(t, url, "--kind", "site_mapping")
	if got, want := eventKeys(events), []string{"unmap 3", "map 3"}; !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	mapped, unmapped := events[1], events[0]
	if mapped.Kind != "site_mapping" || mapped.Before != nil || mapped.After == nil || mapped.After.Target != "Boston" {
		t.Errorf("map = %+v", mapped)
	}
	if unmapped.Before == nil || unmapped.Before.Target != "Boston" || unmapped.After != nil {
		t.Errorf("unmap = %+v", unmapped)
	}
	if mapped.Tenant != "acme" || mapped.Space != "corp" {
		t.Errorf("map scope = %q/%q, want acme/corp", mapped.Tenant, mapped.Space)
	}
}

func TestHistoryScopeEqualCIDRsInTwoTenants(t *testing.T) {
	t.Parallel()
	url := seedHistoryScopes(t)
	events := scopeEvents(t, url, "--key", "10.0.0.0/24")
	scopes := map[string]bool{}
	for _, event := range events {
		if event.Kind == "subnet_pool" && event.Key == "10.0.0.0/24" {
			scopes[event.Tenant+"/"+event.Space] = true
		}
	}
	if !scopes["acme/corp"] || !scopes["globex/corp"] {
		t.Errorf("scopes = %v, want acme/corp and globex/corp", scopes)
	}
}

func TestHistoryScopeUsageChange(t *testing.T) {
	t.Parallel()
	url := seedHistoryScopes(t)
	events := scopeEvents(t, url, "--kind", "subnet_pool")
	for _, event := range events {
		if event.Tenant != "acme" || event.Action != "reserve" || event.Before == nil {
			continue
		}
		if event.Before.Usage != "" || event.After == nil || event.After.Usage != "external" {
			t.Errorf("usage change = before %+v after %+v", event.Before, event.After)
		}
		return
	}
	t.Fatalf("no usage change among %v", eventKeys(events))
}

func TestHistoryScopeKindFilters(t *testing.T) {
	t.Parallel()
	url := seedHistoryScopes(t)
	cases := []struct {
		kind string
		want []string
	}{
		{"tenant", []string{"reserve globex", "reserve acme"}},
		{"address_space", []string{"reserve corp", "reserve corp"}},
		{"site_mapping", []string{"unmap 3", "map 3"}},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			t.Parallel()
			events := scopeEvents(t, url, "--kind", tc.kind)
			if got := eventKeys(events); !slices.Equal(got, tc.want) {
				t.Errorf("events = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestHistoryScopeNamesRedacted(t *testing.T) {
	t.Parallel()
	url := seedHistoryScopes(t)
	env := map[string]string{sanitize.LevelEnv: string(sanitize.Identity), sanitize.KeyEnv: testSanitizeKey}
	for _, format := range []string{formatJSON, formatHuman} {
		got := scopeHistory(t, env, url, "--kind", "address_space", "--format", format)
		for _, private := range []string{"acme", "globex", "corp", "alice@example.com", "carol@example.com"} {
			if strings.Contains(got.stdout, private) {
				t.Errorf("%s output leaks %q: %s", format, private, got.stdout)
			}
		}
		if !strings.Contains(got.stdout, "address_space") {
			t.Errorf("%s output lost the kind: %s", format, got.stdout)
		}
	}
}

// A name has one placeholder wherever it is printed, so a filter on it must not
// give it another: sanitized outputs are compared with each other.
func TestHistoryKeyFilterKeepsPlaceholders(t *testing.T) {
	t.Parallel()
	url := seedHistoryScopes(t)
	env := map[string]string{sanitize.LevelEnv: string(sanitize.Identity), sanitize.KeyEnv: testSanitizeKey}
	for _, tc := range []struct{ key, kind, placeholder string }{
		{"corp", "address_space", "space"}, {"acme", "tenant", "tenant"}, {"corp", "", "space"}, {"acme", "", "tenant"},
	} {
		unfiltered := scopeHistory(t, env, url, "--format", formatHuman)
		args := []string{"--key", tc.key, "--format", formatHuman}
		if tc.kind != "" {
			args = append(args, "--kind", tc.kind)
		}
		filtered := scopeHistory(t, env, url, args...)
		if filtered.stdout == "" {
			t.Fatalf("no events for %+v", tc)
		}
		for line := range strings.Lines(filtered.stdout) {
			if !strings.Contains(unfiltered.stdout, line) {
				t.Errorf("%+v: line %q is not in the unfiltered history", tc, line)
			}
			if key := strings.Split(line, "\t")[3]; !strings.HasPrefix(key, tc.placeholder+"-") {
				t.Errorf("%+v: key = %q, want a %s placeholder", tc, key, tc.placeholder)
			}
		}
	}
}

func TestRegisterScopeKeySweepsErrors(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{registry.MapTenants.String(), registry.MapAddressSpaces.String()} {
		output, err := sanitize.New(sanitize.Options{
			Level: sanitize.Identity, Tool: toolName, Tailnet: historyScopeTailnet, KeyHex: testSanitizeKey,
		})
		mustScope(t, err)
		registerScopeKey(output, kind, "acme")
		got := sanitizeErrorIfNeeded(errors.New(`"acme" is unknown`), output).Error()
		if strings.Contains(got, "acme") {
			t.Errorf("%s: error leaks the registered name: %s", kind, got)
		}
	}
}

func TestHistoryDefaultSpaceOnlyRendersUnchanged(t *testing.T) {
	t.Parallel()
	url, path := sqliteURL(t)
	store, err := sqlitestore.Open(path, nil)
	mustScope(t, err)
	ledger := registry.NewLedger(store, nil)
	ledger.SetNow(fixedScopeClock())
	owned := registry.ReservationMetadata{Owner: "hq-ops", Ticket: "OPS-1"}
	_, _, _, _, err = ledger.ReserveSiteID(t.Context(), historyScopeTailnet, "7", "hq-vpc", owned)
	mustScope(t, err)
	_, err = ledger.ReserveSubnetPool(t.Context(), historyScopeTailnet, registry.PoolRequest{
		ReservationMetadata: owned, CIDR: "10.20.0.0/24", Site: "hq-vpc",
	})
	mustScope(t, err)
	mustScope(t, store.Close())

	got := scopeHistory(t, nil, url, "--format", formatHuman)
	want := "2026-03-01T00:00:00Z\treserve\tsubnet_pool\t10.20.0.0/24\t-\t-\t" +
		"hq-vpc owner=hq-ops ticket=OPS-1 reserved=2026-03-01T00:00:00Z\t-\n" +
		"2026-03-01T00:00:00Z\treserve\tsite_id\t7\t-\t-\thq-vpc owner=hq-ops ticket=OPS-1 " +
		"reserved=2026-03-01T00:00:00Z\t-\n"
	if got.stdout != want {
		t.Errorf("human output = %q\nwant %q", got.stdout, want)
	}
}
