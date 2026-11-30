package main

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/rshade/tsipam/internal/registry/hujsonstore"
)

// spaceRun is one run of the tenant, space, or site-ID commands.
type spaceRun struct {
	code           int
	stdout, stderr string
}

// scopeAt selects the file registry in dir.
func scopeAt(dir string) []string { return []string{"--registry-dir", dir} }

// runScope runs args with the registry selector appended.
func runScope(t *testing.T, selector []string, args ...string) spaceRun {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := runCLI(t.Context(), append(slices.Clone(args), selector...), emptyEnvironment, &stdout, &stderr, nil)
	return spaceRun{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

// seedScopeRegistry writes content as the local registry in a new directory.
func seedScopeRegistry(t *testing.T, content string) ([]string, string) {
	t.Helper()
	dir := t.TempDir()
	return scopeAt(dir), writeAggregateRegistry(t, dir, localTailnet, content)
}

func readScopeRegistry(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func wantOK(t *testing.T, got spaceRun) {
	t.Helper()
	if got.code != exitOK {
		t.Fatalf("exit = %d, want 0; stdout %q, stderr %s", got.code, got.stdout, got.stderr)
	}
}

// wantRefusal asserts a refusal: the exit code, no stdout, and the error code.
func wantRefusal(t *testing.T, got spaceRun, exit int, errorCode string) {
	t.Helper()
	failure := decodeFailure(t, got.stderr)
	if got.code != exit || got.stdout != "" || failure.ErrorCode != errorCode {
		t.Fatalf("exit = %d, stdout = %q, error = %+v; want exit %d and %s",
			got.code, got.stdout, failure, exit, errorCode)
	}
}

func decodeScope(t *testing.T, stdout string) outputEnvelope {
	t.Helper()
	var data outputEnvelope
	if err := decodeData([]byte(stdout), &data); err != nil {
		t.Fatalf("decoding %q: %v", stdout, err)
	}
	return data
}

// spaceSeed holds a tenant with two spaces, a reserved site ID per site, and a
// pool. Its site IDs are 3 (Boston) and 4 (Chicago); corp maps neither yet.
const spaceSeed = `{
	"siteIDs": {"3": "Boston", "4": "Chicago"},
	"tenants": {
		"acme": {"addressSpaces": {
			"corp": {"subnetPools": {"10.0.0.0/24": "Boston"}},
			"lab": {}
		}}
	}
}`

func TestSpaceDefaultNameCannotBeTaken(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"tailnet", "Tailnet"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			got := runScope(t, scopeAt(dir), "space", "reserve", name)
			wantRefusal(t, got, exitUsage, codeValidationError)
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
				t.Errorf("registry directory = %v, %v; want none created", entries, err)
			}
		})
	}
}

func TestSpaceDefaultCannotBeReleasedOrMapped(t *testing.T) {
	t.Parallel()
	selector, path := seedScopeRegistry(t, spaceSeed)
	before := readScopeRegistry(t, path)
	for _, args := range [][]string{
		{"space", "release", "tailnet", "--yes"},
		{"space", "map", "tailnet", "3"},
	} {
		wantRefusal(t, runScope(t, selector, args...), exitUsage, codeValidationError)
	}
	if after := readScopeRegistry(t, path); after != before {
		t.Errorf("registry changed:\n%s", after)
	}
}

// TestSpaceNameGrammar covers both name scenarios: a separator is invalid
// input, and a case variant is a collision.
func TestSpaceNameGrammar(t *testing.T) {
	t.Parallel()
	selector, path := seedScopeRegistry(t, `{"tenants": {"default": {"addressSpaces": {"Boston": {}}}}}`)
	before := readScopeRegistry(t, path)
	wantRefusal(t, runScope(t, selector, "space", "reserve", "bos:ton"), exitUsage, codeValidationError)
	if after := readScopeRegistry(t, path); after != before {
		t.Errorf("registry changed by an invalid name:\n%s", after)
	}
	wantRefusal(t, runScope(t, selector, "space", "reserve", "boston"), exitFailure, codeRegistryCollision)
	if after := readScopeRegistry(t, path); after != before {
		t.Errorf("registry changed by a case variant:\n%s", after)
	}
}

func TestSpaceReserveCreatesTheRegistry(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	got := runScope(t, scopeAt(dir), "space", "reserve", "Boston", "--format", formatJSON)
	wantOK(t, got)
	if data := decodeScope(t, got.stdout); data.Changed == nil || !*data.Changed || data.Space != "Boston" {
		t.Errorf("result = %+v, want Space Boston and changed", data)
	}
	if _, err := os.Stat(hujsonstore.Path(dir, localTailnet)); err != nil {
		t.Errorf("registry not created: %v", err)
	}
}

// TestSpaceRepeatKeepsMetadata covers the repeat scenario: the owner recorded
// by the first reserve is kept, and the second run leaves the bytes alone.
func TestSpaceRepeatKeepsMetadata(t *testing.T) {
	t.Parallel()
	selector, path := seedScopeRegistry(t, `{}`)
	wantOK(t, runScope(t, selector, "space", "reserve", "Boston", "--owner", "alice"))
	before := readScopeRegistry(t, path)
	got := runScope(t, selector, "space", "reserve", "Boston", "--format", formatJSON)
	wantOK(t, got)
	if data := decodeScope(t, got.stdout); data.Changed == nil || *data.Changed {
		t.Errorf("repeat result = %+v, want changed=false", data)
	}
	if after := readScopeRegistry(t, path); after != before {
		t.Errorf("repeat changed the registry:\n%s", after)
	}
}

// TestSpaceReleaseNeverRemovesPools covers the three release scenarios: a space
// in use is kept, an absent space is a no-op, and an empty space is removed.
func TestSpaceReleaseNeverRemovesPools(t *testing.T) {
	t.Parallel()
	selector, path := seedScopeRegistry(t, spaceSeed)
	before := readScopeRegistry(t, path)

	refusal := runScope(t, selector, "space", "release", "corp", "--tenant", "acme", "--yes")
	wantRefusal(t, refusal, exitFailure, codeRegistryCollision)
	if !strings.Contains(decodeFailure(t, refusal.stderr).Message, "corp") {
		t.Errorf("refusal stderr = %q, want it to name the space", refusal.stderr)
	}
	if after := readScopeRegistry(t, path); after != before {
		t.Errorf("refused release changed the registry:\n%s", after)
	}

	absent := runScope(t, selector, "space", "release", "Missing", "--tenant", "acme", "--yes", "--format", formatJSON)
	wantOK(t, absent)
	if data := decodeScope(t, absent.stdout); data.Changed == nil || *data.Changed {
		t.Errorf("absent release = %+v, want changed=false", data)
	}

	wantOK(t, runScope(t, selector, "space", "release", "lab", "--tenant", "acme", "--yes"))
	listed := runScope(t, selector, "space", "list", "--tenant", "acme")
	if strings.Contains(listed.stdout, "lab") || !strings.Contains(listed.stdout, "corp") {
		t.Errorf("space list = %q, want corp and no lab", listed.stdout)
	}
}

// TestSpaceMapReservedID covers the mapping scenario, the two-sites scenario,
// and the tenant's own site label.
func TestSpaceMapReservedID(t *testing.T) {
	t.Parallel()
	selector, _ := seedScopeRegistry(t, spaceSeed)
	got := runScope(t, selector, "space", "map", "corp", "3", "--tenant", "acme", "--format", formatJSON)
	wantOK(t, got)
	if data := decodeScope(
		t,
		got.stdout,
	); data.Changed == nil || !*data.Changed || data.ID != "3" ||
		data.Site != "Boston" {
		t.Errorf("map result = %+v, want changed site 3 Boston", data)
	}
	wantOK(t, runScope(t, selector, "space", "map", "corp", "4", "--tenant", "acme"))
	listed := runScope(t, selector, "space", "list", "--tenant", "acme", "--format", formatJSON)
	wantOK(t, listed)
	if data := decodeScope(t, listed.stdout); data.Spaces == nil || len(*data.Spaces) != 2 {
		t.Fatalf("space list = %+v, want two spaces", data)
	}
	if out := runScope(
		t,
		selector,
		"space",
		"list",
		"--tenant",
		"acme",
		"--format",
		formatHuman,
	); !strings.Contains(
		out.stdout,
		"3:Boston",
	) ||
		!strings.Contains(out.stdout, "4:Chicago") {
		t.Errorf("human list = %q, want both sites shown", out.stdout)
	}
}

func TestSpaceMapTenantSiteLabel(t *testing.T) {
	t.Parallel()
	selector, _ := seedScopeRegistry(t, `{
		"siteIDs": {"3": "acme-boston"},
		"tenants": {"acme": {"addressSpaces": {"corp": {"subnetPools": {"10.0.0.0/24": "Boston"}}}}}
	}`)
	got := runScope(t, selector, "space", "map", "corp", "3", "--site", "Boston", "--tenant", "acme",
		"--format", formatJSON)
	wantOK(t, got)
	if data := decodeScope(t, got.stdout); data.Site != "Boston" || data.ID != "3" {
		t.Errorf("map result = %+v, want site ID 3 bound to Boston", data)
	}
}

func TestSpaceMapRefusals(t *testing.T) {
	t.Parallel()
	seed := `{
		"siteIDs": {"3": "Boston", "4": "Chicago"},
		"tenants": {"acme": {"addressSpaces": {
			"corp": {"sites": {"3": "Boston"}, "subnetPools": {"10.0.0.0/24": "Boston"}},
			"lab": {}
		}}}
	}`
	tests := map[string]struct {
		args      []string
		errorCode string
		exit      int
		names     string
	}{
		"unreserved ID": {
			args:      []string{"space", "map", "corp", "9", "--tenant", "acme"},
			exit:      exitUsage,
			errorCode: codeValidationError,
		},
		"ID mapped elsewhere": {
			args:      []string{"space", "map", "lab", "3", "--tenant", "acme"},
			exit:      exitFailure,
			errorCode: codeRegistryCollision,
			names:     "corp",
		},
		"second site needs unmap": {
			args:      []string{"space", "map", "corp", "3", "--site", "Chicago", "--tenant", "acme"},
			exit:      exitFailure,
			errorCode: codeRegistryCollision,
			names:     "Boston",
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			selector, path := seedScopeRegistry(t, seed)
			before := readScopeRegistry(t, path)
			got := runScope(t, selector, test.args...)
			wantRefusal(t, got, test.exit, test.errorCode)
			if test.names != "" && !strings.Contains(decodeFailure(t, got.stderr).Message, test.names) {
				t.Errorf("refusal = %q, want it to name %q", got.stderr, test.names)
			}
			if after := readScopeRegistry(t, path); after != before {
				t.Errorf("refused map changed the registry:\n%s", after)
			}
		})
	}
}

// TestSpaceViaPrefix covers the via-prefix scenario, a bare decimal, and a
// prefix that is not 4via6. The prefix's hex site ID 0x14 is decimal 20.
func TestSpaceViaPrefix(t *testing.T) {
	t.Parallel()
	selector, _ := seedScopeRegistry(t, `{
		"siteIDs": {"14": "Boston", "20": "Chicago"},
		"tenants": {"acme": {"addressSpaces": {"corp": {}}}}
	}`)
	got := runScope(t, selector, "space", "map", "corp", "fd7a:115c:a1e0:b1a:0:14:a00:0/120", "--tenant", "acme",
		"--format", formatJSON)
	wantOK(t, got)
	if data := decodeScope(t, got.stdout); data.ID != "20" {
		t.Errorf("via map result = %+v, want site ID 20", data)
	}
	bare := runScope(t, selector, "space", "map", "corp", "14", "--tenant", "acme", "--format", formatJSON)
	wantOK(t, bare)
	if data := decodeScope(t, bare.stdout); data.ID != "14" {
		t.Errorf("bare map result = %+v, want site ID 14", data)
	}
	refused := runScope(t, selector, "space", "map", "corp", "2001:db8::/48", "--tenant", "acme")
	wantRefusal(t, refused, exitUsage, codeValidationError)
}

// TestSpaceUnmapKeepsPoolsAndReservation covers the explicit unmap scenario,
// the other-site scenario, and an unmap given by a via prefix.
func TestSpaceUnmapKeepsPoolsAndReservation(t *testing.T) {
	t.Parallel()
	selector, _ := seedScopeRegistry(t, `{
		"siteIDs": {"3": "Boston", "4": "Chicago"},
		"tenants": {"acme": {"addressSpaces": {"corp": {
			"sites": {"3": "Boston", "4": "Chicago"}, "subnetPools": {"10.0.0.0/24": "Boston"}
		}}}}
	}`)
	wantOK(t, runScope(t, selector, "space", "unmap", "corp", "fd7a:115c:a1e0:b1a:0:3:a00:0/120",
		"--tenant", "acme", "--yes"))
	listed := runScope(t, selector, "space", "list", "--tenant", "acme", "--format", formatHuman)
	if strings.Contains(listed.stdout, "3:Boston") || !strings.Contains(listed.stdout, "4:Chicago") {
		t.Errorf("space list = %q, want site 4 kept and site 3 removed", listed.stdout)
	}
	if out := runScope(
		t,
		selector,
		"site-id",
		"list",
		"--format",
		formatHuman,
	); !strings.Contains(
		out.stdout,
		"3\tBoston",
	) {
		t.Errorf("site-id list = %q, want the reservation of 3 kept", out.stdout)
	}
	got := runScope(t, selector, "space", "list", "--tenant", "acme", "--format", formatJSON)
	wantOK(t, got)
	if data := decodeScope(t, got.stdout); data.Spaces == nil || len(*data.Spaces) != 1 ||
		len((*data.Spaces)[0].Mappings) != 1 {
		t.Errorf("space list = %+v, want corp with one mapping", data)
	}
}

func TestSpaceUnmapOfAnUnmappedIDIsNoOp(t *testing.T) {
	t.Parallel()
	selector, path := seedScopeRegistry(t, spaceSeed)
	before := readScopeRegistry(t, path)
	got := runScope(t, selector, "space", "unmap", "corp", "3", "--tenant", "acme", "--yes", "--format", formatJSON)
	wantOK(t, got)
	if data := decodeScope(t, got.stdout); data.Changed == nil || *data.Changed {
		t.Errorf("unmap result = %+v, want changed=false", data)
	}
	if after := readScopeRegistry(t, path); after != before {
		t.Errorf("no-op unmap changed the registry:\n%s", after)
	}
}

// TestSpaceListIsDeterministic covers the sort order and the zero-count mapping.
func TestSpaceListIsDeterministic(t *testing.T) {
	t.Parallel()
	selector, _ := seedScopeRegistry(t, `{
		"siteIDs": {"3": "Bostn"},
		"tenants": {"acme": {"addressSpaces": {
			"lab": {}, "corp": {"sites": {"3": "Bostn"}, "subnetPools": {"10.0.0.0/24": "Boston"}}
		}}}
	}`)
	got := runScope(t, selector, "space", "list", "--tenant", "acme", "--format", formatJSON)
	wantOK(t, got)
	data := decodeScope(t, got.stdout)
	if data.Spaces == nil || len(*data.Spaces) != 2 || (*data.Spaces)[0].Name != "corp" ||
		(*data.Spaces)[1].Name != "lab" {
		t.Fatalf("spaces = %+v, want corp then lab", data.Spaces)
	}
	if mappings := (*data.Spaces)[0].Mappings; len(mappings) != 1 || mappings[0].PoolCount != 0 {
		t.Errorf("mappings = %+v, want one mapping with no pools", mappings)
	}
}

func TestSpaceListWithNoSpacesIsAnEmptyArray(t *testing.T) {
	t.Parallel()
	selector, _ := seedScopeRegistry(t, `{"tenants": {"acme": {}}}`)
	got := runScope(t, selector, "space", "list", "--tenant", "acme", "--format", formatJSON)
	wantOK(t, got)
	if !strings.Contains(got.stdout, `"spaces":[]`) {
		t.Errorf("stdout = %s, want spaces []", got.stdout)
	}
}

func TestUnknownSpaceIsAnError(t *testing.T) {
	t.Parallel()
	selector, path := seedScopeRegistry(t, spaceSeed)
	before := readScopeRegistry(t, path)
	for _, args := range [][]string{
		{"space", "map", "nope", "3", "--tenant", "acme"},
		{"space", "unmap", "nope", "3", "--tenant", "acme", "--yes"},
	} {
		got := runScope(t, selector, args...)
		wantRefusal(t, got, exitUsage, codeValidationError)
		if !strings.Contains(decodeFailure(t, got.stderr).Message, "nope") {
			t.Errorf("stderr = %q, want it to name the space", got.stderr)
		}
	}
	if after := readScopeRegistry(t, path); after != before {
		t.Errorf("unknown space changed the registry:\n%s", after)
	}
}

// TestSpaceCommentSurvives covers the comment scenario for a space write.
func TestSpaceCommentSurvives(t *testing.T) {
	t.Parallel()
	const content = "{\n\t// acme's lab, do not remove\n\t\"tenants\": {\n\t\t\"acme\": {\"addressSpaces\": {\n" +
		"\t\t\t\"corp\": {\"subnetPools\": {\"10.0.0.0/24\": \"Boston\"}},\n\t\t}},\n\t},\n}\n"
	selector, path := seedScopeRegistry(t, content)
	wantOK(t, runScope(t, selector, "space", "reserve", "lab", "--tenant", "acme"))
	if after := readScopeRegistry(t, path); !strings.Contains(after, "// acme's lab, do not remove") {
		t.Errorf("registry lost its comment:\n%s", after)
	}
}

// TestRepeatedSiteIDIsInvalid covers a hand edit that maps one ID in two spaces.
func TestRepeatedSiteIDIsInvalid(t *testing.T) {
	t.Parallel()
	selector, _ := seedScopeRegistry(t, `{
		"siteIDs": {"3": "Boston"},
		"tenants": {"acme": {"addressSpaces": {
			"corp": {"sites": {"3": "Boston"}}, "lab": {"sites": {"3": "Boston"}}
		}}}
	}`)
	got := runScope(t, selector, "space", "list", "--tenant", "acme")
	if got.code != exitUsage || got.stdout != "" {
		t.Errorf("exit = %d, stdout = %q; want exit 2 and no stdout", got.code, got.stdout)
	}
}

// TestSpaceRehearsedMappingWritesNothing covers the rehearsal scenario.
func TestSpaceRehearsedMappingWritesNothing(t *testing.T) {
	t.Parallel()
	selector, path := seedScopeRegistry(t, spaceSeed)
	before := readScopeRegistry(t, path)
	got := runScope(t, selector, "space", "map", "corp", "3", "--tenant", "acme", "--dry-run", "--format", formatJSON)
	wantOK(t, got)
	if data := decodeScope(t, got.stdout); data.Changed == nil || !*data.Changed {
		t.Errorf("rehearsal = %+v, want changed", data)
	}
	if after := readScopeRegistry(t, path); after != before {
		t.Errorf("rehearsal changed the registry:\n%s", after)
	}
}

// TestSpaceReleaseNeedsApproval covers the unapproved release scenario.
func TestSpaceReleaseNeedsApproval(t *testing.T) {
	t.Parallel()
	selector, path := seedScopeRegistry(t, spaceSeed)
	before := readScopeRegistry(t, path)
	got := runScope(t, selector, "space", "release", "lab", "--tenant", "acme", "--format", formatJSON)
	wantRefusal(t, got, exitUsage, "confirmation_required")
	if after := readScopeRegistry(t, path); after != before {
		t.Errorf("unapproved release changed the registry:\n%s", after)
	}
}

// TestSiteIDMappedBySpaceIsKept covers the site-ID release scenario: a mapped
// ID is kept, and naming the tenant and space in the refusal is allowed.
func TestSiteIDMappedBySpaceIsKept(t *testing.T) {
	t.Parallel()
	selector, path := seedScopeRegistry(t, spaceSeed)
	wantOK(t, runScope(t, selector, "space", "map", "corp", "3", "--tenant", "acme"))
	before := readScopeRegistry(t, path)
	got := runScope(t, selector, "site-id", "release", "3", "--yes")
	wantRefusal(t, got, exitFailure, codeRegistryCollision)
	message := decodeFailure(t, got.stderr).Message
	if !strings.Contains(message, "acme") || !strings.Contains(message, "corp") {
		t.Errorf("refusal = %q, want it to name tenant acme and space corp", message)
	}
	if after := readScopeRegistry(t, path); after != before {
		t.Errorf("refused release changed the registry:\n%s", after)
	}
}

// TestSiteIDUnmappedIsReleased covers the unmapped-ID release scenario.
func TestSiteIDUnmappedIsReleased(t *testing.T) {
	t.Parallel()
	selector, _ := seedScopeRegistry(t, spaceSeed)
	wantOK(t, runScope(t, selector, "space", "map", "corp", "3", "--tenant", "acme"))
	wantOK(t, runScope(t, selector, "space", "unmap", "corp", "3", "--tenant", "acme", "--yes"))
	got := runScope(t, selector, "site-id", "release", "3", "--yes", "--format", formatJSON)
	wantOK(t, got)
	if data := decodeScope(t, got.stdout); data.Changed == nil || !*data.Changed {
		t.Errorf("release = %+v, want changed=true", data)
	}
}
