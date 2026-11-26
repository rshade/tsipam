package main

import (
	"strings"
	"testing"

	"github.com/rshade/tsipam/internal/registry"
)

// Each test here closes a gap a mutation run found: the code could change in the
// named way and every other test still passed.

// A named tenant's space is looked up in that tenant, and the result says which
// space was searched.
func TestCalcNextFreeInANamedTenantNamesItsSpace(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	led := seedLedger(t, url)
	corp := seedSpace(t, led, "acme", "corp")
	seedPool(t, led, corp, "10.0.0.0/24", "Boston", "")

	run := runScopedCLI(t, forbiddenDevices(t), commandCalc, "next-free", "10.0.0.0/16", "--size", "24",
		"--tenant", "acme", "--space", "corp", "--registry", url, "--format", formatJSON)
	if run.code != exitOK {
		t.Fatalf("exit %d stderr %q", run.code, run.stderr)
	}
	var out outputEnvelope
	if err := decodeData([]byte(run.stdout), &out); err != nil {
		t.Fatal(err)
	}
	if out.FreeBlocks == nil || len(*out.FreeBlocks) != 1 || (*out.FreeBlocks)[0] != "10.0.1.0/24" {
		t.Errorf("free_blocks = %v, want [10.0.1.0/24]", out.FreeBlocks)
	}
	if out.Tenant != "acme" || out.Space != "corp" {
		t.Errorf("scope = %+v, want tenant acme and space corp", out.scopeOutput)
	}
	if !strings.Contains(out.Message, `in space "corp" of tenant "acme"`) {
		t.Errorf("message = %q, want it to name the space and tenant", out.Message)
	}
}

func TestCalcAggregateFromRegistryNamesItsSpace(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	led := seedLedger(t, url)
	seedPool(t, led, seedSpace(t, led, "acme", "corp"), "10.0.0.0/24", "Boston", "")

	run := runScopedCLI(t, forbiddenDevices(t), commandCalc, "aggregate", "--from-registry",
		"--tenant", "acme", "--space", "corp", "--registry", url, "--format", formatJSON)
	if run.code != exitOK {
		t.Fatalf("exit %d stderr %q", run.code, run.stderr)
	}
	var out outputEnvelope
	if err := decodeData([]byte(run.stdout), &out); err != nil {
		t.Fatal(err)
	}
	if out.Tenant != "acme" || out.Space != "corp" {
		t.Errorf("scope = %+v, want tenant acme and space corp", out.scopeOutput)
	}
	if !strings.Contains(out.Message, `in space "corp" of tenant "acme"`) {
		t.Errorf("message = %q, want it to name the space and tenant", out.Message)
	}
}

// An unmapped space allocates without a live read, so --usage can be checked
// with no collector at all.
func TestSubnetAllocateKeepsItsUsage(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	led := seedLedger(t, url)
	seedSpace(t, led, "acme", "plant")

	run := runScopedCLI(t, forbiddenDevices(t), commandSubnet, "allocate", "10.50.0.0/16", "Plant",
		"--size", "24", "--usage", "external", "--tenant", "acme", "--space", "plant",
		"--registry", url, "--format", formatJSON)
	if run.code != exitOK {
		t.Fatalf("exit %d stderr %q", run.code, run.stderr)
	}
	var out outputEnvelope
	if err := decodeData([]byte(run.stdout), &out); err != nil {
		t.Fatal(err)
	}
	if out.Usage != registry.UsageExternal {
		t.Errorf("usage = %q, want %q", out.Usage, registry.UsageExternal)
	}
	list := runScopedCLI(t, forbiddenDevices(t), commandSubnet, commandList,
		"--tenant", "acme", "--space", "plant", "--registry", url)
	if !strings.Contains(list.stdout, "usage=external") {
		t.Errorf("subnet list = %q, want the stored usage", list.stdout)
	}
}

// A plain IPv4 route belongs to the default space: a mapped space counts only the
// via routes of its own site IDs, so the same block stays free there.
func TestCalcNextFreeMappedSpaceIgnoresPlainRoutes(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	led := seedLedger(t, url)
	boston := seedSpace(t, led, registry.DefaultTenant, "Boston")
	seedMapping(t, led, boston, "boston")

	plain := &countingDevices{devices: []deviceRecord{{Name: "router", AdvertisedRoutes: []string{"10.0.0.0/24"}}}}
	run := runScopedCLI(t, plain.list,
		commandCalc, "next-free", "10.0.0.0/16", "--size", "24", "--space", "Boston", "--registry", url)
	if run.code != exitOK || run.stdout != "10.0.0.0/24\n" {
		t.Errorf("exit %d stdout %q, want 10.0.0.0/24", run.code, run.stdout)
	}
	if plain.calls.Load() != 1 {
		t.Errorf("device reads = %d, want 1", plain.calls.Load())
	}
}

// A mistyped --usage is the caller's input error: it is refused before any live
// read or credential check, and its value is swept like any other argument.
func TestSubnetUsageIsCheckedBeforeAnyRead(t *testing.T) {
	t.Parallel()
	for _, leaf := range [][]string{
		{"allocate", "10.0.0.0/16", "hq", "--size", "24"},
		{"reserve", "10.0.0.0/24", "hq"},
	} {
		args := append([]string{commandSubnet}, leaf...)
		args = append(args, "--usage", "acme-dc", "--registry", scopeURL(t.TempDir()), "--sanitize", "identity")
		run := runScopedCLI(t, forbiddenDevices(t), args...)
		if run.code != exitUsage || !strings.Contains(run.stderr, codeValidationError) {
			t.Errorf("%s: exit %d stderr %q, want validation_error", leaf[0], run.code, run.stderr)
		}
		if strings.Contains(run.stderr, "acme-dc") {
			t.Errorf("%s: stderr leaks the usage value: %s", leaf[0], run.stderr)
		}
	}
}

// A prefix given as a site ID is a route everywhere else it is printed, so its
// placeholder in an error is a CIDR's.
func TestSpaceMapSweepsAPrefixAsACIDR(t *testing.T) {
	t.Parallel()
	run := runScopedCLI(t, forbiddenDevices(t), commandSpace, "map", "corp", "10.77.0.0/24",
		"--tenant", "acme", "--registry", scopeURL(t.TempDir()), "--sanitize", "identity")
	if run.code != exitUsage {
		t.Fatalf("exit %d stderr %q, want exit 2", run.code, run.stderr)
	}
	if strings.Contains(run.stderr, "10.77.0.0") || !strings.Contains(run.stderr, "cidr-") {
		t.Errorf("stderr = %q, want the prefix replaced by a CIDR placeholder", run.stderr)
	}
}
