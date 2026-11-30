package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/netip"
	"testing"

	"github.com/rshade/tsacl/pkg/policycore/cliflags"

	"github.com/rshade/tsipam/internal/sources"
	awsvpc "github.com/rshade/tsipam/internal/sources/awsvpc/descriptor"
)

// fakeDualStack reports one IPv4 and one IPv6 VPC block.
type fakeDualStack struct{}

func (fakeDualStack) Descriptor() sources.Descriptor { return awsvpc.Descriptor() }

func (fakeDualStack) Collect(context.Context, sources.Settings) ([]sources.Observation, error) {
	return []sources.Observation{
		{Prefix: netip.MustParsePrefix("10.0.0.0/16"), Resource: "vpc-0a"},
		{Prefix: netip.MustParsePrefix("2001:db8::/48"), Resource: "vpc-0a"},
	}, nil
}

// runSourcedCLI runs one command against dir with a fake aws-vpc plugin and
// returns the data section of its JSON output.
func runSourcedCLI(t *testing.T, dir string, args ...string) map[string]any {
	t.Helper()
	root := newTestRoot(&commandState{}, commandDependencies{
		getenv: devicesEnv(map[string]string{}),
		lookupPlugin: func(sourceType string) (sources.Plugin, bool) {
			return fakeDualStack{}, sourceType == awsvpc.Type
		},
	})
	args = append(args, "--tenant", "acme", "--space", "prod", "--registry-dir", dir, "--tailnet", "alias",
		"--format", "json")
	root.SetArgs(cliflags.Normalize(root, args))
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	if err := root.ExecuteContext(t.Context()); err != nil {
		t.Fatalf("%v: %v; stderr %s", args, err, stderr.String())
	}
	var envelope struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatalf("stdout %q: %v", stdout.String(), err)
	}
	return envelope.Data
}

func TestNextFreeNamesTheBlockAllocateReserves(t *testing.T) {
	t.Parallel()
	for _, check := range []struct{ pool, size, want string }{
		{"10.0.0.0/8", "16", "10.1.0.0/16"},
		{"2001:db8::/32", "48", "2001:db8:1::/48"},
	} {
		dir := t.TempDir()
		writeAggregateRegistry(t, dir, "alias", sourcedProd)
		suggested := runSourcedCLI(t, dir, commandCalc, "next-free", check.pool, "--size", check.size)
		blocks, _ := suggested["free_blocks"].([]any)
		allocated := runSourcedCLI(t, dir, commandSubnet, "allocate", check.pool, "east", "--size", check.size)
		if len(blocks) == 0 || blocks[0] != check.want || allocated["cidr"] != check.want {
			t.Errorf("%s /%s: next-free %v, allocate %v; want both %s",
				check.pool, check.size, blocks, allocated["cidr"], check.want)
		}
	}
}

const sourcedProd = `{"tenants": {"acme": {"addressSpaces": {"prod": {
	"sources": {"use1": {"type": "aws-vpc", "settings": {"region": "us-east-1"}}},
}}}}}`
