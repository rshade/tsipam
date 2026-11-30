package loopback_test

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	goa "goa.design/goa/v3/pkg"

	ipamclient "github.com/rshade/tsipam/gen/http/ipam/client"
	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/ipamhttp"
	"github.com/rshade/tsipam/internal/ipamsvc"
	"github.com/rshade/tsipam/internal/loopback"
	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/registry/hujsonstore"
	"github.com/rshade/tsipam/internal/sources"
	"github.com/rshade/tsipam/internal/sources/collect"
)

const sourcesRegistry = `{
	"tenants": {
		"acme": {"addressSpaces": {"prod": {"sources": {
			"use1": {"type": "aws-vpc", "settings": {"region": "us-east-1"}},
		}}}},
	},
}
`

// fakeSources stands in for the plugin catalog: it counts reads and answers
// with fixed observations or a fixed failure.
type fakeSources struct {
	reads atomic.Int32
	err   error
}

func (f *fakeSources) collect(_ context.Context, declarations []collect.Declaration) ([]collect.Result, error) {
	f.reads.Add(1)
	if f.err != nil {
		return nil, f.err
	}
	results := make([]collect.Result, len(declarations))
	for i, declaration := range declarations {
		results[i] = collect.Result{Declaration: declaration, Observations: []sources.Observation{
			{Prefix: netip.MustParsePrefix("10.60.4.0/24"), Resource: "vpc-0b"},
			{Prefix: netip.MustParsePrefix("10.60.0.0/24"), Resource: "vpc-0a"},
		}}
	}
	return results, nil
}

// runSources runs call against a fresh registry and returns its result, the
// registry text afterwards, and its error.
func runSources(
	t *testing.T, fake *fakeSources, call func(context.Context, *ipamclient.Client) (any, error),
) (any, string, error) {
	t.Helper()
	dir := t.TempDir()
	path := hujsonstore.Path(dir, spacesTailnet)
	if err := os.WriteFile(path, []byte(sourcesRegistry), 0o600); err != nil {
		t.Fatal(err)
	}
	svc := &ipamsvc.Service{
		Ledger: registry.NewLedger(hujsonstore.New(dir, nil), nil), CollectSources: fake.collect,
	}
	var got any
	run := func(ctx context.Context, client *ipamclient.Client) error {
		var callErr error
		got, callErr = call(ctx, client)
		return callErr
	}
	err := loopback.Run(t.Context(), ipamhttp.NewHandler(svc), nil, run)
	after, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	return got, string(after), err
}

func errorName(err error) string {
	if named, ok := errors.AsType[*goa.ServiceError](err); ok {
		return named.Name
	}
	return ""
}

func TestSourceMethodsOverTheLoopback(t *testing.T) {
	t.Parallel()
	acme := new("acme")
	east := map[string]string{"region": "us-east-1"}
	for _, tc := range []struct {
		name      string
		run       func(context.Context, *ipamclient.Client) (any, error)
		want      any
		wantError string
		changes   bool
	}{
		{
			name: "list",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ListSources()(ctx, &ipam.ListSourcesPayload{Tailnet: spacesTailnet})
			},
			want: []*ipam.SourceRecord{{Tenant: acme, Space: "prod", Name: "use1", Type: "aws-vpc", Settings: east}},
		},
		{
			name: "add",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.AddSource()(ctx, &ipam.AddSourcePayload{
					Tailnet: spacesTailnet, Tenant: acme, Space: "prod", Name: "usw2", Type: "aws-vpc",
					Settings: map[string]string{"region": "us-west-2", "resource": "subnet"},
				})
			},
			want: &ipam.AddSourceResult{Changed: true, Source: &ipam.SourceRecord{
				Tenant: acme, Space: "prod", Name: "usw2", Type: "aws-vpc",
				Settings: map[string]string{"region": "us-west-2", "resource": "subnet"},
			}},
			changes: true,
		},
		{
			name: "exact repeat",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.AddSource()(ctx, &ipam.AddSourcePayload{
					Tailnet: spacesTailnet, Tenant: acme, Space: "prod", Name: "use1", Type: "aws-vpc", Settings: east,
				})
			},
			want: &ipam.AddSourceResult{Source: &ipam.SourceRecord{
				Tenant: acme, Space: "prod", Name: "use1", Type: "aws-vpc", Settings: east,
			}},
		},
		{
			name: "another region under the same name",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.AddSource()(ctx, &ipam.AddSourcePayload{
					Tailnet: spacesTailnet, Tenant: acme, Space: "prod", Name: "use1", Type: "aws-vpc",
					Settings: map[string]string{"region": "us-west-2"},
				})
			},
			wantError: "collision",
		},
		{
			name: "the tailnet space",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.AddSource()(ctx, &ipam.AddSourcePayload{
					Tailnet: spacesTailnet, Space: "tailnet", Name: "use1", Type: "aws-vpc", Settings: east,
				})
			},
			wantError: "invalid_input",
		},
		{
			name: "remove",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.RemoveSource()(ctx, &ipam.RemoveSourcePayload{
					Tailnet: spacesTailnet, Tenant: acme, Space: "prod", Name: "use1",
				})
			},
			want:    &ipam.RemoveSourceResult{Tenant: acme, Space: "prod", Name: "use1", Changed: true},
			changes: true,
		},
		{
			name: "observations",
			run: func(ctx context.Context, c *ipamclient.Client) (any, error) {
				return c.ListSpaceObservations()(ctx, &ipam.ListSpaceObservationsPayload{
					Tailnet: spacesTailnet, Tenant: acme, Space: "prod",
				})
			},
			want: []*ipam.SpaceObservation{
				{Source: "use1", Prefix: "10.60.0.0/24", Resource: "vpc-0a"},
				{Source: "use1", Prefix: "10.60.4.0/24", Resource: "vpc-0b"},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, after, err := runSources(t, &fakeSources{}, tc.run)
			switch {
			case tc.wantError != "":
				if name := errorName(err); name != tc.wantError {
					t.Fatalf("error = %v (%q), want %q", err, name, tc.wantError)
				}
			case err != nil:
				t.Fatal(err)
			case !reflect.DeepEqual(got, tc.want):
				t.Errorf("result = %#v, want %#v", got, tc.want)
			}
			if changed := after != sourcesRegistry; changed != tc.changes {
				t.Errorf("registry changed = %v, want %v:\n%s", changed, tc.changes, after)
			}
		})
	}
}

func TestAddingABadSettingContactsNothingAndEchoesNoValue(t *testing.T) {
	t.Parallel()
	const secret = "SECRET-KEY-VALUE"
	fake := &fakeSources{}
	_, after, err := runSources(t, fake, func(ctx context.Context, c *ipamclient.Client) (any, error) {
		return c.AddSource()(ctx, &ipam.AddSourcePayload{
			Tailnet: spacesTailnet, Tenant: new("acme"), Space: "prod", Name: "use2", Type: "aws-vpc",
			Settings: map[string]string{"region": "us-east-1", "secret_access_key": secret},
		})
	})
	if errorName(err) != "invalid_input" {
		t.Fatalf("error = %v, want invalid_input", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("error %q echoes a setting value", err)
	}
	if fake.reads.Load() != 0 {
		t.Errorf("a declaration read %d sources", fake.reads.Load())
	}
	if after != sourcesRegistry {
		t.Errorf("a refused declaration changed the registry:\n%s", after)
	}
}

func TestObservationFailuresAreTold(t *testing.T) {
	t.Parallel()
	for reason, want := range map[sources.Reason]string{
		sources.ReasonCredentials: "source_credentials",
		sources.ReasonDenied:      "source_failed",
		sources.ReasonTimeout:     "source_failed",
		sources.ReasonThrottled:   "source_failed",
		sources.ReasonFailed:      "source_failed",
	} {
		fake := &fakeSources{err: &collect.Error{
			Tenant: "acme", Space: "prod", Name: "use1", Type: "aws-vpc",
			Err: sources.NewCollectionError(reason, "DescribeVpcs", errors.New("provider text")),
		}}
		_, _, err := runSources(t, fake, func(ctx context.Context, c *ipamclient.Client) (any, error) {
			return c.ListSpaceObservations()(ctx, &ipam.ListSpaceObservationsPayload{
				Tailnet: spacesTailnet, Tenant: new("acme"), Space: "prod",
			})
		})
		if errorName(err) != want {
			t.Errorf("%s: error = %v, want %s", reason, err, want)
		}
		if err != nil && (!strings.Contains(err.Error(), "use1") || strings.Contains(err.Error(), "provider text")) {
			t.Errorf("%s: error %q should name the source and hold no provider text", reason, err)
		}
	}
}
