package ipamsvc

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	goa "goa.design/goa/v3/pkg"

	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/devices"
	"github.com/rshade/tsipam/internal/planner"
	"github.com/rshade/tsipam/internal/registry"
)

// Plan compares one registry snapshot with complete live state: the tailnet and
// every declared source, or the origins only selects.
func (s *Service) Plan(ctx context.Context, payload *ipam.PlanPayload) (*ipam.ComparisonReport, error) {
	reg, err := s.Ledger.LoadForPlanning(ctx, payload.Tailnet)
	if err != nil {
		return nil, ipam.MakeComparisonFailed(err)
	}
	only, err := selection(reg, payload.Only)
	if err != nil {
		return nil, ipam.MakeInvalidInput(err)
	}
	origins := planner.Origins{Only: only}
	var liveTailnet string
	if only == nil || only.Tailnet {
		liveTailnet = stringOrEmpty(payload.LiveTailnet)
		if origins.Tailnet, err = s.collectTailnet(ctx, liveTailnet); err != nil {
			return nil, err
		}
	}
	if origins.Sources, err = s.observeSpaces(ctx, reg, only); err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, ipam.MakeComparisonFailed(err)
	}
	report, err := planner.CompareOrigins(reg, origins)
	if err != nil {
		return nil, ipam.MakeComparisonFailed(err)
	}
	result := &ipam.ComparisonReport{
		LiveTailnet: liveTailnet, DriftCount: report.DriftCount, Excluded: report.Excluded,
		Entries: make([]*ipam.ComparisonEntry, len(report.Entries)),
	}
	for index, entry := range report.Entries {
		result.Entries[index] = &ipam.ComparisonEntry{
			Kind: entry.Kind, State: entry.State, Key: entry.Key, Expected: nonEmptyPtr(entry.Expected),
			Observed: entry.Observed, Routes: entry.Routes,
			Tenant: nonEmptyPtr(entry.Tenant), Space: nonEmptyPtr(entry.Space), Mappings: viaMappings(entry.Mappings),
			Origin: nonEmptyPtr(entry.Origin),
		}
	}
	return result, nil
}

func (s *Service) collectTailnet(ctx context.Context, liveTailnet string) (devices.Snapshot, error) {
	if s.CollectLive == nil {
		return devices.Snapshot{}, ipam.MakeComparisonFailed(errors.New("live allocation collector is not configured"))
	}
	if liveTailnet == "" {
		return devices.Snapshot{}, ipam.MakeComparisonFailed(
			errors.New("live_tailnet is required to compare with the tailnet"),
		)
	}
	live, err := s.CollectLive(ctx, liveTailnet, s.Logger)
	if err != nil {
		return devices.Snapshot{}, collectionFailed(err)
	}
	return live, nil
}

// selection reads only. Each value is tailnet, a space of the default tenant by
// name, or tenant/space, and a space must declare sources. No value is nil:
// every origin.
func selection(reg registry.Allocations, only []string) (*planner.Selection, error) {
	if len(only) == 0 {
		return nil, nil //nolint:nilnil // no selection is every origin, not an error
	}
	chosen := &planner.Selection{Spaces: map[registry.SpaceRef]bool{}}
	for _, value := range only {
		if value == planner.ExcludedTailnet {
			chosen.Tailnet = true
			continue
		}
		ref := registry.SpaceRef{Tenant: registry.DefaultTenant, Name: value}
		if tenant, space, named := strings.Cut(value, "/"); named {
			ref = registry.SpaceRef{Tenant: tenant, Name: space}
		}
		if len(reg.Tenants[ref.Tenant].Spaces[ref.Name].Sources) == 0 {
			return nil, fmt.Errorf("only value %q names neither tailnet nor a space that declares sources", value)
		}
		chosen.Spaces[ref] = true
	}
	return chosen, nil
}

// observeSpaces reads the sources of every selected space that declares them,
// in one collection, so that the read limit holds across spaces. A selected
// space whose sources report nothing has an empty entry.
func (s *Service) observeSpaces(
	ctx context.Context, reg registry.Allocations, only *planner.Selection,
) (map[registry.SpaceRef][]planner.SourceObservation, error) {
	var listings []registry.SourceListing
	observed := map[registry.SpaceRef][]planner.SourceObservation{}
	for _, tenantName := range slices.Sorted(maps.Keys(reg.Tenants)) {
		spaces := reg.Tenants[tenantName].Spaces
		for _, spaceName := range slices.Sorted(maps.Keys(spaces)) {
			ref := registry.SpaceRef{Tenant: tenantName, Name: spaceName}
			declared := spaces[spaceName].Sources
			if len(declared) == 0 || (only != nil && !only.Spaces[ref]) {
				continue
			}
			observed[ref] = []planner.SourceObservation{}
			for _, name := range slices.Sorted(maps.Keys(declared)) {
				listings = append(listings, registry.SourceListing{Space: ref, Name: name, Entry: declared[name]})
			}
		}
	}
	results, err := s.collectSources(ctx, listings)
	if err != nil {
		return nil, planSourceFailure(err)
	}
	for _, result := range results {
		ref := registry.SpaceRef{Tenant: result.Tenant, Name: result.Space}
		for _, observation := range result.Observations {
			observed[ref] = append(observed[ref], planner.SourceObservation{
				Prefix: observation.Prefix, Evidence: result.Name + "/" + observation.Resource,
			})
		}
	}
	return observed, nil
}

// planSourceFailure keeps missing credentials apart; any other source failure
// is a comparison failure.
func planSourceFailure(err error) error {
	named, ok := errors.AsType[*goa.ServiceError](err)
	if ok && named.Name == "source_credentials" {
		return err
	}
	failure := ipam.MakeComparisonFailed(err)
	if ok {
		// A timeout or throttle stays retryable, as a Tailscale read's does.
		failure.Timeout, failure.Temporary = named.Timeout, named.Temporary
	}
	return failure
}

// collectionFailed is a comparison failure that keeps what a caller needs to
// decide on a retry. The Go type does not cross the transport; these fields do.
func collectionFailed(err error) error {
	failure := ipam.MakeComparisonFailed(err)
	if collection, ok := errors.AsType[*devices.CollectionError](err); ok {
		failure.Timeout = collection.Timeout
		failure.Temporary = collection.Temporary
	}
	return failure
}
