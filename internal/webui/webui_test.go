package webui_test

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/webui"
)

func pages() []string {
	return []string{
		"/",
		"/ui/corp/spaces",
		"/ui/corp/reservations",
		"/ui/corp/pools",
		"/ui/corp/drift",
		"/ui/corp/history",
	}
}

func everything(t *testing.T) options {
	t.Helper()
	at := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	return options{
		drift: map[string]webui.Drift{alias: {
			Configured: true,
			Report: report(&ipam.ComparisonEntry{
				Kind: "subnet_pool", State: "reserved_but_unadvertised", Key: "10.20.0.0/16",
				Expected: new("Chicago"),
			}),
			Routes:      routes("10.20.200.0/24"),
			LastRun:     succeeded(at),
			LastSuccess: at,
		}},
		history: []*ipam.RegistryEvent{{
			At: "2026-11-25T12:00:00Z", Action: "reserve", Kind: "subnet_pool", Key: "10.1.0.0/16",
			Tenant: new("acme"), Space: new("corp"), Actor: new("alice@example.com"),
			After: &ipam.RegistryEventValue{Target: "Boston", Owner: new("acme-netops")},
		}},
	}
}

func TestEveryResponseCarriesTheSecurityHeaders(t *testing.T) {
	t.Parallel()
	handler := server(t, seeded(t, twoTenants(t)), options{grant: grant{aliases: []string{alias}}})
	for _, target := range []string{"/", "/ui/lab/pools", "/no-such-page", "/static/"} {
		got := get(t, handler, target)
		header := got.header
		csp := header.Get("Content-Security-Policy")
		for _, directive := range []string{"default-src 'none'", "script-src 'none'", "style-src 'self'", "frame-ancestors 'none'"} {
			if !strings.Contains(csp, directive) {
				t.Errorf("%s (%d): CSP %q lacks %q", target, got.status, csp, directive)
			}
		}
		for name, want := range map[string]string{
			"X-Content-Type-Options": "nosniff",
			"X-Frame-Options":        "DENY",
			"Cache-Control":          "no-store",
			"Referrer-Policy":        "no-referrer",
		} {
			if header.Get(name) != want {
				t.Errorf("%s (%d): %s = %q, want %q", target, got.status, name, header.Get(name), want)
			}
		}
	}
}

func TestOnlyGetAndHeadAreServed(t *testing.T) {
	t.Parallel()
	handler := server(t, seeded(t, twoTenants(t)), options{})
	wantStatus(t, fetch(t, handler, http.MethodHead, "/ui/corp/pools"), http.StatusOK)
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		got := fetch(t, handler, method, "/ui/corp/reservations")
		wantStatus(t, got, http.StatusMethodNotAllowed)
		if got.header.Get("Content-Security-Policy") == "" {
			t.Errorf("%s refusal has no CSP", method)
		}
	}
}

func TestStaticFilesButNoListing(t *testing.T) {
	t.Parallel()
	handler := server(t, seeded(t, twoTenants(t)), options{})
	for _, target := range []string{"/static/", "/static/%2e%2f", "/static/%2e"} {
		if got := get(t, handler, target); got.status != http.StatusNotFound {
			t.Errorf("%s: status %d, want %d", target, got.status, http.StatusNotFound)
		}
	}
	css := get(t, handler, "/static/style.css")
	wantStatus(t, css, http.StatusOK)
	if !strings.HasPrefix(css.header.Get("Content-Type"), "text/css") {
		t.Errorf("stylesheet served as %q", css.header.Get("Content-Type"))
	}
}

func TestALinkFromAnotherSiteOpens(t *testing.T) {
	t.Parallel()
	handler := server(t, seeded(t, twoTenants(t)), options{})
	got := fetch(t, handler, http.MethodGet, "/ui/corp/reservations?owner=platform-team",
		"Origin", "https://chat.example.com", "Sec-Fetch-Site", "cross-site", "Referer", "https://chat.example.com/")
	wantStatus(t, got, http.StatusOK)
	wantText(t, got.body, "10.20.0.0/16")
	wantNoText(t, got.body, "10.20.0.0/17")
}

var forbiddenMarkup = regexp.MustCompile(`(?i)<script|<style|\sstyle\s*=|\son[a-z]+\s*=|javascript:`)

func TestPagesObeyTheirOwnPolicy(t *testing.T) {
	t.Parallel()
	handler := server(t, seeded(t, twoTenants(t)), everything(t))
	for _, target := range pages() {
		got := get(t, handler, target)
		wantStatus(t, got, http.StatusOK)
		if found := forbiddenMarkup.FindString(got.body); found != "" {
			t.Errorf("%s contains %q", target, found)
		}
	}
}

func TestOpeningPagesHasNoSideEffects(t *testing.T) {
	t.Parallel()
	svc := seeded(t, twoTenants(t))
	handler := server(t, svc, everything(t))
	before := get(t, handler, "/ui/corp/reservations").body
	for _, target := range pages() {
		get(t, handler, target)
	}
	if svc.liveReads.Load() != 0 {
		t.Errorf("pages made %d live reads", svc.liveReads.Load())
	}
	if after := get(t, handler, "/ui/corp/reservations").body; after != before {
		t.Error("the registry changed while pages were served")
	}
}

func TestTheOverviewListsReadableTailnets(t *testing.T) {
	t.Parallel()
	all := get(t, server(t, seeded(t, twoTenants(t)), options{}), "/")
	wantStatus(t, all, http.StatusOK)
	wantText(t, all.body, `href="/ui/corp/spaces"`, `href="/ui/lab/spaces"`, "acme", "globex")

	handler := server(t, seeded(t, twoTenants(t)), options{grant: grant{aliases: []string{lab}}})
	one := get(t, handler, "/")
	wantText(t, one.body, `href="/ui/lab/spaces"`)
	wantNoText(t, one.body, "/ui/corp/", "acme")
	wantStatus(t, get(t, handler, "/ui/corp/reservations"), http.StatusForbidden)
}

func TestARefusalLooksTheSameForAnAbsentAlias(t *testing.T) {
	t.Parallel()
	handler := server(t, seeded(t, twoTenants(t)), options{grant: grant{aliases: []string{lab}}})
	present := get(t, handler, "/ui/corp/pools")
	absent := get(t, handler, "/ui/nowhere/pools")
	wantStatus(t, present, http.StatusForbidden)
	if present.body != absent.body || absent.status != present.status {
		t.Error("an existing alias is refused differently from an absent one")
	}
	wantNoText(t, present.body, "10.20.0.0", "corp")
}
