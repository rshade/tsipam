package main

import (
	"slices"
	"testing"

	"github.com/rshade/tsacl/pkg/policycore/sanitize"

	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/registry/sqlitestore"
)

// seedScopeLists writes two named tenants, one with metadata, spaces in a named
// tenant and in the default tenant, and a mapped site ID with a pool, so that
// every column of tenant list and space list has a value to render.
func seedScopeLists(t *testing.T) string {
	t.Helper()
	url, path := sqliteURL(t)
	store, err := sqlitestore.Open(path, nil)
	mustScope(t, err)
	ledger := registry.NewLedger(store, nil)
	ledger.SetNow(fixedScopeClock())
	ctx := t.Context()
	owned := registry.ReservationMetadata{Owner: "alice@example.com", Ticket: "OPS-7"}
	corp := registry.SpaceRef{Tenant: "acme", Name: "corp"}

	_, _, _, err = ledger.ReserveTenant(ctx, historyScopeTailnet, "acme", owned)
	mustScope(t, err)
	_, _, _, err = ledger.ReserveTenant(ctx, historyScopeTailnet, "globex", registry.ReservationMetadata{})
	mustScope(t, err)
	_, _, err = ledger.ReserveSpace(ctx, historyScopeTailnet, corp, owned)
	mustScope(t, err)
	_, _, err = ledger.ReserveSpace(ctx, historyScopeTailnet,
		registry.SpaceRef{Tenant: "acme", Name: "lab"}, registry.ReservationMetadata{})
	mustScope(t, err)
	_, _, err = ledger.ReserveSpace(ctx, historyScopeTailnet,
		registry.SpaceRef{Tenant: registry.DefaultTenant, Name: "shared"}, registry.ReservationMetadata{})
	mustScope(t, err)
	_, _, _, _, err = ledger.ReserveSiteID(ctx, historyScopeTailnet, "3", "acme-boston", owned)
	mustScope(t, err)
	_, _, _, err = ledger.MapSite(ctx, historyScopeTailnet, corp, "3", "Boston")
	mustScope(t, err)
	_, err = ledger.ReserveSubnetPool(ctx, historyScopeTailnet, registry.PoolRequest{
		ReservationMetadata: owned, Space: corp, CIDR: "10.0.0.0/24", Site: "Boston",
	})
	mustScope(t, err)
	mustScope(t, store.Close())
	return url
}

func TestScopeListGoldens(t *testing.T) {
	t.Parallel()
	url := seedScopeLists(t)
	lists := map[string][]string{
		"tenant-list":        {commandTenant, commandList},
		"space-list-acme":    {commandSpace, commandList, "--tenant", "acme"},
		"space-list-default": {commandSpace, commandList},
	}
	levels := []sanitize.Level{sanitize.Off, sanitize.Identity, sanitize.Strict}
	for name, command := range lists {
		for _, level := range levels {
			t.Run(name+"/"+string(level), func(t *testing.T) {
				t.Parallel()
				env := map[string]string{sanitize.LevelEnv: string(level), sanitize.KeyEnv: testSanitizeKey}
				args := slices.Concat(command, []string{"--tailnet", historyScopeTailnet, "--registry", url})
				jsonRun := runBackendCLI(t, env, append(args, "--format", formatJSON)...)
				humanRun := runBackendCLI(t, env, append(args, "--format", formatHuman)...)
				if jsonRun.code != exitOK || humanRun.code != exitOK {
					t.Fatalf(
						"exit json=%d human=%d: %s %s",
						jsonRun.code,
						humanRun.code,
						jsonRun.stderr,
						humanRun.stderr,
					)
				}
				stem := name + "-" + string(level)
				assertGolden(t, stem+".golden.json", []byte(maskRun(t, jsonRun.stdout)))
				assertGolden(t, stem+".golden.txt", []byte(humanRun.stdout))
			})
		}
	}
}
