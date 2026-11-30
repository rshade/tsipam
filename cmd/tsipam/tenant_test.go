package main

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// TestTenantDefaultCannotBeReserved covers the default-tenant refusal: exit 2
// and no registry created, whatever the case.
func TestTenantDefaultCannotBeReserved(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"default", "Default"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			wantRefusal(t, runScope(t, scopeAt(dir), "tenant", "reserve", name), exitUsage, codeValidationError)
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
				t.Errorf("registry directory = %v, %v; want none created", entries, err)
			}
		})
	}
}

// TestTenantCaseVariantIsACollision covers the case-variant scenario.
func TestTenantCaseVariantIsACollision(t *testing.T) {
	t.Parallel()
	selector, path := seedScopeRegistry(t, `{"tenants": {"acme": {}}}`)
	before := readScopeRegistry(t, path)
	wantRefusal(t, runScope(t, selector, "tenant", "reserve", "Acme"), exitFailure, codeRegistryCollision)
	if after := readScopeRegistry(t, path); after != before {
		t.Errorf("collision changed the registry:\n%s", after)
	}
}

// TestTenantRepeatChangesNothing covers the repeat scenario.
func TestTenantRepeatChangesNothing(t *testing.T) {
	t.Parallel()
	selector, path := seedScopeRegistry(t, `{"tenants": {"acme": {}}}`)
	before := readScopeRegistry(t, path)
	got := runScope(t, selector, "tenant", "reserve", "acme", "--format", formatJSON)
	wantOK(t, got)
	if data := decodeScope(t, got.stdout); data.Changed == nil || *data.Changed {
		t.Errorf("repeat result = %+v, want changed=false", data)
	}
	if after := readScopeRegistry(t, path); after != before {
		t.Errorf("repeat changed the registry:\n%s", after)
	}
}

// TestTenantInUseIsKept covers the in-use scenario: exit 1, a reason on stderr,
// and the registry unchanged.
func TestTenantInUseIsKept(t *testing.T) {
	t.Parallel()
	selector, path := seedScopeRegistry(t, spaceSeed)
	before := readScopeRegistry(t, path)
	got := runScope(t, selector, "tenant", "release", "acme", "--yes")
	wantRefusal(t, got, exitFailure, codeRegistryCollision)
	if !strings.Contains(decodeFailure(t, got.stderr).Message, "acme") {
		t.Errorf("stderr = %q, want it to name the reason", got.stderr)
	}
	if after := readScopeRegistry(t, path); after != before {
		t.Errorf("refused release changed the registry:\n%s", after)
	}
}

// TestDefaultTenantIsListed covers the listing scenario in both formats.
func TestDefaultTenantIsListed(t *testing.T) {
	t.Parallel()
	selector, _ := seedScopeRegistry(t, `{"siteIDs": {"1": "hq"}}`)
	got := runScope(t, selector, "tenant", "list", "--format", formatJSON)
	wantOK(t, got)
	data := decodeScope(t, got.stdout)
	if data.Tenants == nil || len(*data.Tenants) != 1 || (*data.Tenants)[0].Name != "default" {
		t.Errorf("tenants = %+v, want one entry named default", data.Tenants)
	}
	human := runScope(t, selector, "tenant", "list", "--format", formatHuman)
	wantOK(t, human)
	if !strings.HasPrefix(human.stdout, "default\t") {
		t.Errorf("human list = %q, want the default tenant first", human.stdout)
	}
}

// TestTenantListNeverOmitsTenants guards the collection rule: a registry with no
// tenants still lists the default one, so the tenants array is present.
func TestTenantListNeverOmitsTenants(t *testing.T) {
	t.Parallel()
	selector, _ := seedScopeRegistry(t, `{"siteIDs": {"1": "hq"}}`)
	got := runScope(t, selector, "tenant", "list", "--format", formatJSON)
	wantOK(t, got)
	if !strings.Contains(got.stdout, `"tenants":[`) {
		t.Errorf("stdout = %s, want a tenants array", got.stdout)
	}
}

func TestTenantReleaseAbsentIsNoOp(t *testing.T) {
	t.Parallel()
	selector, path := seedScopeRegistry(t, `{"siteIDs": {"1": "hq"}}`)
	before := readScopeRegistry(t, path)
	got := runScope(t, selector, "tenant", "release", "acme", "--yes", "--format", formatJSON)
	wantOK(t, got)
	if data := decodeScope(t, got.stdout); data.Changed == nil || *data.Changed {
		t.Errorf("release result = %+v, want changed=false", data)
	}
	if after := readScopeRegistry(t, path); after != before {
		t.Errorf("no-op release changed the registry:\n%s", after)
	}
}

// TestTenantReleaseNeedsApproval covers the unapproved-release scenario.
func TestTenantReleaseNeedsApproval(t *testing.T) {
	t.Parallel()
	selector, path := seedScopeRegistry(t, `{"tenants": {"acme": {}}}`)
	before := readScopeRegistry(t, path)
	wantRefusal(t, runScope(t, selector, "tenant", "release", "acme", "--format", formatJSON),
		exitUsage, "confirmation_required")
	if after := readScopeRegistry(t, path); after != before {
		t.Errorf("unapproved release changed the registry:\n%s", after)
	}
}

func TestTenantReserveDryRunLeavesBytesUnchanged(t *testing.T) {
	t.Parallel()
	selector, path := seedScopeRegistry(t, `{"tenants": {"acme": {}}}`)
	before := readScopeRegistry(t, path)
	got := runScope(t, selector, "tenant", "reserve", "initech", "--dry-run", "--format", formatJSON)
	wantOK(t, got)
	if data := decodeScope(t, got.stdout); data.Changed == nil || !*data.Changed {
		t.Errorf("rehearsal = %+v, want changed", data)
	}
	if after := readScopeRegistry(t, path); after != before {
		t.Errorf("rehearsal changed the registry:\n%s", after)
	}
}

// walkOutcome is the exit code and changed flag of one step of the walk.
type walkOutcome struct {
	code    int
	changed string
}

// walkTenantsAndSpaces runs one sequence of tenant, space, and site-ID commands
// against selector, and reports each step's outcome.
func walkTenantsAndSpaces(t *testing.T, selector []string) []walkOutcome {
	t.Helper()
	steps := [][]string{
		{"tenant", "reserve", "acme", "--owner", "alice"},
		{"tenant", "reserve", "acme"},
		{"space", "reserve", "corp", "--tenant", "acme"},
		{"site-id", "reserve", "3", "Boston"},
		{"space", "map", "corp", "3", "--tenant", "acme"},
		{"space", "map", "corp", "3", "--tenant", "acme"},
		{"tenant", "list"},
		{"space", "list", "--tenant", "acme"},
		{"space", "unmap", "corp", "3", "--tenant", "acme", "--yes"},
		{"space", "release", "corp", "--tenant", "acme", "--yes"},
		{"tenant", "release", "acme", "--yes"},
		{"tenant", "list"},
		{"space", "reserve", "lab", "--tenant", "globex"},
	}
	outcomes := make([]walkOutcome, len(steps))
	for index, args := range steps {
		got := runScope(t, selector, append(slices.Clone(args), "--format", formatJSON)...)
		outcomes[index] = walkOutcome{code: got.code}
		if got.code == exitOK {
			outcomes[index].changed = changedText(t, got.stdout)
		}
	}
	return outcomes
}

// changedText is the changed flag of a JSON result, or "-" when it has none.
func changedText(t *testing.T, stdout string) string {
	t.Helper()
	data := decodeScope(t, stdout)
	if data.Changed == nil {
		return "-"
	}
	if *data.Changed {
		return "true"
	}
	return "false"
}

// TestTenantsAndSpacesWalkMatchesAcrossBackends runs one walk against a file
// registry and a SQLite registry, and requires the same outcome at each step.
func TestTenantsAndSpacesWalkMatchesAcrossBackends(t *testing.T) {
	t.Parallel()
	fileSelector := scopeAt(t.TempDir())
	url, _ := sqliteURL(t)
	fileWalk := walkTenantsAndSpaces(t, fileSelector)
	sqliteWalk := walkTenantsAndSpaces(t, []string{"--registry", url})
	if !slices.Equal(fileWalk, sqliteWalk) {
		t.Errorf("file walk %+v, sqlite walk %+v", fileWalk, sqliteWalk)
	}
	for index, outcome := range fileWalk {
		if outcome.code != exitOK && index != len(fileWalk)-1 {
			t.Errorf("step %d exited %d", index, outcome.code)
		}
	}
	if fileWalk[len(fileWalk)-1].code != exitUsage {
		t.Errorf("final step exited %d, want 2: globex is not a tenant", fileWalk[len(fileWalk)-1].code)
	}
}

// TestTenantAndSpaceOutputLeaksNothing runs successes, a collision, a mapped-ID
// collision, an in-use release, and not-found errors, with names of at least
// three characters, and checks that neither stream names an identity at either
// sanitize level.
func TestTenantAndSpaceOutputLeaksNothing(t *testing.T) {
	t.Parallel()
	const seed = `{
		"siteIDs": {"3": "Boston-secret"},
		"tenants": {"acme-secret": {"owner": "owner-secret", "addressSpaces": {
			"corp-secret": {"sites": {"3": "Boston-secret"}, "subnetPools": {"10.44.0.0/24": "Boston-secret"}},
			"lab-secret": {}
		}}}
	}`
	secrets := []string{"acme-secret", "corp-secret", "lab-secret", "Boston-secret", "10.44.0.0/24", "owner-secret"}
	steps := map[string][]string{
		"success list":      {"space", "list", "--tenant", "acme-secret"},
		"success tenants":   {"tenant", "list"},
		"case variant":      {"tenant", "reserve", "ACME-SECRET"},
		"mapped ID":         {"space", "map", "lab-secret", "3", "--tenant", "acme-secret"},
		"in-use release":    {"tenant", "release", "acme-secret", "--yes"},
		"not-found":         {"space", "list", "--tenant", "globex-secret"},
		"not-found release": {"space", "unmap", "missing-secret", "3", "--tenant", "acme-secret", "--yes"},
	}
	for name, args := range steps {
		for _, level := range []string{"identity", "strict"} {
			t.Run(name+"/"+level, func(t *testing.T) {
				t.Parallel()
				selector, _ := seedScopeRegistry(t, seed)
				got := runScope(t, selector, append(slices.Clone(args), "--sanitize", level)...)
				text := got.stdout + got.stderr + failureText(t, got.stderr)
				for _, secret := range secrets {
					assertNoLeak(t, text, secret)
				}
			})
		}
	}
}

// TestMalformedTenantDoesNotBlockOthers covers the isolation scenarios: the
// default space still works, another tenant still lists, and a site ID no
// malformed tenant maps can be released.
// The seed is already in the store's canonical layout: every write formats the
// whole file, as it did before tenants existed, so only a formatted block can
// stay byte for byte.
func TestMalformedTenantDoesNotBlockOthers(t *testing.T) {
	t.Parallel()
	const tenants = `"tenants": {
		"acme":   {"addressSpaces": {"corp": {"subnetPools": {"10.44.0.1/16": "Boston"}}}},
		"globex": {"addressSpaces": {"corp": {"subnetPools": {"10.50.0.0/24": "Boston"}}}}
	}`
	selector, path := seedScopeRegistry(t, "{\n\t\"siteIDs\": {\"3\": \"Boston\"},\n\t"+tenants+",\n}\n")
	wantOK(t, runScope(t, selector, "subnet", "list"))
	wantOK(t, runScope(t, selector, "subnet", "reserve", "10.9.0.0/24", "hq"))
	if after := readScopeRegistry(t, path); !strings.Contains(after, tenants) {
		t.Errorf("subnet reserve changed the malformed tenants:\n%s", after)
	}
	wantOK(t, runScope(t, selector, "space", "list", "--tenant", "globex"))
	wantOK(t, runScope(t, selector, "site-id", "release", "3", "--yes"))
}

func TestMalformedTenantDoesNotBlockSiteIDRelease(t *testing.T) {
	t.Parallel()
	selector, _ := seedScopeRegistry(t, `{
		"siteIDs": {"3": "Boston"},
		"tenants": {"acme": {"addressSpaces": {"corp": {"subnetPools": {"10.44.0.1/16": "Boston"}}}}}
	}`)
	got := runScope(t, selector, "site-id", "release", "3", "--yes", "--format", formatJSON)
	wantOK(t, got)
	if data := decodeScope(t, got.stdout); data.Changed == nil || !*data.Changed {
		t.Errorf("release = %+v, want changed=true", data)
	}
}

// An invalid tenant still keeps the site IDs it maps: releasing one would leave
// it a mapping to nothing. IDs it does not map are released as usual.
func TestInvalidTenantKeepsTheSiteIDsItMaps(t *testing.T) {
	t.Parallel()
	selector, path := seedScopeRegistry(t, `{
		"siteIDs": {"3": "Boston", "4": "Chicago"},
		"tenants": {"acme": {"addressSpaces": {"corp": {
			"sites": {"3": "Boston"},
			"subnetPools": {"10.44.0.1/16": "Boston"}
		}}}}
	}`)
	before := readScopeRegistry(t, path)
	got := runScope(t, selector, "site-id", "release", "3", "--yes")
	wantRefusal(t, got, exitFailure, codeRegistryCollision)
	if message := decodeFailure(t, got.stderr).Message; !strings.Contains(message, "acme") ||
		!strings.Contains(message, "corp") {
		t.Errorf("refusal = %q, want it to name tenant acme and space corp", message)
	}
	if after := readScopeRegistry(t, path); after != before {
		t.Errorf("refused release changed the registry:\n%s", after)
	}
	sanitized := runScope(t, selector, "site-id", "release", "3", "--yes", "--sanitize", "identity")
	for _, name := range []string{"acme", "corp", "Boston"} {
		if strings.Contains(sanitized.stderr, name) {
			t.Errorf("sanitized refusal leaks %q: %s", name, sanitized.stderr)
		}
	}
	wantOK(t, runScope(t, selector, "site-id", "release", "4", "--yes"))
}

// TestSiteIDIsTailnetWide covers the tailnet-wide site-ID scenario: a second
// tenant cannot map an ID that the first tenant already maps.
func TestSiteIDIsTailnetWide(t *testing.T) {
	t.Parallel()
	selector, path := seedScopeRegistry(t, `{
		"siteIDs": {"3": "Boston"},
		"tenants": {
			"acme": {"addressSpaces": {"corp": {"sites": {"3": "Boston"}}}},
			"globex": {"addressSpaces": {"corp": {}}}
		}
	}`)
	before := readScopeRegistry(t, path)
	got := runScope(t, selector, "space", "map", "corp", "3", "--tenant", "globex")
	wantRefusal(t, got, exitFailure, codeRegistryCollision)
	if message := decodeFailure(t, got.stderr).Message; !strings.Contains(message, "acme") {
		t.Errorf("refusal = %q, want it to name acme", message)
	}
	if after := readScopeRegistry(t, path); after != before {
		t.Errorf("refused map changed the registry:\n%s", after)
	}
}

// TestUnknownTenantIsAnError covers the typo scenario: a space command given an
// unknown tenant exits 2, names the tenant, and creates nothing.
func TestUnknownTenantIsAnError(t *testing.T) {
	t.Parallel()
	selector, path := seedScopeRegistry(t, `{"tenants": {"acme": {}}}`)
	before := readScopeRegistry(t, path)
	got := runScope(t, selector, "space", "reserve", "corp", "--tenant", "acmee")
	wantRefusal(t, got, exitUsage, codeValidationError)
	if message := decodeFailure(t, got.stderr).Message; !strings.Contains(message, "acmee") {
		t.Errorf("refusal = %q, want it to name acmee", message)
	}
	if after := readScopeRegistry(t, path); after != before {
		t.Errorf("typo changed the registry:\n%s", after)
	}
}
