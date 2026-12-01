package registry

import (
	"context"
	"errors"
	"fmt"
)

// Export returns every reservation of a registry in list order. Every map must
// validate, every tenant included, so an export is never partial. Site names are
// canonical, as an import stores them: a file may hold a spelling that a
// stricter backend would refuse.
func (l *Ledger) Export(ctx context.Context, tailnet string) (Contents, error) {
	var out Contents
	err := l.store.View(ctx, tailnet, TxOptions{Require: transferMaps()}, func(snap Snapshot) error {
		state, err := readState(snap)
		if err != nil {
			return err
		}
		// A mapping to an unreserved site ID would export a document that every
		// import refuses.
		if err = checkMappings(Allocations{SiteIDs: state.siteIDs, Tenants: state.tenants}); err != nil {
			return err
		}
		out, err = canonicalSites(state.contents())
		return err
	})
	if err != nil {
		return Contents{}, err
	}
	return out, nil
}

// canonicalSites rewrites the site names of site IDs and pools, the two kinds
// whose stored site a file does not canonicalize.
func canonicalSites(contents Contents) (Contents, error) {
	for i := range contents.SiteIDs {
		site, err := NormalizeSiteName(contents.SiteIDs[i].Site)
		if err != nil {
			return Contents{}, fmt.Errorf("site ID %s: %w", contents.SiteIDs[i].ID, storedStateError(err))
		}
		contents.SiteIDs[i].Site = site
	}
	for i := range contents.SubnetPools {
		site, err := NormalizeSiteName(contents.SubnetPools[i].Site)
		if err != nil {
			return Contents{}, fmt.Errorf("subnet CIDR %s: %w", contents.SubnetPools[i].CIDR, storedStateError(err))
		}
		contents.SubnetPools[i].Site = site
	}
	return contents, nil
}

// PlanImport decides what Import would do with source, and writes nothing. A
// missing registry plans as an empty one. A plan is advisory: the import
// decides again inside its own transaction.
func (l *Ledger) PlanImport(
	ctx context.Context, tailnet string, source Contents, merge bool,
) (ImportReport, error) {
	var plan importPlan
	err := l.store.View(ctx, tailnet, TxOptions{Require: transferMaps()}, func(snap Snapshot) error {
		state, err := readState(snap)
		if err != nil {
			return err
		}
		plan, err = planImport(state, source, merge)
		return err
	})
	if errors.Is(err, ErrNotFound) {
		plan, err = planImport(emptyImportState(), source, merge)
	}
	if err != nil {
		return ImportReport{}, err
	}
	plan.report.Planned = true
	return plan.report, nil
}

// Import applies source in one transaction: every entry, or none when the plan
// is refused, as an *ImportRefusedError. It adds and updates, and never
// deletes. A missing registry is created, unless the import is refused.
func (l *Ledger) Import(
	ctx context.Context, tailnet string, source Contents, merge bool,
) (ImportReport, error) {
	report, err := l.importInto(ctx, tailnet, source, merge, false)
	if !errors.Is(err, ErrNotFound) {
		return report, err
	}
	// Creating the registry before deciding would leave an empty one behind a
	// refusal, so a refusal of the empty registry is decided first.
	plan, err := planImport(emptyImportState(), source, merge)
	if err != nil {
		return ImportReport{}, err
	}
	if refused := plan.refusal(); refused != nil {
		return ImportReport{}, refused
	}
	return l.importInto(ctx, tailnet, source, merge, true)
}

func (l *Ledger) importInto(
	ctx context.Context, tailnet string, source Contents, merge, create bool,
) (ImportReport, error) {
	var (
		report ImportReport
		event  string
	)
	err := l.store.Update(l.after(ctx, &event), tailnet, TxOptions{
		CreateIfMissing: create,
		Require:         transferMaps(),
		Action:          ActionImport,
		Now:             l.now,
	}, func(tx Tx) error {
		state, readErr := readState(tx)
		if readErr != nil {
			return readErr
		}
		plan, planErr := planImport(state, source, merge)
		if planErr != nil {
			return planErr
		}
		if refused := plan.refusal(); refused != nil {
			return refused
		}
		for _, write := range plan.writes {
			if writeErr := write(tx); writeErr != nil {
				return fmt.Errorf("importing registry: %w", writeErr)
			}
		}
		report = plan.report
		event = "registry imported"
		if report.Changed == 0 {
			event = "registry import changed nothing"
		}
		return nil
	})
	if err = wrapCommit(err, "importing registry: %w"); err != nil {
		return ImportReport{}, err
	}
	return report, nil
}
