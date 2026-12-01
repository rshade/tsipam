package main

import (
	"bytes"
	"context"
	"net/netip"
	"strings"
	"testing"

	"github.com/rshade/tsacl/pkg/policycore/cliflags"
	"github.com/rshade/tsacl/pkg/policycore/sanitize"

	"github.com/rshade/tsipam/internal/sources"
	awsvpc "github.com/rshade/tsipam/internal/sources/awsvpc/descriptor"
)

// compareSourcesRegistry declares a source in a space of each of two tenants.
const compareSourcesRegistry = `{"tenants": {
  "acme": {"addressSpaces": {"prod": {
    "sources": {"use1-private": {"type": "aws-vpc", "settings": {"region": "us-east-1"}}},
    "subnetPools": {
      "10.10.0.0/16": "east-private",
      "10.30.0.0/16": "spare-private",
      "10.60.0.0/16": {"site": "held-private", "usage": "external"}
    }
  }}},
  "globex": {"addressSpaces": {"prod": {
    "sources": {"euw1-private": {"type": "aws-vpc", "settings": {"region": "eu-west-1"}}}
  }}}
}}`

// fakeVPCs reports a matched VPC, a conflict, and an unplanned network.
type fakeVPCs struct{}

func (fakeVPCs) Descriptor() sources.Descriptor { return awsvpc.Descriptor() }

func (fakeVPCs) Collect(context.Context, sources.Settings) ([]sources.Observation, error) {
	return []sources.Observation{
		{Prefix: netip.MustParsePrefix("10.10.0.0/16"), Resource: "vpc-0aaa1111"},
		{Prefix: netip.MustParsePrefix("10.60.4.0/24"), Resource: "vpc-0bbb2222"},
		{Prefix: netip.MustParsePrefix("172.31.0.0/16"), Resource: "vpc-0ccc3333"},
	}, nil
}

func runCompareSources(t *testing.T, format, level string) string {
	t.Helper()
	dir := t.TempDir()
	writeAggregateRegistry(t, dir, "compare-alias", compareSourcesRegistry)
	root := newTestRoot(&commandState{}, commandDependencies{
		getenv: devicesEnv(map[string]string{sanitize.KeyEnv: testSanitizeKey}),
		lookupPlugin: func(sourceType string) (sources.Plugin, bool) {
			return fakeVPCs{}, sourceType == awsvpc.Type
		},
	})
	root.SetArgs(cliflags.Normalize(root, []string{
		commandPlan, "--only", "acme/prod", "--registry-dir", dir, "--tailnet", "compare-alias",
		"--format", format, "--sanitize", level,
	}))
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	if err := root.ExecuteContext(t.Context()); err != nil {
		t.Fatalf("plan: %v; stderr %s", err, stderr.String())
	}
	return stdout.String()
}

func TestCompareSourcesGoldens(t *testing.T) {
	t.Parallel()
	for _, format := range []string{formatHuman, formatJSON} {
		for _, level := range compareLevels() {
			t.Run(format+"/"+level, func(t *testing.T) {
				t.Parallel()
				out := runCompareSources(t, format, level)
				compareGolden(t, "compare-sources-"+format+"-"+level, format, out)
				if level != "off" {
					assertSourcesSanitized(t, out)
				}
			})
		}
	}
}

// assertSourcesSanitized checks that identities are gone and the vocabulary
// that explains a row is not.
func assertSourcesSanitized(t *testing.T, out string) {
	t.Helper()
	for _, secret := range []string{
		"acme", "globex", "prod", "use1-private", "vpc-0aaa1111", "east-private", "10.10.0.0", "172.31.",
	} {
		if strings.Contains(out, secret) {
			t.Errorf("sanitized output leaks %q:\n%s", secret, out)
		}
	}
	for _, visible := range []string{"sources", "tailnet", "udp_port"} {
		if !strings.Contains(out, visible) {
			t.Errorf("sanitized output lost %q:\n%s", visible, out)
		}
	}
}
