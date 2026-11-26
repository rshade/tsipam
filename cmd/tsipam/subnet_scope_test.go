package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rshade/tsacl/pkg/policycore/sanitize"

	"github.com/rshade/tsipam/internal/diagnostics"
	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/registry/backend"
)

// scopeTailnet is the registry key every scoped test seeds and reads: the
// tailnet a command without TAILSCALE_TAILNET resolves to.
const scopeTailnet = "local"

// scopeReservedAt fixes the timestamp of every seeded or allocated pool, so a
// golden is a byte-for-byte comparison.
const scopeReservedAt = "2026-01-15T09:00:00Z"

// scopeURL is a registry URL for dir on the file backend.
func scopeURL(dir string) string {
	return "file://" + dir
}

// sqliteScopeURL is a registry URL for a new SQLite database in a temp dir.
func sqliteScopeURL(t *testing.T) string {
	t.Helper()
	return "sqlite://" + filepath.Join(t.TempDir(), "tsipam.db")
}

// seedLedger opens the registry at url for seeding through the same Ledger the
// service uses, so seeded state obeys every rule the commands enforce.
func seedLedger(t *testing.T, url string) *registry.Ledger {
	t.Helper()
	selector, err := backend.Parse(url)
	if err != nil {
		t.Fatalf("parsing %s: %v", url, err)
	}
	store, err := backend.Open(selector, nil)
	if err != nil {
		t.Fatalf("opening %s: %v", url, err)
	}
	t.Cleanup(func() {
		if closer, ok := store.(io.Closer); ok {
			if closeErr := closer.Close(); closeErr != nil {
				t.Errorf("closing %s: %v", url, closeErr)
			}
		}
	})
	return registry.NewLedger(store, nil)
}

func seedTenant(t *testing.T, led *registry.Ledger, name string) {
	t.Helper()
	if _, _, _, err := led.ReserveTenant(t.Context(), scopeTailnet, name, registry.ReservationMetadata{}); err != nil {
		t.Fatalf("seeding tenant %s: %v", name, err)
	}
}

func seedSpace(t *testing.T, led *registry.Ledger, tenant, name string) registry.SpaceRef {
	t.Helper()
	ref, err := registry.NormalizeSpaceRef(tenant, name)
	if err != nil {
		t.Fatalf("seeding space %s/%s: %v", tenant, name, err)
	}
	if ref.Tenant != registry.DefaultTenant {
		seedTenant(t, led, tenant)
	}
	if _, _, err = led.ReserveSpace(t.Context(), scopeTailnet, ref, registry.ReservationMetadata{}); err != nil {
		t.Fatalf("seeding space %s/%s: %v", tenant, name, err)
	}
	return ref
}

func seedSite(t *testing.T, led *registry.Ledger, id, site string) {
	t.Helper()
	if _, _, _, _, err := led.ReserveSiteID(
		t.Context(),
		scopeTailnet,
		id,
		site,
		registry.ReservationMetadata{},
	); err != nil {
		t.Fatalf("seeding site ID %s for %s: %v", id, site, err)
	}
}

// seedMapping reserves site ID 3 for site and maps it into space, so the
// site's IPv4 pools there carry the 4via6 identity of site ID 3.
func seedMapping(t *testing.T, led *registry.Ledger, space registry.SpaceRef, site string) {
	t.Helper()
	const id = "3"
	seedSite(t, led, id, site)
	if _, _, _, err := led.MapSite(t.Context(), scopeTailnet, space, id, site); err != nil {
		t.Fatalf("seeding mapping %s in %s: %v", id, space.Name, err)
	}
}

func seedPool(t *testing.T, led *registry.Ledger, space registry.SpaceRef, cidr, site, usage string) {
	t.Helper()
	metadata := registry.ReservationMetadata{Owner: "ops", ReservedAt: scopeReservedAt}
	request := registry.PoolRequest{ReservationMetadata: metadata, Space: space, CIDR: cidr, Site: site, Usage: usage}
	if _, err := led.ReserveSubnetPool(t.Context(), scopeTailnet, request); err != nil {
		t.Fatalf("seeding pool %s for %s: %v", cidr, site, err)
	}
}

// scopeRun is one CLI invocation's result.
type scopeRun struct {
	code   int
	stdout string
	stderr string
}

// runScopedCLI runs args through the full CLI with listDevices as the device
// collector, in human mode unless args ask for JSON.
func runScopedCLI(t *testing.T, listDevices devicesListFunc, args ...string) scopeRun {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := runCLI(t.Context(), args, humanByDefault(fixedKeyGetenv), &stdout, &stderr, listDevices)
	return scopeRun{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

// runWithoutCollector runs args with no device collector configured, so a
// refusal to read live state surfaces as an error.
func runWithoutCollector(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	root := newTestRoot(&commandState{}, commandDependencies{getenv: fixedKeyGetenv})
	var outBuf, errBuf bytes.Buffer
	root.SetOut(&outBuf)
	root.SetErr(&errBuf)
	root.SetArgs(args)
	err := root.Execute()
	return outBuf.String(), errBuf.String(), err
}

// envelopeData is the data section of a JSON run. Its meta section carries
// per-run trace identifiers, so runs are compared on data alone.
func envelopeData(t *testing.T, stdout string) string {
	t.Helper()
	document, err := decodeDocument([]byte(stdout))
	if err != nil {
		t.Fatalf("decoding %q: %v", stdout, err)
	}
	return string(document.Data)
}

// pool24 is the pool most scoped tests reserve in each space.
const pool24 = "10.0.0.0/24"

// listsPool24 reports whether a human listing has a row for the 10.0.0.0/24 pool of site.
func listsPool24(stdout, site string) bool {
	for line := range strings.SplitSeq(stdout, "\n") {
		if strings.HasPrefix(line, pool24+"\t"+site+"\t") || line == pool24+"\t"+site {
			return true
		}
	}
	return false
}

// forbiddenDevices fails the test if a live read happens.
func forbiddenDevices(t *testing.T) devicesListFunc {
	return func(context.Context, diagnostics.Logger) ([]deviceRecord, error) {
		t.Error("device collector was called, want no live read")
		return nil, errors.New("unexpected live read")
	}
}

// countingDevices returns devices and counts how often it is called.
type countingDevices struct {
	devices []deviceRecord
	err     error
	calls   atomic.Int32
}

func (c *countingDevices) list(context.Context, diagnostics.Logger) ([]deviceRecord, error) {
	c.calls.Add(1)
	return c.devices, c.err
}

// viaRouter advertises the via route of site ID 3 for 10.0.0.0/24, the
// route Boston's policy would carry.
func viaRouter() []deviceRecord {
	return []deviceRecord{{Name: "router", AdvertisedRoutes: []string{
		"fd7a:115c:a1e0:b1a:0:3:a00:0/120", "10.0.0.0/24",
	}}}
}

func listArgs(url string, extra ...string) []string {
	return append([]string{commandSubnet, commandList, "--registry", url}, extra...)
}

func TestNamingTheDefaultSpaceChangesNothing(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	seedPool(t, seedLedger(t, url), registry.SpaceRef{}, "10.9.0.0/24", "hq", "")

	for _, format := range []string{formatHuman, formatJSON} {
		plain := runScopedCLI(t, forbiddenDevices(t), listArgs(url, "--format", format)...)
		named := runScopedCLI(t, forbiddenDevices(t),
			listArgs(url, "--tenant", "default", "--space", "tailnet", "--format", format)...)
		if plain.code != exitOK || named.code != exitOK {
			t.Fatalf("%s: exits %d and %d, want 0 and 0 (stderr %q, %q)",
				format, plain.code, named.code, plain.stderr, named.stderr)
		}
		if format == formatJSON {
			plainData, namedData := envelopeData(t, plain.stdout), envelopeData(t, named.stdout)
			if plainData != namedData {
				t.Errorf("--tenant default --space tailnet changed the data:\nplain: %s\nnamed: %s",
					plainData, namedData)
			}
		} else if plain.stdout != named.stdout {
			t.Errorf("--tenant default --space tailnet changed stdout:\nplain: %s\nnamed: %s",
				plain.stdout, named.stdout)
		}
	}
}

func TestSameCIDRInTwoSpacesDoesNotConflict(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	led := seedLedger(t, url)
	seedSpace(t, led, registry.DefaultTenant, "Boston")
	seedSpace(t, led, registry.DefaultTenant, "Chicago")

	for _, place := range []struct{ space, site string }{{"Boston", "boston"}, {"Chicago", "chicago"}} {
		run := runScopedCLI(t, forbiddenDevices(t),
			commandSubnet, "reserve", "10.0.0.0/24", place.site, "--space", place.space, "--registry", url)
		if run.code != exitOK {
			t.Fatalf("reserve in %s: exit %d (stderr %q)", place.space, run.code, run.stderr)
		}
	}

	boston := runScopedCLI(t, forbiddenDevices(t), listArgs(url, "--space", "Boston")...)
	chicago := runScopedCLI(t, forbiddenDevices(t), listArgs(url, "--space", "Chicago")...)
	if !listsPool24(boston.stdout, "boston") || listsPool24(boston.stdout, "chicago") {
		t.Errorf("Boston list = %q, want only its own reservation", boston.stdout)
	}
	if !listsPool24(chicago.stdout, "chicago") || listsPool24(chicago.stdout, "boston") {
		t.Errorf("Chicago list = %q, want only its own reservation", chicago.stdout)
	}
}

func TestSubnetReleaseTouchesOneSpace(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	led := seedLedger(t, url)
	boston := seedSpace(t, led, registry.DefaultTenant, "Boston")
	chicago := seedSpace(t, led, registry.DefaultTenant, "Chicago")
	seedPool(t, led, boston, "10.0.0.0/24", "boston", "")
	seedPool(t, led, chicago, "10.0.0.0/24", "chicago", "")

	run := runScopedCLI(t, forbiddenDevices(t),
		commandSubnet, "release", "10.0.0.0/24", "--space", "Boston", "--yes", "--registry", url)
	if run.code != exitOK {
		t.Fatalf("release exit %d (stderr %q)", run.code, run.stderr)
	}
	if got := runScopedCLI(
		t,
		forbiddenDevices(t),
		listArgs(url, "--space", "Boston")...).stdout; listsPool24(
		got,
		"boston",
	) {
		t.Errorf("Boston list after release = %q, want its reservation gone", got)
	}
	if got := runScopedCLI(
		t,
		forbiddenDevices(t),
		listArgs(url, "--space", "Chicago")...).stdout; !listsPool24(
		got,
		"chicago",
	) {
		t.Errorf("Chicago list after release = %q, want its reservation kept", got)
	}
}

func TestSubnetReleaseTouchesOneTenant(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	led := seedLedger(t, url)
	acme := seedSpace(t, led, "acme", "corp")
	globex := seedSpace(t, led, "globex", "corp")
	seedPool(t, led, acme, "10.0.0.0/24", "boston", "")
	seedPool(t, led, globex, "10.0.0.0/24", "boston", "")

	run := runScopedCLI(t, forbiddenDevices(t),
		commandSubnet, "release", "10.0.0.0/24", "--tenant", "acme", "--space", "corp", "--yes", "--registry", url)
	if run.code != exitOK {
		t.Fatalf("release exit %d (stderr %q)", run.code, run.stderr)
	}
	if got := runScopedCLI(t, forbiddenDevices(t),
		listArgs(url, "--tenant", "acme", "--space", "corp")...).stdout; listsPool24(got, "boston") {
		t.Errorf("acme list after release = %q, want its reservation gone", got)
	}
	if got := runScopedCLI(t, forbiddenDevices(t),
		listArgs(url, "--tenant", "globex", "--space", "corp")...).stdout; !listsPool24(got, "boston") {
		t.Errorf("globex list after release = %q, want its reservation kept", got)
	}
}

func TestPoolUsageScenarios(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	dir := strings.TrimPrefix(url, "file://")

	steps := []struct {
		name     string
		args     []string
		wantCode int
		check    func(t *testing.T, run scopeRun)
	}{
		{
			name: "marking on-prem space",
			args: []string{
				commandSubnet,
				"reserve",
				"10.50.0.0/16",
				"plant",
				"--usage",
				"external",
				"--registry",
				url,
			},
			wantCode: exitOK,
			check: func(t *testing.T, run scopeRun) {
				t.Helper()
				if !strings.Contains(run.stdout, "reserved subnet CIDR 10.50.0.0/16") {
					t.Errorf("reserve stdout = %q, want the reservation", run.stdout)
				}
			},
		},
		{
			name:     "omitting the flag keeps the usage",
			args:     []string{commandSubnet, "reserve", "10.50.0.0/16", "plant", "--owner", "ops", "--registry", url},
			wantCode: exitOK,
		},
		{
			name: "returning to routed",
			args: []string{
				commandSubnet,
				"reserve",
				"10.50.0.0/16",
				"plant",
				"--usage",
				"routed",
				"--format",
				formatJSON,
				"--registry",
				url,
			},
			wantCode: exitOK,
			check: func(t *testing.T, run scopeRun) {
				t.Helper()
				var out outputEnvelope
				if err := decodeData([]byte(run.stdout), &out); err != nil {
					t.Fatalf("decode: %v", err)
				}
				if out.Changed == nil || !*out.Changed || out.Usage != "" {
					t.Errorf("envelope = changed %v usage %q, want changed true and no usage", out.Changed, out.Usage)
				}
			},
		},
		{
			name: "an unknown usage is refused",
			args: []string{
				commandSubnet,
				"reserve",
				"10.60.0.0/16",
				"plant",
				"--usage",
				"transit",
				"--registry",
				url,
			},
			wantCode: exitUsage,
		},
	}
	for _, step := range steps {
		run := runScopedCLI(t, forbiddenDevices(t), step.args...)
		if run.code != step.wantCode {
			t.Fatalf("%s: exit %d, want %d (stderr %q)", step.name, run.code, step.wantCode, run.stderr)
		}
		if step.check != nil {
			step.check(t, run)
		}
	}

	listed := runScopedCLI(t, forbiddenDevices(t), listArgs(url, "--format", formatJSON)...)
	var out outputEnvelope
	if err := decodeData([]byte(listed.stdout), &out); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if out.SubnetPools == nil || len(*out.SubnetPools) != 1 || (*out.SubnetPools)[0].Usage != "" {
		t.Errorf("list = %+v, want the plant pool with no stored usage after returning to routed", out.SubnetPools)
	}
	if _, err := os.Stat(filepath.Join(dir, "local.ipam.hujson")); err != nil {
		t.Fatalf("registry file: %v", err)
	}
}

func TestUnknownUsageLeavesRegistryUnchanged(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	url := scopeURL(dir)
	seedPool(t, seedLedger(t, url), registry.SpaceRef{}, "10.9.0.0/24", "hq", "")
	path := filepath.Join(dir, "local.ipam.hujson")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	run := runScopedCLI(t, forbiddenDevices(t),
		commandSubnet, "reserve", "10.8.0.0/24", "hq", "--usage", "transit", "--registry", url)
	if run.code != exitUsage {
		t.Errorf("exit %d, want %d", run.code, exitUsage)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("registry changed after a refused usage:\nbefore: %s\nafter:  %s", before, after)
	}
}

func TestExternalPoolIsSkippedByAllocation(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	seedPool(t, seedLedger(t, url), registry.SpaceRef{}, "10.0.0.0/24", "plant", "external")

	counter := &countingDevices{}
	run := runScopedCLI(t, counter.list,
		commandSubnet, "allocate", "10.0.0.0/16", "--size", "24", "hq", "--registry", url, "--format", formatJSON)
	if run.code != exitOK {
		t.Fatalf("allocate exit %d (stderr %q)", run.code, run.stderr)
	}
	var out outputEnvelope
	if err := decodeData([]byte(run.stdout), &out); err != nil {
		t.Fatal(err)
	}
	if out.CIDR != "10.0.1.0/24" {
		t.Errorf("allocated %q, want 10.0.1.0/24 (the external /24 is skipped)", out.CIDR)
	}
	if counter.calls.Load() != 1 {
		t.Errorf("device reads = %d, want 1: the default space needs one", counter.calls.Load())
	}
}

func TestViaRouteBlocksOnlyItsOwnSpace(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	led := seedLedger(t, url)
	boston := seedSpace(t, led, registry.DefaultTenant, "Boston")
	seedSpace(t, led, registry.DefaultTenant, "Lab")
	seedMapping(t, led, boston, "boston")

	counter := &countingDevices{devices: viaRouter()}
	inBoston := runScopedCLI(t, counter.list,
		commandSubnet, "allocate", "10.0.0.0/16", "--size", "24", "hq", "--space", "Boston",
		"--format", formatJSON, "--registry", url)
	if inBoston.code != exitOK {
		t.Fatalf("Boston allocate exit %d (stderr %q)", inBoston.code, inBoston.stderr)
	}
	var bostonOut outputEnvelope
	if err := decodeData([]byte(inBoston.stdout), &bostonOut); err != nil {
		t.Fatal(err)
	}
	if bostonOut.CIDR != "10.0.1.0/24" {
		t.Errorf("Boston allocated %q, want 10.0.1.0/24", bostonOut.CIDR)
	}
	if counter.calls.Load() != 1 {
		t.Errorf("Boston device reads = %d, want 1", counter.calls.Load())
	}

	inLab := runScopedCLI(t, forbiddenDevices(t),
		commandSubnet, "allocate", "10.0.0.0/16", "--size", "24", "hq", "--space", "Lab", "--registry", url)
	if inLab.code != exitOK || !strings.Contains(inLab.stdout, "allocated subnet CIDR 10.0.0.0/24") {
		t.Errorf("Lab allocate = exit %d stdout %q, want 10.0.0.0/24 with no live read", inLab.code, inLab.stdout)
	}
}

func TestUnmappedSpaceAllocatesOffline(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	seedSpace(t, seedLedger(t, url), registry.DefaultTenant, "Lab")

	stdout, stderr, err := runWithoutCollector(t,
		commandSubnet, "allocate", "10.0.0.0/16", "--size", "24", "lab", "--space", "Lab", "--registry", url)
	if err != nil {
		t.Fatalf("allocate: %v (stderr %q)", err, stderr)
	}
	if stdout != "allocated subnet CIDR 10.0.0.0/24 for \"lab\" in space \"Lab\"\n" {
		t.Errorf("stdout = %q, want the first free block in Lab", stdout)
	}
}

func TestMappedSpaceAllocateRefusesWithoutLiveRead(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	led := seedLedger(t, url)
	boston := seedSpace(t, led, registry.DefaultTenant, "Boston")
	seedMapping(t, led, boston, "boston")

	counter := &countingDevices{err: errors.New("live read failed")}
	run := runScopedCLI(t, counter.list,
		commandSubnet, "allocate", "10.0.0.0/16", "--size", "24", "hq", "--space", "Boston", "--registry", url)
	if run.code != exitUsage {
		t.Errorf("exit %d, want %d", run.code, exitUsage)
	}
	if run.stdout != "" {
		t.Errorf("stdout = %q, want empty", run.stdout)
	}
	if counter.calls.Load() != 1 {
		t.Errorf("device reads = %d, want 1", counter.calls.Load())
	}
	if listed := runScopedCLI(t, forbiddenDevices(t), listArgs(url, "--space", "Boston")...); listed.stdout != "" {
		t.Errorf("a refused allocation wrote %q", listed.stdout)
	}
}

func TestMappedSpaceAllocateWithoutCredentialsRefuses(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	led := seedLedger(t, url)
	boston := seedSpace(t, led, registry.DefaultTenant, "Boston")
	seedMapping(t, led, boston, "boston")

	run := runScopedCLI(t, nil,
		commandSubnet, "allocate", "10.0.0.0/16", "--size", "24", "hq", "--space", "Boston", "--registry", url)
	if run.code != exitUsage || run.stdout != "" {
		t.Errorf("exit %d stdout %q, want exit 2 and empty stdout (stderr %q)", run.code, run.stdout, run.stderr)
	}
}

func TestAllocateTicketInAnotherSpaceIsNotAReplay(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	led := seedLedger(t, url)
	seedSpace(t, led, registry.DefaultTenant, "Boston")
	seedSpace(t, led, registry.DefaultTenant, "Chicago")

	for _, space := range []string{"Boston", "Chicago"} {
		run := runScopedCLI(t, forbiddenDevices(t),
			commandSubnet, "allocate", "10.0.0.0/16", "--size", "24", "lab", "--ticket", "OPS-1",
			"--space", space, "--format", formatJSON, "--registry", url)
		if run.code != exitOK {
			t.Fatalf("allocate in %s exit %d (stderr %q)", space, run.code, run.stderr)
		}
		var out outputEnvelope
		if err := decodeData([]byte(run.stdout), &out); err != nil {
			t.Fatal(err)
		}
		if out.Changed == nil || !*out.Changed {
			t.Errorf("allocate in %s changed = %v, want a fresh block (changed true)", space, out.Changed)
		}
	}
}

func TestAllocateRefusesUnknownSpaceBeforeLiveRead(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	seedPool(t, seedLedger(t, url), registry.SpaceRef{}, "10.9.0.0/24", "hq", "")

	run := runScopedCLI(t, forbiddenDevices(t),
		commandSubnet, "allocate", "10.0.0.0/16", "--size", "24", "hq", "--space", "Bostn", "--registry", url)
	if run.code != exitUsage || run.stdout != "" {
		t.Errorf("exit %d stdout %q, want exit 2 and empty stdout", run.code, run.stdout)
	}
	if !strings.Contains(run.stderr, "does not exist") || !strings.Contains(run.stderr, "Bostn") {
		t.Errorf("stderr = %q, want it to name the unknown space", run.stderr)
	}

	unknownTenant := runScopedCLI(t, forbiddenDevices(t),
		commandSubnet, "allocate", "10.0.0.0/16", "--size", "24", "hq",
		"--tenant", "nosuch", "--space", "corp", "--registry", url)
	if unknownTenant.code != exitUsage || unknownTenant.stdout != "" {
		t.Errorf("unknown tenant: exit %d stdout %q, want exit 2 and empty stdout",
			unknownTenant.code, unknownTenant.stdout)
	}
}

func TestDefaultAllocateRefusesWithoutCollector(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())

	dir := strings.TrimPrefix(url, "file://")
	_, _, err := runWithoutCollector(
		t,
		commandSubnet,
		"allocate",
		"10.0.0.0/16",
		"--size",
		"24",
		"hq",
		"--registry",
		url,
	)
	if err == nil {
		t.Fatal("allocate in the default space ran without a live read")
	}
	if _, statErr := os.Stat(filepath.Join(dir, scopeTailnet+".ipam.hujson")); !os.IsNotExist(statErr) {
		t.Errorf("a refused allocation created the registry (stat error %v), want no write", statErr)
	}
}

// subnetAcrossBackends is one walk over scoped subnet commands. Its outputs
// must be equal on every backend.
func subnetAcrossBackends(t *testing.T, url string) []scopeRun {
	t.Helper()
	led := seedLedger(t, url)
	corp := seedSpace(t, led, "acme", "corp")
	seedMapping(t, led, corp, "boston")
	seedPool(t, led, corp, "10.2.0.0/16", "chicago", "")

	steps := [][]string{
		listArgs(url, "--tenant", "acme", "--space", "corp", "--format", formatJSON),
		listArgs(url, "--tenant", "acme", "--space", "corp"),
		{commandSubnet, "reserve", "10.60.0.0/16", "boston", "--tenant", "acme", "--space", "corp",
			"--usage", "external", "--reserved-at", scopeReservedAt, "--format", formatJSON, "--registry", url},
		{commandSubnet, "release", "10.2.0.0/16", "--tenant", "acme", "--space", "corp", "--yes",
			"--format", formatJSON, "--registry", url},
		listArgs(url, "--tenant", "acme", "--space", "corp", "--format", formatJSON),
	}
	runs := make([]scopeRun, len(steps))
	for index, step := range steps {
		runs[index] = runScopedCLI(t, forbiddenDevices(t), step...)
		if runs[index].code != exitOK {
			t.Fatalf("step %v: exit %d (stderr %q)", step, runs[index].code, runs[index].stderr)
		}
	}
	return runs
}

func TestScopedWalkMatchesAcrossBackends(t *testing.T) {
	t.Parallel()
	fileRuns := subnetAcrossBackends(t, scopeURL(t.TempDir()))
	sqliteRuns := subnetAcrossBackends(t, sqliteScopeURL(t))
	for index := range fileRuns {
		fileOut, sqliteOut := fileRuns[index].stdout, sqliteRuns[index].stdout
		if strings.HasPrefix(fileOut, "{") {
			fileOut, sqliteOut = envelopeData(t, fileOut), envelopeData(t, sqliteOut)
		}
		if fileOut != sqliteOut {
			t.Errorf("step %d differs:\nfile:   %s\nsqlite: %s", index, fileOut, sqliteOut)
		}
	}
}

// seedMappedGoldenSpace builds the registry the golden tests list: space corp
// of tenant acme holds two sites, one mapped to site ID 3 and one not; an
// external pool; and an IPv6 pool.
func seedMappedGoldenSpace(t *testing.T, url string) {
	t.Helper()
	led := seedLedger(t, url)
	corp := seedSpace(t, led, "acme", "corp")
	seedMapping(t, led, corp, "Boston")
	seedSite(t, led, "4", "Chicago")
	seedPool(t, led, corp, "10.0.0.0/24", "Boston", "")
	seedPool(t, led, corp, "10.60.0.0/16", "Boston", "external")
	seedPool(t, led, corp, "10.2.0.0/16", "Chicago", "")
	seedPool(t, led, corp, "2001:db8::/48", "Boston", "")
}

func goldenListArgs(url, format, level string) []string {
	return listArgs(url, "--tenant", "acme", "--space", "corp", "--format", format, "--sanitize", level)
}

func TestSubnetListMappedSpaceGoldens(t *testing.T) {
	t.Parallel()
	for _, format := range []string{formatJSON, formatHuman} {
		for _, level := range []sanitize.Level{sanitize.Off, sanitize.Identity, sanitize.Strict} {
			t.Run(format+"-"+string(level), func(t *testing.T) {
				t.Parallel()
				url := scopeURL(t.TempDir())
				seedMappedGoldenSpace(t, url)
				env := map[string]string{sanitize.KeyEnv: testSanitizeKey}
				code, stdout, stderr := runWith(t, env, goldenListArgs(url, format, string(level))...)
				if code != exitOK {
					t.Fatalf("list exit %d (stderr %q)", code, stderr)
				}
				wantStderr := ""
				if level != sanitize.Off {
					wantStderr = "tsipam: sanitize " + string(level) + " is active; output is sanitized\n"
				}
				if stderr != wantStderr {
					t.Errorf("list stderr = %q, want %q", stderr, wantStderr)
				}
				ext := ".golden.txt"
				got := []byte(stdout)
				if format == formatJSON {
					ext = ".golden.json"
					got = []byte(maskRun(t, stdout))
				}
				assertGolden(t, "subnet-list-mapped-"+format+"-"+string(level)+ext, got)
				assertMappedLabels(t, stdout, level)
			})
		}
	}
}

// assertMappedLabels checks the 4via6 identity of the mapped pool: the label keeps
// its prefix and site ID, and an identity-level listing leaks neither site nor CIDR.
func assertMappedLabels(t *testing.T, stdout string, level sanitize.Level) {
	t.Helper()
	if !strings.Contains(stdout, "4via6:3:") {
		t.Errorf("%s listing lost the 4via6:3: label prefix:\n%s", level, stdout)
	}
	if level == sanitize.Off {
		if !strings.Contains(stdout, "4via6:3:Boston:10.0.0.0/24") ||
			!strings.Contains(stdout, "fd7a:115c:a1e0:b1a:0:3:a00:0/120") {
			t.Errorf("unsanitized listing lacks the label or route of the mapped pool:\n%s", stdout)
		}
		return
	}
	for _, leak := range []string{"Boston", "Chicago", "10.0.0.0/24", "10.60.0.0/16", "10.2.0.0/16"} {
		if strings.Contains(stdout, leak) {
			t.Errorf("%s listing leaks %q:\n%s", level, leak, stdout)
		}
	}
}

func TestSubnetListMappedSpaceLabelsAndRoutesInJSON(t *testing.T) {
	t.Parallel()
	url := scopeURL(t.TempDir())
	seedMappedGoldenSpace(t, url)
	run := runScopedCLI(t, forbiddenDevices(t), goldenListArgs(url, formatJSON, string(sanitize.Off))...)
	if run.code != exitOK {
		t.Fatalf("list exit %d (stderr %q)", run.code, run.stderr)
	}
	var out outputEnvelope
	if err := decodeData([]byte(run.stdout), &out); err != nil {
		t.Fatal(err)
	}
	if out.SubnetPools == nil {
		t.Fatal("no subnet_pools")
	}
	byCIDR := map[string]subnetPoolOutput{}
	for _, entry := range *out.SubnetPools {
		byCIDR[entry.CIDR] = entry
	}
	mapped := byCIDR["10.0.0.0/24"]
	if len(mapped.Mappings) != 1 || mapped.Mappings[0].Label != "4via6:3:Boston:10.0.0.0/24" ||
		mapped.Mappings[0].Route != "fd7a:115c:a1e0:b1a:0:3:a00:0/120" {
		t.Errorf("mapped pool mappings = %+v, want its label and via route", mapped.Mappings)
	}
	if other := byCIDR["10.2.0.0/16"]; len(other.Mappings) != 0 {
		t.Errorf("Chicago pool mappings = %+v, want none", other.Mappings)
	}
	if v6 := byCIDR["2001:db8::/48"]; len(v6.Mappings) != 0 {
		t.Errorf("IPv6 pool mappings = %+v, want none", v6.Mappings)
	}
	if mapped.Tenant != "acme" || mapped.Space != "corp" {
		t.Errorf("mapped pool scope = %q/%q, want acme/corp", mapped.Tenant, mapped.Space)
	}
}
