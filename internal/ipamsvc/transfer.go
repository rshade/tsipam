package ipamsvc

import (
	"context"
	"errors"
	"maps"

	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/registrywire"
)

const errorImportRefused = "import_refused"

// ExportRegistry implements ipam.Service.
func (s *Service) ExportRegistry(
	ctx context.Context, p *ipam.ExportRegistryPayload,
) (*ipam.RegistryContents, error) {
	contents, err := s.Ledger.Export(ctx, p.Tailnet)
	if err != nil {
		return nil, err
	}
	return registrywire.ToWire(contents), nil
}

// ImportRegistry implements ipam.Service.
func (s *Service) ImportRegistry(ctx context.Context, p *ipam.ImportRegistryPayload) (*ipam.ImportReport, error) {
	source, err := registrywire.FromWire(p.Contents)
	if err != nil {
		return nil, err
	}
	importer := s.Ledger.Import
	if p.Plan {
		importer = s.Ledger.PlanImport
	}
	report, err := importer(ctx, p.Tailnet, source, p.Merge)
	if err != nil {
		return nil, translateImportError(err)
	}
	return reportResult(report), nil
}

func translateImportError(err error) error {
	if refused, ok := errors.AsType[*registry.ImportRefusedError](err); ok {
		return &ipam.ImportRefusal{
			Name: errorImportRefused, Message: refused.Error(),
			Refusal: string(refused.Reason), ConflictCount: refused.Conflicts,
		}
	}
	if _, ok := errors.AsType[*registry.InvalidInputError](err); ok {
		return ipam.MakeInvalidInput(err)
	}
	return err
}

func reportResult(report registry.ImportReport) *ipam.ImportReport {
	out := &ipam.ImportReport{
		Mode: string(report.Mode), Planned: report.Planned, Changed: report.Changed,
		Counts:  make([]*ipam.ImportKindCounts, len(report.Counts)),
		Entries: make([]*ipam.ImportEntry, len(report.Entries)),
		Refusal: nonEmptyPtr(string(report.Refusal)),
	}
	for i, counts := range report.Counts {
		out.Counts[i] = &ipam.ImportKindCounts{
			Kind: counts.Kind.String(), Add: counts.Add, Unchanged: counts.Unchanged,
			Update: counts.Update, Conflict: counts.Conflict,
		}
	}
	for i, entry := range report.Entries {
		out.Entries[i] = &ipam.ImportEntry{
			Kind: entry.Kind.String(), Key: entry.Key, Target: nonEmptyPtr(entry.Target),
			Site: nonEmptyPtr(entry.Site), Tenant: nonEmptyPtr(entry.Tenant), Space: nonEmptyPtr(entry.Space),
			Settings: maps.Clone(entry.Settings), Action: string(entry.Action),
			Existing: nonEmptyPtr(entry.Existing), Reason: nonEmptyPtr(entry.Reason),
		}
	}
	return out
}
