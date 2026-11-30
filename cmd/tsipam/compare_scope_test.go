package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/rshade/tsacl/pkg/policycore/sanitize"
)

// compareRegistry holds two tenants that each name a space "corp", two sites,
// an external pool, and an external pool whose 10.0.0.0/8 overlaps the live
// via route of its site, which is a conflict.
const compareRegistry = `{
  "siteIDs":{"2":"branch-private","3":"chicago-private"},
  "subnetPools":{"10.0.0.0/16":"branch-private"},
  "tenants":{
    "acme":{"addressSpaces":{"corp":{
      "sites":{"2":"Boston"},
      "subnetPools":{
        "10.0.0.0/16":"Boston",
        "10.0.0.0/8":{"site":"Boston","usage":"external"},
        "172.16.0.0/16":{"site":"Boston","usage":"external"}
      }
    }}},
    "globex":{"addressSpaces":{"corp":{
      "sites":{"3":"Chicago"},
      "subnetPools":{"10.0.0.0/16":"Chicago"}
    }}}
  }
}`

// compareMatchedRegistry leaves only matched and external rows, so check exits 0.
// Its space maps no site ID, so the external pool is not reached by any route.
const compareMatchedRegistry = `{
  "siteIDs":{"2":"branch"},
  "subnetPools":{"10.0.0.0/16":"branch","2001:db8::/32":"branch","fd7a:115c:a1e0:b1a::/64":"branch"},
  "serviceAddresses":{"100.100.100.1":"svc:observed-private"},
  "tenants":{
    "acme":{"addressSpaces":{"corp":{
      "subnetPools":{"172.16.0.0/16":{"site":"Boston","usage":"external"}}
    }}}
  }
}`

const compareDanglingRegistry = `{
  "siteIDs":{"2":"branch"},
  "tenants":{"acme":{"addressSpaces":{"corp":{
    "sites":{"3":"Boston"},
    "subnetPools":{"10.1.0.0/16":"Boston"}
  }}}}
}`

const compareMalformedRegistry = `{
  "siteIDs":{"2":"branch"},
  "tenants":{"acme":{"addressSpaces":{"corp":{
    "sites":{"2":"Boston"},
    "subnetPools":{"10.1.0.1/16":"Boston"}
  }}}}
}`

const comparePolicy = `{"ipsets":{
  "ipset:acme":["fd7a:115c:a1e0:b1a:0:2:a00:0/120"],
  "ipset:branch":["10.0.0.0/16"]
}}`

// testCompareTSCLIPath runs the comparison cases against the fixture API server
// that devices_test.go starts, so it is called from TestDevicesListTSCLIPath.
func testCompareTSCLIPath(t *testing.T) {
	t.Helper()
	testCompareGoldens(t)
	testCheckExitsByDrift(t)
	testCompareFailsClosed(t)
	testCompareFailsClosedLeaksNothing(t)
}

func compareEnv() map[string]string {
	return map[string]string{
		"TAILSCALE_TAILNET": "plan-drift.example.com", "TAILSCALE_API_KEY": "planning-key",
		sanitize.KeyEnv: testSanitizeKey,
	}
}

func compareLevels() []string {
	return []string{"off", "identity", "strict"}
}

// compareGolden checks one rendering. A JSON golden holds the data section only,
// because the meta section carries per-run identifiers; indenting keeps its bytes
// and field order.
func compareGolden(t *testing.T, name, format, stdout string) {
	t.Helper()
	if format == formatHuman {
		assertGolden(t, name+".golden.txt", []byte(stdout))
		return
	}
	var indented bytes.Buffer
	if err := json.Indent(&indented, []byte(envelopeData(t, stdout)), "", "  "); err != nil {
		t.Fatal(err)
	}
	indented.WriteByte('\n')
	assertGolden(t, name+".golden.json", indented.Bytes())
}

func testCompareGoldens(t *testing.T) {
	t.Helper()
	for command, want := range map[string]int{commandPlan: exitOK, commandCheck: exitFailure} {
		for _, format := range []string{formatHuman, formatJSON} {
			for _, level := range compareLevels() {
				t.Run(command+"/"+format+"/"+level, func(t *testing.T) {
					t.Parallel()
					dir := t.TempDir()
					writeAggregateRegistry(t, dir, "compare-alias", compareRegistry)
					code, out, errOut := runPlanning(t.Context(), compareEnv(), command,
						"--registry-dir", dir, "--tailnet", "compare-alias", "--format", format, "--sanitize", level)
					if code != want {
						t.Fatalf("exit = %d, want %d, stderr = %s", code, want, errOut)
					}
					compareGolden(t, "compare-"+command+"-"+format+"-"+level, format, out)
				})
			}
		}
	}
}

func testCheckExitsByDrift(t *testing.T) {
	t.Helper()
	t.Run("matched and external exits 0", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeAggregateRegistry(t, dir, "compare-alias", compareMatchedRegistry)
		code, out, errOut := runPlanning(t.Context(), compareEnv(), commandCheck,
			"--registry-dir", dir, "--tailnet", "compare-alias", "--format", formatJSON)
		if code != exitOK || errOut != "" {
			t.Fatalf("exit = %d, stderr = %s", code, errOut)
		}
		var result outputEnvelope
		if err := decodeData([]byte(out), &result); err != nil {
			t.Fatal(err)
		}
		if result.Status != statusOK || result.Comparison == nil || result.Comparison.DriftCount != 0 {
			t.Fatalf("report = %s", out)
		}
		if !strings.Contains(out, `"state":"external"`) {
			t.Errorf("external row missing: %s", out)
		}
	})
	t.Run("conflict exits 1", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeAggregateRegistry(t, dir, "compare-alias", compareRegistry)
		code, _, _ := runPlanning(t.Context(), compareEnv(), commandCheck,
			"--registry-dir", dir, "--tailnet", "compare-alias", "--format", formatJSON)
		if code != exitFailure {
			t.Fatalf("exit = %d, want %d", code, exitFailure)
		}
	})
}

func testCompareFailsClosed(t *testing.T) {
	t.Helper()
	cases := map[string]string{"dangling": compareDanglingRegistry, "malformed": compareMalformedRegistry}
	for name, registry := range cases {
		for _, command := range []string{commandPlan, commandCheck} {
			t.Run(command+"/"+name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				writeAggregateRegistry(t, dir, "compare-alias", registry)
				code, out, errOut := runPlanning(t.Context(), compareEnv(), command,
					"--registry-dir", dir, "--tailnet", "compare-alias", "--format", formatJSON, "--sanitize", "off")
				assertUsageFailure(t, code, out)
				if !strings.Contains(errOut, "corp") {
					t.Errorf("stderr = %q, want it to name the space", errOut)
				}
			})
		}
	}
}

func testCompareFailsClosedLeaksNothing(t *testing.T) {
	t.Helper()
	for name, registry := range map[string]string{"dangling": compareDanglingRegistry, "malformed": compareMalformedRegistry} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeAggregateRegistry(t, dir, "compare-alias", registry)
			code, out, errOut := runPlanning(t.Context(), compareEnv(), commandCheck,
				"--registry-dir", dir, "--tailnet", "compare-alias", "--format", formatJSON, "--sanitize", "identity")
			assertUsageFailure(t, code, out)
			for _, secret := range []string{"acme", "corp", "Boston", "10.1.", "172.16", "compare-alias"} {
				if strings.Contains(errOut, secret) {
					t.Errorf("stderr exposed %q: %s", secret, errOut)
				}
			}
		})
	}
}

func TestCheckPolicyGoldens(t *testing.T) {
	t.Parallel()
	for _, format := range []string{formatHuman, formatJSON} {
		for _, level := range compareLevels() {
			t.Run(format+"/"+level, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				writeAggregateRegistry(t, dir, "compare-alias", compareRegistry)
				path := policyFile(t, dir, comparePolicy)
				code, out, errOut := runPolicyCommand(t, compareEnv(), commandCheckPolicy, path,
					"--registry-dir", dir, "--tailnet", "compare-alias", "--format", format, "--sanitize", level)
				if code != exitFailure {
					t.Fatalf("exit = %d, want %d, stderr = %s", code, exitFailure, errOut)
				}
				compareGolden(t, "compare-check-policy-"+format+"-"+level, format, out)
			})
		}
	}
}
