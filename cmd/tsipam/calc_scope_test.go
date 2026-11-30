package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/rshade/tsipam/internal/registry"
)

func TestCalcAggregateFromRegistryReadsOneSpace(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	led := seedLedger(t, url)
	boston := seedSpace(t, led, registry.DefaultTenant, "Boston")
	seedPool(t, led, registry.SpaceRef{}, "10.0.0.0/25", "hq", "")
	seedPool(t, led, boston, "10.0.0.128/25", "boston", "")

	defaults := runScopedCLI(t, forbiddenDevices(t),
		commandCalc, "aggregate", "--from-registry", "--registry", url)
	if defaults.code != exitOK || defaults.stdout != "10.0.0.0/25\n" {
		t.Errorf("default space = exit %d stdout %q, want 10.0.0.0/25", defaults.code, defaults.stdout)
	}

	named := runScopedCLI(t, forbiddenDevices(t),
		commandCalc, "aggregate", "--from-registry", "--space", "Boston", "--registry", url)
	if named.code != exitOK || named.stdout != "10.0.0.128/25\n" {
		t.Errorf("Boston = exit %d stdout %q, want 10.0.0.128/25", named.code, named.stdout)
	}
}

func TestCalcAggregateSpaceRequiresFromRegistry(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		args []string
	}{
		{name: "space", args: []string{"--space", "Boston", "10.0.0.0/24"}},
		{name: "tenant", args: []string{"--tenant", "acme", "10.0.0.0/24"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			args := append([]string{commandCalc, "aggregate"}, testCase.args...)
			// No registry selector here: it would be refused for the same reason,
			// and the case would pass without checking the flag it names.
			run := runScopedCLI(t, forbiddenDevices(t), args...)
			if run.code != exitUsage || run.stdout != "" {
				t.Errorf("exit %d stdout %q, want exit 2 and empty stdout", run.code, run.stdout)
			}
			if !strings.Contains(run.stderr, "--from-registry") {
				t.Errorf("stderr = %q, want it to name --from-registry", run.stderr)
			}
		})
	}
}

func TestCalcAggregateUnknownSpaceIsAnError(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	seedPool(t, seedLedger(t, url), registry.SpaceRef{}, "10.0.0.0/25", "hq", "")

	run := runScopedCLI(t, forbiddenDevices(t),
		commandCalc, "aggregate", "--from-registry", "--space", "Bostn", "--registry", url)
	if run.code != exitUsage || run.stdout != "" {
		t.Errorf("exit %d stdout %q, want exit 2 and empty stdout", run.code, run.stdout)
	}
}

func TestCalcNextFreeSameSearchInTwoSpaces(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	led := seedLedger(t, url)
	boston := seedSpace(t, led, registry.DefaultTenant, "Boston")
	seedSpace(t, led, registry.DefaultTenant, "Lab")
	seedPool(t, led, boston, "10.0.0.0/24", "boston", "")

	inBoston := runScopedCLI(t, forbiddenDevices(t),
		commandCalc, "next-free", "10.0.0.0/16", "--size", "24", "--space", "Boston", "--registry", url)
	if inBoston.code != exitOK || inBoston.stdout != "10.0.1.0/24\n" {
		t.Errorf("Boston = exit %d stdout %q, want 10.0.1.0/24", inBoston.code, inBoston.stdout)
	}
	inLab := runScopedCLI(t, forbiddenDevices(t),
		commandCalc, "next-free", "10.0.0.0/16", "--size", "24", "--space", "Lab", "--registry", url)
	if inLab.code != exitOK || inLab.stdout != "10.0.0.0/24\n" {
		t.Errorf("Lab = exit %d stdout %q, want 10.0.0.0/24", inLab.code, inLab.stdout)
	}
}

func TestCalcNextFreeMappedSpaceReadsOnceForItsOwnRoutes(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	led := seedLedger(t, url)
	boston := seedSpace(t, led, registry.DefaultTenant, "Boston")
	seedMapping(t, led, boston, "boston")
	seedSite(t, led, "4", "chicago")

	otherSite := []deviceRecord{{Name: "router", AdvertisedRoutes: []string{
		"fd7a:115c:a1e0:b1a:0:4:a00:0/120",
	}}}
	counter := &countingDevices{devices: viaRouter()}
	inBoston := runScopedCLI(t, counter.list,
		commandCalc, "next-free", "10.0.0.0/16", "--size", "24", "--space", "Boston", "--registry", url)
	if inBoston.code != exitOK || inBoston.stdout != "10.0.1.0/24\n" {
		t.Errorf("Boston = exit %d stdout %q, want 10.0.1.0/24", inBoston.code, inBoston.stdout)
	}
	if counter.calls.Load() != 1 {
		t.Errorf("Boston device reads = %d, want 1", counter.calls.Load())
	}

	unmappedRoute := &countingDevices{devices: otherSite}
	ignored := runScopedCLI(t, unmappedRoute.list,
		commandCalc, "next-free", "10.0.0.0/16", "--size", "24", "--space", "Boston", "--registry", url)
	if ignored.code != exitOK || ignored.stdout != "10.0.0.0/24\n" {
		t.Errorf("a route of an unmapped site ID = exit %d stdout %q, want 10.0.0.0/24",
			ignored.code, ignored.stdout)
	}
}

func TestCalcNextFreeUnknownSpaceMakesNoLiveRead(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	seedPool(t, seedLedger(t, url), registry.SpaceRef{}, "10.9.0.0/24", "hq", "")

	run := runScopedCLI(t, forbiddenDevices(t),
		commandCalc, "next-free", "10.0.0.0/16", "--size", "24", "--space", "Bostn", "--registry", url)
	if run.code != exitUsage || run.stdout != "" {
		t.Errorf("exit %d stdout %q, want exit 2 and empty stdout", run.code, run.stdout)
	}
	if !strings.Contains(run.stderr, "does not exist") || !strings.Contains(run.stderr, "Bostn") {
		t.Errorf("stderr = %q, want it to name the unknown space", run.stderr)
	}
}

func TestCalcNextFreeCollectorRules(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	led := seedLedger(t, url)
	seedSpace(t, led, registry.DefaultTenant, "Lab")

	stdout, stderr, err := runWithoutCollector(t,
		commandCalc, "next-free", "10.0.0.0/16", "--size", "24", "--space", "Lab", "--registry", url)
	if err != nil || stdout != "10.0.0.0/24\n" {
		t.Errorf("unmapped Lab without a collector = stdout %q, err %v (stderr %q), want 10.0.0.0/24",
			stdout, err, stderr)
	}

	if _, _, err = runWithoutCollector(t,
		commandCalc, "next-free", "10.0.0.0/16", "--size", "24", "--registry", url); err == nil {
		t.Error("default space without a collector ran without a live read")
	}
}

func TestCalcNextFreeMappedSpaceCollectorFailureExitsUsage(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	led := seedLedger(t, url)
	boston := seedSpace(t, led, registry.DefaultTenant, "Boston")
	seedMapping(t, led, boston, "boston")

	counter := &countingDevices{err: errors.New("live read failed")}
	run := runScopedCLI(t, counter.list,
		commandCalc, "next-free", "10.0.0.0/16", "--size", "24", "--space", "Boston", "--registry", url)
	if run.code != exitUsage || run.stdout != "" {
		t.Errorf("exit %d stdout %q, want exit 2 and empty stdout", run.code, run.stdout)
	}
	if counter.calls.Load() != 1 {
		t.Errorf("device reads = %d, want 1", counter.calls.Load())
	}
}
