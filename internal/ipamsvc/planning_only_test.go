package ipamsvc_test

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"testing"

	goa "goa.design/goa/v3/pkg"

	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/devices"
	"github.com/rshade/tsipam/internal/diagnostics"
	"github.com/rshade/tsipam/internal/ipamsvc"
	"github.com/rshade/tsipam/internal/sources"
	"github.com/rshade/tsipam/internal/sources/collect"
)

const twoSourcedSpaces = `{"tenants": {
	"acme": {"addressSpaces": {"prod": {
		"sources": {"use1": {"type": "aws-vpc", "settings": {"region": "us-east-1"}}},
		"subnetPools": {"10.10.0.0/16": "east"},
	}}},
	"globex": {"addressSpaces": {"prod": {
		"sources": {"euw1": {"type": "aws-vpc", "settings": {"region": "eu-west-1"}}},
	}}},
}}`

// originRecorder records which origins a plan contacted.
type originRecorder struct {
	tailnetReads int
	sources      []string
	err          error
}

func (r *originRecorder) service(t *testing.T) *ipamsvc.Service {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "alias.ipam.hujson"), []byte(twoSourcedSpaces), 0o600); err != nil {
		t.Fatal(err)
	}
	return &ipamsvc.Service{
		Ledger: testLedger(dir),
		CollectLive: func(context.Context, string, diagnostics.Logger) (devices.Snapshot, error) {
			r.tailnetReads++
			return devices.Snapshot{}, nil
		},
		CollectSources: func(_ context.Context, declarations []collect.Declaration) ([]collect.Result, error) {
			results := make([]collect.Result, len(declarations))
			for i, declaration := range declarations {
				r.sources = append(r.sources, declaration.Tenant+"/"+declaration.Space+"/"+declaration.Name)
				results[i] = collect.Result{Declaration: declaration, Observations: []sources.Observation{
					{Prefix: netip.MustParsePrefix("10.10.0.0/16"), Resource: "vpc-0a"},
				}}
			}
			return results, r.err
		},
	}
}

func TestPlanReadsOnlyTheSelectedOrigins(t *testing.T) {
	t.Parallel()
	for name, check := range map[string]struct {
		only         []string
		liveTailnet  *string
		tailnetReads int
		sources      []string
		excluded     []string
	}{
		"every origin": {
			liveTailnet: new("live.example.com"), tailnetReads: 1,
			sources: []string{"acme/prod/use1", "globex/prod/euw1"}, excluded: []string{"udp_port"},
		},
		"one space, no tailnet": {
			only: []string{"acme/prod"}, sources: []string{"acme/prod/use1"},
			excluded: []string{"sources:globex/prod", "tailnet", "udp_port"},
		},
		"the tailnet": {
			only: []string{"tailnet"}, liveTailnet: new("live.example.com"), tailnetReads: 1,
			excluded: []string{"sources:acme/prod", "sources:globex/prod", "udp_port"},
		},
	} {
		recorder := &originRecorder{}
		report, err := recorder.service(t).Plan(t.Context(), &ipam.PlanPayload{
			Tailnet: "alias", LiveTailnet: check.liveTailnet, Only: check.only,
		})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if recorder.tailnetReads != check.tailnetReads || !slices.Equal(recorder.sources, check.sources) {
			t.Errorf("%s: read tailnet %d time(s) and sources %v; want %d and %v",
				name, recorder.tailnetReads, recorder.sources, check.tailnetReads, check.sources)
		}
		if !slices.Equal(report.Excluded, check.excluded) {
			t.Errorf("%s: excluded = %v, want %v", name, report.Excluded, check.excluded)
		}
	}
}

func TestPlanRefusesAnOnlyValueBeforeReadingAnything(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"globex/absent", "prod", "acme"} {
		recorder := &originRecorder{}
		_, err := recorder.service(t).Plan(t.Context(), &ipam.PlanPayload{Tailnet: "alias", Only: []string{value}})
		if named, ok := errors.AsType[*goa.ServiceError](err); !ok || named.Name != "invalid_input" {
			t.Errorf("only %q: error = %v, want invalid_input", value, err)
		}
		if recorder.tailnetReads != 0 || len(recorder.sources) != 0 {
			t.Errorf("only %q: an origin was read", value)
		}
	}
}

func TestPlanKeepsMissingSourceCredentialsApart(t *testing.T) {
	t.Parallel()
	for reason, want := range map[sources.Reason]string{
		sources.ReasonCredentials: "source_credentials",
		sources.ReasonDenied:      "comparison_failed",
		sources.ReasonThrottled:   "comparison_failed",
		sources.ReasonTimeout:     "comparison_failed",
		sources.ReasonFailed:      "comparison_failed",
	} {
		recorder := &originRecorder{err: &collect.Error{
			Tenant: "acme", Space: "prod", Name: "use1", Type: "aws-vpc",
			Err: sources.NewCollectionError(reason, "", errors.New("provider text")),
		}}
		payload := &ipam.PlanPayload{Tailnet: "alias", Only: []string{"acme/prod"}}
		_, err := recorder.service(t).Plan(t.Context(), payload)
		if named, ok := errors.AsType[*goa.ServiceError](err); !ok || named.Name != want {
			t.Errorf("%s: error = %v, want %s", reason, err, want)
		}
	}
}

func TestPlanKeepsATransientSourceFailureRetryable(t *testing.T) {
	t.Parallel()
	for _, check := range []struct {
		reason sources.Reason
		want   func(*goa.ServiceError) bool
	}{
		{sources.ReasonTimeout, func(e *goa.ServiceError) bool { return e.Timeout }},
		{sources.ReasonThrottled, func(e *goa.ServiceError) bool { return e.Temporary }},
	} {
		reason, want := check.reason, check.want
		recorder := &originRecorder{err: &collect.Error{
			Tenant: "acme", Space: "prod", Name: "use1", Type: "aws-vpc",
			Err: sources.NewCollectionError(reason, "", errors.New("provider text")),
		}}
		payload := &ipam.PlanPayload{Tailnet: "alias", Only: []string{"acme/prod"}}
		_, err := recorder.service(t).Plan(t.Context(), payload)
		named, ok := errors.AsType[*goa.ServiceError](err)
		if !ok || named.Name != "comparison_failed" || !want(named) {
			t.Errorf("%s: error = %+v, want a comparison_failed that keeps its retry hint", reason, named)
		}
	}
}
