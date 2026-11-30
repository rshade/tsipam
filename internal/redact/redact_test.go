package redact_test

import (
	"strings"
	"sync"
	"testing"

	"github.com/rshade/tsacl/pkg/policycore/sanitize"

	"github.com/rshade/tsipam/internal/redact"
)

// key is a fixed sanitize key, in the form the other tests use.
func key() string { return strings.Repeat("ab", 32) }

func newSet(t *testing.T, level sanitize.Level, keyHex string) *redact.Set {
	t.Helper()
	set, err := redact.NewSet(level, keyHex)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func redactor(t *testing.T, set *redact.Set, tailnet string) *redact.Redactor {
	t.Helper()
	out, err := set.For(tailnet)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestOffKeepsRealValues(t *testing.T) {
	t.Parallel()
	r := redactor(t, newSet(t, sanitize.Off, ""), "corp")
	if r.Active() || r.Value(redact.KindCIDR, "10.0.0.0/8") != "10.0.0.0/8" || r.Tenant("acme") != "acme" {
		t.Error("a redactor that is off changed a value")
	}
}

func TestIdentityReplacesValuesByKind(t *testing.T) {
	t.Parallel()
	r := redactor(t, newSet(t, sanitize.Identity, ""), "corp")
	site, tenant := r.Value(redact.KindSite, "acme"), r.Tenant("acme")
	if !strings.HasPrefix(site, "site-") || !strings.HasPrefix(tenant, "tenant-") {
		t.Errorf("site %q and tenant %q are not placeholders of their own kind", site, tenant)
	}
	if again := r.Value(redact.KindSite, "acme"); again != site {
		t.Errorf("one value has two placeholders: %q and %q", site, again)
	}
	if r.Value(redact.KindOwner, "") != "" {
		t.Error("an absent value became a placeholder")
	}
}

func TestTheImplicitTenantIsNotReplaced(t *testing.T) {
	t.Parallel()
	r := redactor(t, newSet(t, sanitize.Identity, ""), "corp")
	if got := r.Tenant("default"); got != "default" {
		t.Errorf("Tenant(default) = %q", got)
	}
}

func TestAKeyMakesPlaceholdersStableAcrossProcesses(t *testing.T) {
	t.Parallel()
	first := redactor(t, newSet(t, sanitize.Identity, key()), "corp").Value(redact.KindCIDR, "10.0.0.0/8")
	second := redactor(t, newSet(t, sanitize.Identity, key()), "corp").Value(redact.KindCIDR, "10.0.0.0/8")
	if first != second {
		t.Errorf("placeholders differ: %q and %q", first, second)
	}
	// The CLI uses the same scheme, so its placeholders line up with a page's.
	cli, err := sanitize.New(sanitize.Options{
		Level: sanitize.Identity, Tool: "tsipam", Tailnet: "corp", KeyHex: key(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := cli.Value(redact.KindCIDR, "10.0.0.0/8"); first != want {
		t.Errorf("placeholder %q differs from the CLI's %q", first, want)
	}
}

func TestTailnetsDoNotSharePlaceholders(t *testing.T) {
	t.Parallel()
	set := newSet(t, sanitize.Identity, key())
	left := redactor(t, set, "corp").Value(redact.KindSite, "Boston")
	right := redactor(t, set, "lab").Value(redact.KindSite, "Boston")
	if left == right {
		t.Errorf("both tailnets render %q", left)
	}
}

func TestABadKeyIsRefusedAtOnce(t *testing.T) {
	t.Parallel()
	if _, err := redact.NewSet(sanitize.Identity, "short"); err == nil {
		t.Error("NewSet accepted a malformed key")
	}
}

func TestConcurrentUse(t *testing.T) {
	t.Parallel()
	set := newSet(t, sanitize.Identity, "")
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			r, err := set.For("corp")
			if err != nil {
				t.Error(err)
				return
			}
			r.Value(redact.KindSite, "Boston")
		})
	}
	group.Wait()
}

func TestEventKinds(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ event, key, target string }{
		{"site_id", "", redact.KindSite},
		{"subnet_pool", redact.KindCIDR, redact.KindSite},
		{"service_address", redact.KindIP, redact.KindService},
		{"udp_port", "", redact.KindHostname},
		{"tenant", redact.KindTenant, ""},
		{"address_space", redact.KindSpace, ""},
		{"site_mapping", "", redact.KindSite},
	} {
		if gotKey, target := redact.EventKinds(tc.event); gotKey != tc.key || target != tc.target {
			t.Errorf("EventKinds(%s) = %q, %q, want %q, %q", tc.event, gotKey, target, tc.key, tc.target)
		}
	}
}
