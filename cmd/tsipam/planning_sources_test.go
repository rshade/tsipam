package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/rshade/tsacl/pkg/policycore/cliflags"

	"github.com/rshade/tsipam/internal/sources"
	awsvpc "github.com/rshade/tsipam/internal/sources/awsvpc/descriptor"
)

const sourcedRegistry = `{"tenants": {"acme": {"addressSpaces": {
	"prod": {
		"sources": {"use1": {"type": "aws-vpc", "settings": {"region": "us-east-1"}}},
		"subnetPools": {"10.10.0.0/16": "east", "10.30.0.0/16": "spare"},
	},
	"Plant": {},
}}}}`

// fakeVPC is an aws-vpc plugin that reports one VPC block.
type fakeVPC struct{}

func (fakeVPC) Descriptor() sources.Descriptor { return awsvpc.Descriptor() }

func (fakeVPC) Collect(context.Context, sources.Settings) ([]sources.Observation, error) {
	return []sources.Observation{{Prefix: netip.MustParsePrefix("10.10.0.0/16"), Resource: "vpc-0a1"}}, nil
}

func runSourcedPlanning(t *testing.T, args ...string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	writeAggregateRegistry(t, dir, "alias", sourcedRegistry)
	root := newTestRoot(&commandState{}, commandDependencies{
		getenv: devicesEnv(map[string]string{}),
		lookupPlugin: func(sourceType string) (sources.Plugin, bool) {
			return fakeVPC{}, sourceType == awsvpc.Type
		},
	})
	args = append(args, "--registry-dir", dir, "--tailnet", "alias", "--format", "json")
	root.SetArgs(cliflags.Normalize(root, args))
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	err := root.ExecuteContext(t.Context())
	return stdout.String(), err
}

func TestOnlyASpaceRunsWithoutTailscaleVariables(t *testing.T) {
	t.Parallel()
	out, err := runSourcedPlanning(t, commandCheck, "--only", "acme/prod")
	if err == nil || exitCodeFor(err) != exitFailure {
		t.Fatalf("check = %v (exit %d), want drift for the spare pool", err, exitCodeFor(err))
	}
	var envelope struct {
		Data struct {
			Comparison comparisonJSON `json:"comparison"`
		} `json:"data"`
	}
	if err = json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatalf("stdout %q: %v", out, err)
	}
	comparison := envelope.Data.Comparison
	if comparison.LiveTailnet != "" || comparison.DriftCount != 1 ||
		!slices.Equal(comparison.Excluded, []string{"tailnet", "udp_port"}) {
		t.Errorf("comparison = %+v, want no tailnet, one drift, and tailnet excluded", comparison)
	}
	for _, entry := range comparison.Entries {
		if entry.Origin != "sources" {
			t.Errorf("entry %+v is not from the sources", entry)
		}
		if entry.Key == "10.10.0.0/16" &&
			(entry.State != "matched" || !slices.Equal(entry.Observed, []string{"use1/vpc-0a1"})) {
			t.Errorf("entry %+v, want matched by use1/vpc-0a1", entry)
		}
	}
}

type comparisonJSON struct {
	LiveTailnet string   `json:"live_tailnet"`
	DriftCount  int      `json:"drift_count"`
	Excluded    []string `json:"excluded"`
	Entries     []struct {
		Key      string   `json:"key"`
		State    string   `json:"state"`
		Origin   string   `json:"origin"`
		Observed []string `json:"observed"`
	} `json:"entries"`
}

func TestOnlyASpaceWithoutSourcesIsAUsageError(t *testing.T) {
	t.Parallel()
	out, err := runSourcedPlanning(t, commandCheck, "--only", "Plant")
	if err == nil || exitCodeFor(err) != exitUsage || out != "" {
		t.Fatalf("check --only Plant = %v (exit %d), stdout %q; want a usage error and no output",
			err, exitCodeFor(err), out)
	}
}

func TestAnUnknownOnlyValueIsRedacted(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeAggregateRegistry(t, dir, "alias", `{}`)
	var stdout, stderr bytes.Buffer
	code := runCLI(t.Context(), []string{
		commandCheck, "--only", "secret-tenant/secret-space", "--only", "lone-space",
		"--registry-dir", dir, "--tailnet", "alias", "--sanitize", "identity",
	}, fixedKeyGetenv, &stdout, &stderr, nil)
	if code != exitUsage || stdout.Len() != 0 {
		t.Fatalf("exit %d, stdout %q; want a usage error and no output", code, stdout.String())
	}
	for _, secret := range []string{"secret-tenant", "secret-space"} {
		if strings.Contains(stderr.String(), secret) {
			t.Errorf("stderr leaks %q: %s", secret, stderr.String())
		}
	}
}
