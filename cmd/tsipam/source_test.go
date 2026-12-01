package main

import (
	"os"
	"strings"
	"testing"

	"github.com/rshade/tsacl/pkg/policycore/sanitize"
)

// sourceScenarioRegistry gives two tenants a space prod each, and acme a pool.
const sourceScenarioRegistry = `{"tenants": {
	"acme": {"addressSpaces": {"prod": {"subnetPools": {"10.10.0.0/16": "east"}}, "empty": {}}},
	"globex": {"addressSpaces": {"prod": {}}}
}}`

// sourceScenario runs commands in order against one fresh registry.
type sourceScenario struct {
	t   *testing.T
	dir string
}

func newSourceScenario(t *testing.T, registry string) sourceScenario {
	t.Helper()
	dir := t.TempDir()
	writeAggregateRegistry(t, dir, localTailnet, registry)
	return sourceScenario{t: t, dir: dir}
}

func (s sourceScenario) run(env map[string]string, args ...string) (int, string, string) {
	s.t.Helper()
	return runWith(s.t, env, append(args, "--registry-dir", s.dir, "--format", "json")...)
}

func (s sourceScenario) registry() string {
	s.t.Helper()
	raw, err := os.ReadFile(s.dir + "/" + localTailnet + ".ipam.hujson")
	if err != nil {
		s.t.Fatal(err)
	}
	return string(raw)
}

func TestSourceDeclarationScenarios(t *testing.T) {
	t.Parallel()
	s := newSourceScenario(t, sourceScenarioRegistry)
	add := func(tenant, region string) (int, string, string) {
		return s.run(
			nil,
			"source",
			"add",
			"prod",
			"use1",
			"--tenant",
			tenant,
			"--type",
			"aws-vpc",
			"--set",
			"region="+region,
		)
	}
	if code, out, errOut := add("acme", "us-east-1"); code != exitOK || !strings.Contains(out, `"changed":true`) {
		t.Fatalf("declaring: exit %d stdout %s stderr %s", code, out, errOut)
	}
	before := s.registry()
	if code, _, errOut := add(
		"acme",
		"us-west-2",
	); code != exitFailure ||
		!strings.Contains(errOut, codeRegistryCollision) {
		t.Errorf("another region under the same name: exit %d stderr %s, want a collision", code, errOut)
	}
	if s.registry() != before {
		t.Error("a refused declaration changed the registry")
	}
	if code, _, _ := add("globex", "eu-west-1"); code != exitOK {
		t.Errorf("another tenant's same name: exit %d", code)
	}
	code, out, _ := s.run(nil, "source", "list", "prod", "--tenant", "globex")
	if code != exitOK || !strings.Contains(out, "eu-west-1") || strings.Contains(out, "us-east-1") {
		t.Errorf("globex's list = exit %d %s, want only globex's source", code, out)
	}
	code, _, _ = s.run(nil, "source", "add", "tailnet", "use1", "--type", "aws-vpc", "--set", "region=us-east-1")
	if code != exitUsage {
		t.Errorf("a source in the tailnet space: exit %d, want 2", code)
	}
	code, _, _ = s.run(nil, "space", "release", "prod", "--tenant", "globex", "--yes")
	if code != exitFailure {
		t.Errorf("releasing a space with a source: exit %d, want 1", code)
	}
	code, out, _ = s.run(nil, "source", "remove", "prod", "use1", "--tenant", "acme", "--yes")
	if code != exitOK || !strings.Contains(out, `"changed":true`) || !strings.Contains(s.registry(), "10.10.0.0/16") {
		t.Errorf("removing: exit %d %s, want changed and the pool kept", code, out)
	}
}

func TestACredentialIsNotASetting(t *testing.T) {
	t.Parallel()
	s := newSourceScenario(t, sourceScenarioRegistry)
	before := s.registry()
	code, out, errOut := s.run(map[string]string{sanitize.KeyEnv: testSanitizeKey}, "source", "add", "prod", "use1",
		"--tenant", "acme", "--type", "aws-vpc", "--set", "region=us-east-1", "--set", "secret_access_key=SECRETVALUE")
	if code != exitUsage || out != "" || strings.Contains(errOut, "SECRETVALUE") || s.registry() != before {
		t.Errorf("exit %d stdout %q stderr %s; want 2, no output, no value, registry unchanged", code, out, errOut)
	}
}

func TestHandWrittenInvalidSourcesFailClosed(t *testing.T) {
	t.Parallel()
	s := newSourceScenario(t, `{"tenants": {"acme": {"addressSpaces": {"prod": {"sources": {
		"use1": {"type": "aws-vpc", "settings": {"region": "us-east-1", "secret_access_key": "SECRETVALUE"}},
	}}}}}}`)
	for _, args := range [][]string{
		{"source", "list"}, {"space", "list", "--tenant", "acme"}, {"check", "--only", "acme/prod"},
	} {
		code, out, errOut := s.run(nil, args...)
		if code != exitUsage || out != "" || strings.Contains(errOut, "SECRETVALUE") {
			t.Errorf("%v: exit %d stdout %q stderr %s; want 2, no output, no value", args, code, out, errOut)
		}
	}
}

func TestNoSourcesListsAnEmptyArray(t *testing.T) {
	t.Parallel()
	code, out, _ := newSourceScenario(t, sourceScenarioRegistry).run(nil, "source", "list")
	if code != exitOK || !strings.Contains(out, `"sources":[]`) {
		t.Errorf("exit %d stdout %s, want an empty sources array", code, out)
	}
}

func TestSourceHistoryIsRedacted(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db := "sqlite://" + dir + "/tsipam.db"
	env := map[string]string{sanitize.KeyEnv: testSanitizeKey}
	for _, args := range [][]string{
		{"tenant", "reserve", "acme"},
		{"space", "reserve", "prod", "--tenant", "acme"},
		{"source", "add", "prod", "use1", "--tenant", "acme", "--type", "aws-vpc", "--set", "region=us-east-1"},
	} {
		if code, _, errOut := runWith(t, env, append(args, "--registry", db)...); code != exitOK {
			t.Fatalf("%v: exit %d %s", args, code, errOut)
		}
	}
	code, out, errOut := runWith(t, env, "registry", "history", "--kind", "source", "--registry", db,
		"--sanitize", "identity", "--format", "json")
	if code != exitOK || !strings.Contains(out, "aws-vpc") || !strings.Contains(out, `"region"`) {
		t.Fatalf("exit %d stdout %s stderr %s; want the type and setting name kept", code, out, errOut)
	}
	for _, secret := range []string{"use1", "us-east-1", "acme", `"prod"`} {
		if strings.Contains(out, secret) {
			t.Errorf("history leaks %q: %s", secret, out)
		}
	}
}

func TestAProfileNamedLikeVocabularyIsStillRedacted(t *testing.T) {
	t.Parallel()
	s := newSourceScenario(t, sourceScenarioRegistry)
	env := map[string]string{sanitize.KeyEnv: testSanitizeKey}
	if code, _, errOut := s.run(nil, "source", "add", "prod", "use1", "--tenant", "acme", "--type", "aws-vpc",
		"--set", "region=us-east-1", "--set", "resource=subnet", "--set", "profile=vpc"); code != exitOK {
		t.Fatalf("add: exit %d %s", code, errOut)
	}
	code, out, _ := s.run(env, "source", "list", "--sanitize", "identity")
	if code != exitOK || !strings.Contains(out, `"resource":"subnet"`) || strings.Contains(out, `"profile":"vpc"`) {
		t.Errorf("exit %d stdout %s; want resource=subnet kept and the profile redacted", code, out)
	}
}
