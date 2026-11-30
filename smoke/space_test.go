//go:build smoke

package smoke_test

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
)

// viaPrefixSite20 is the 4via6 prefix of site ID 20. The policy writes the ID
// in hexadecimal, so the prefix carries 14 where the decimal ID is 20.
const viaPrefixSite20 = "fd7a:115c:a1e0:b1a:0:14:a00:0/120"

const errRegistryCollision = "registry_collision"

type subnetRow struct {
	CIDR     string   `json:"cidr"`
	Site     string   `json:"site"`
	Mappings []viaRow `json:"mappings"`
}

type viaRow struct {
	Label  string `json:"label"`
	SiteID string `json:"site_id"`
	Site   string `json:"site"`
	CIDR   string `json:"cidr"`
	Route  string `json:"route"`
}

type spaceRow struct {
	Tenant    string        `json:"tenant"`
	Name      string        `json:"name"`
	PoolCount int           `json:"pool_count"`
	Mappings  *[]siteMapRow `json:"mappings"`
}

type siteMapRow struct {
	SiteID    string `json:"site_id"`
	Site      string `json:"site"`
	PoolCount int    `json:"pool_count"`
}

type tenantRow struct {
	Name       string `json:"name"`
	SpaceCount int    `json:"space_count"`
}

// recordedStep is one command's masked data, kept so two backends can be
// compared step by step.
type recordedStep struct {
	name string
	data any
}

// spaceWalk drives one registry through commands and records every step.
type spaceWalk struct {
	t     *testing.T
	url   string
	steps []recordedStep
}

func registryURL(t *testing.T, backend string) string {
	t.Helper()
	if backend == "sqlite" {
		return "sqlite://" + filepath.Join(t.TempDir(), "tsipam.db")
	}
	return "file://" + t.TempDir()
}

func (w *spaceWalk) cmd(args ...string) []string {
	return append(args, "--registry", w.url, "--tailnet", defaultAlias, flagFormat, formatJSON)
}

// ok runs a command that must succeed and records its data.
func (w *spaceWalk) ok(name string, args ...string) envelope {
	w.t.Helper()
	res := run(w.t, nil, w.cmd(args...)...)
	expect(w.t, res, exitOK)
	env := decodeEnvelope(w.t, res.stdout)
	var document struct {
		Data any `json:"data"`
	}
	if err := json.Unmarshal([]byte(res.stdout), &document); err != nil {
		w.t.Fatalf("%s: %v", name, err)
	}
	w.steps = append(w.steps, recordedStep{name: name, data: maskVolatile(document.Data)})
	return env
}

// refuse runs a command that must exit with code, and records its error code.
func (w *spaceWalk) refuse(name string, code int, errorCode string, args ...string) {
	w.t.Helper()
	res := run(w.t, nil, w.cmd(args...)...)
	expect(w.t, res, code)
	failed := decodeFailure(w.t, res.stderr)
	if failed.ErrorCode != errorCode {
		w.t.Errorf("%s: error_code = %q, want %q", name, failed.ErrorCode, errorCode)
	}
	w.steps = append(w.steps, recordedStep{name: name, data: failed.ErrorCode})
}

// maskVolatile hides the timestamp a reservation stamps, the one field that
// differs between two runs of the same command.
func maskVolatile(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		for key, inner := range typed {
			if key == "reserved_at" {
				typed[key] = "<masked>"
				continue
			}
			typed[key] = maskVolatile(inner)
		}
	case []any:
		for index := range typed {
			typed[index] = maskVolatile(typed[index])
		}
	}
	return value
}

func assertChanged(t *testing.T, env envelope, want bool) {
	t.Helper()
	var changed bool
	env.field(t, "changed", &changed)
	if changed != want {
		t.Errorf("changed = %t, want %t", changed, want)
	}
}

func assertScope(t *testing.T, env envelope, tenant, space string) {
	t.Helper()
	var gotTenant, gotSpace string
	env.field(t, "tenant", &gotTenant)
	env.field(t, "space", &gotSpace)
	if gotTenant != tenant || gotSpace != space {
		t.Errorf("scope = %q/%q, want %q/%q", gotTenant, gotSpace, tenant, space)
	}
}

func assertMapResult(t *testing.T, env envelope, id, site string) {
	t.Helper()
	var gotID, gotSite string
	env.field(t, "id", &gotID)
	env.field(t, "site", &gotSite)
	if gotID != id || gotSite != site {
		t.Errorf("map result = %s %s, want %s %s", gotID, gotSite, id, site)
	}
	assertChanged(t, env, true)
}

// walkSpaces runs the sequence both backends must answer alike, asserts the
// fields a space result carries, and returns the recorded steps.
func walkSpaces(t *testing.T, url string) []recordedStep {
	t.Helper()
	w := &spaceWalk{t: t, url: url}

	tenant := w.ok("tenant reserve", "tenant", "reserve", "acme", "--owner", "ops")
	assertChanged(t, tenant, true)
	assertSpaceReserved(t, w)
	w.ok("site-id reserve 3", "site-id", "reserve", "3", "acme-boston")
	w.ok("site-id reserve 20", "site-id", "reserve", "20", "Chicago")

	assertMapResult(t, w.ok("space map 3", "space", "map", "corp", "3", "--tenant", "acme", "--site", "Boston"), "3", "Boston")
	assertMapResult(t, w.ok("space map 20 by prefix", "space", "map", "corp", viaPrefixSite20, "--tenant", "acme"), "20", "Chicago")

	assertChanged(t, w.ok("subnet reserve", "subnet", "reserve", "10.0.0.0/24", "Boston", "--tenant", "acme", "--space", "corp"), true)
	assertSubnetListed(t, w)
	assertSpacesListed(t, w)

	w.refuse("space release in use", exitRefused, errRegistryCollision, "space", "release", "corp", "--tenant", "acme", "--yes")

	assertChanged(t, w.ok("space unmap 3", "space", "unmap", "corp", "3", "--tenant", "acme", "--yes"), true)
	w.ok("space unmap 20 by prefix", "space", "unmap", "corp", viaPrefixSite20, "--tenant", "acme", "--yes")
	assertUnmapped(t, w)

	w.ok("subnet release", "subnet", "release", "10.0.0.0/24", "--tenant", "acme", "--space", "corp", "--yes")
	w.ok("space release", "space", "release", "corp", "--tenant", "acme", "--yes")
	w.ok("site-id release 3", "site-id", "release", "3", "--yes")
	w.ok("site-id release 20", "site-id", "release", "20", "--yes")
	w.ok("tenant release", "tenant", "release", "acme", "--yes")
	assertOnlyDefaultTenant(t, w)

	return w.steps
}

func assertSpaceReserved(t *testing.T, w *spaceWalk) {
	t.Helper()
	assertChanged(t, w.ok("space reserve", "space", "reserve", "corp", "--tenant", "acme"), true)
}

func assertSubnetListed(t *testing.T, w *spaceWalk) {
	t.Helper()
	listed := w.ok("subnet list", "subnet", "list", "--tenant", "acme", "--space", "corp")
	assertScope(t, listed, "acme", "corp")
	var pools []subnetRow
	listed.field(t, "subnet_pools", &pools)
	if len(pools) != 1 || pools[0].CIDR != "10.0.0.0/24" || pools[0].Site != "Boston" {
		t.Fatalf("subnet_pools = %+v, want the Boston pool", pools)
	}
	mappings := pools[0].Mappings
	if len(mappings) != 1 {
		t.Fatalf("mappings = %+v, want one label", mappings)
	}
	want := viaRow{
		Label:  "4via6:3:Boston:10.0.0.0/24",
		SiteID: "3",
		Site:   "Boston",
		CIDR:   "10.0.0.0/24",
		Route:  "fd7a:115c:a1e0:b1a:0:3:a00:0/120",
	}
	if mappings[0] != want {
		t.Errorf("mapping = %+v, want %+v", mappings[0], want)
	}
}

func assertSpacesListed(t *testing.T, w *spaceWalk) {
	t.Helper()
	listed := w.ok("space list", "space", "list", "--tenant", "acme")
	var spaces []spaceRow
	listed.field(t, "spaces", &spaces)
	if len(spaces) != 1 || spaces[0].Name != "corp" || spaces[0].Tenant != "acme" || spaces[0].PoolCount != 1 {
		t.Fatalf("spaces = %+v, want corp of acme with one pool", spaces)
	}
	want := []siteMapRow{{SiteID: "3", Site: "Boston", PoolCount: 1}, {SiteID: "20", Site: "Chicago", PoolCount: 0}}
	if spaces[0].Mappings == nil || !reflect.DeepEqual(*spaces[0].Mappings, want) {
		t.Errorf("mappings = %+v, want %+v", spaces[0].Mappings, want)
	}
}

func assertUnmapped(t *testing.T, w *spaceWalk) {
	t.Helper()
	listed := w.ok("space list after unmap", "space", "list", "--tenant", "acme")
	var spaces []spaceRow
	listed.field(t, "spaces", &spaces)
	if len(spaces) != 1 || spaces[0].PoolCount != 1 {
		t.Fatalf("spaces = %+v, want the pool kept after unmap", spaces)
	}
	if spaces[0].Mappings == nil || len(*spaces[0].Mappings) != 0 {
		t.Errorf("mappings = %+v, want an empty array", spaces[0].Mappings)
	}
}

func assertOnlyDefaultTenant(t *testing.T, w *spaceWalk) {
	t.Helper()
	listed := w.ok("tenant list", "tenant", "list")
	var tenants []tenantRow
	listed.field(t, "tenants", &tenants)
	want := []tenantRow{{Name: "default", SpaceCount: 0}}
	if !reflect.DeepEqual(tenants, want) {
		t.Errorf("tenants = %+v, want %+v", tenants, want)
	}
}

// TestSpacesMatchAcrossBackends walks tenants, spaces, site IDs, and mappings
// through a file registry and a SQLite registry, and requires the same data at
// every step once the timestamp is masked.
func TestSpacesMatchAcrossBackends(t *testing.T) {
	t.Parallel()
	file := walkSpaces(t, registryURL(t, "file"))
	sqlite := walkSpaces(t, registryURL(t, "sqlite"))
	if len(file) != len(sqlite) {
		t.Fatalf("file ran %d steps, sqlite %d", len(file), len(sqlite))
	}
	for index := range file {
		if !reflect.DeepEqual(file[index].data, sqlite[index].data) {
			t.Errorf("%s differs\nfile:   %v\nsqlite: %v", file[index].name, file[index].data, sqlite[index].data)
		}
	}
}

// TestEqualSpaceNamesHoldSameCIDR gives two tenants a space with the same
// name, and the same CIDR in it, on each backend. Each tenant must see only
// its own pool.
func TestEqualSpaceNamesHoldSameCIDR(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{"file", "sqlite"} {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			w := &spaceWalk{t: t, url: registryURL(t, backend)}

			w.ok("tenant reserve acme", "tenant", "reserve", "acme")
			w.ok("tenant reserve globex", "tenant", "reserve", "globex")
			w.ok("space reserve acme corp", "space", "reserve", "corp", "--tenant", "acme")
			w.ok("space reserve globex corp", "space", "reserve", "corp", "--tenant", "globex")
			assertChanged(t, w.ok("subnet reserve acme", "subnet", "reserve", "10.1.0.0/16", "Boston", "--tenant", "acme", "--space", "corp"), true)
			assertChanged(t, w.ok("subnet reserve globex", "subnet", "reserve", "10.1.0.0/16", "Chicago", "--tenant", "globex", "--space", "corp"), true)

			assertOnePool(t, w, "acme", "Boston")
			assertOnePool(t, w, "globex", "Chicago")

			var defaults []subnetRow
			w.ok("subnet list default", "subnet", "list").field(t, "subnet_pools", &defaults)
			if len(defaults) != 0 {
				t.Errorf("default space = %+v, want no pools", defaults)
			}
		})
	}
}

func assertOnePool(t *testing.T, w *spaceWalk, tenant, site string) {
	t.Helper()
	listed := w.ok("subnet list "+tenant, "subnet", "list", "--tenant", tenant, "--space", "corp")
	assertScope(t, listed, tenant, "corp")
	var pools []subnetRow
	listed.field(t, "subnet_pools", &pools)
	if len(pools) != 1 || pools[0].CIDR != "10.1.0.0/16" || pools[0].Site != site {
		t.Errorf("%s pools = %+v, want 10.1.0.0/16 for %s", tenant, pools, site)
	}
}
