package ipamsvc_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/devices"
	"github.com/rshade/tsipam/internal/diagnostics"
	"github.com/rshade/tsipam/internal/ipamsvc"
)

func TestPlanUsesOneRegistrySnapshot(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "alias.ipam.hujson")
	if err := os.WriteFile(path, []byte(`{"siteIDs":{"1":"branch"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	svc := &ipamsvc.Service{Ledger: testLedger(dir), CollectLive: func(
		_ context.Context, tailnet string, _ diagnostics.Logger,
	) (devices.Snapshot, error) {
		calls++
		if tailnet != "live.example.com" {
			t.Errorf("live source = %q, want environment tailnet", tailnet)
		}
		// A concurrent reservation update cannot change an in-flight snapshot.
		if err := os.WriteFile(path, []byte(`{"siteIDs":{"2":"new"}}`), 0o600); err != nil {
			return devices.Snapshot{}, err
		}
		return devices.Snapshot{}, nil
	}}
	got, err := svc.Plan(t.Context(), &ipam.PlanPayload{Tailnet: "alias", LiveTailnet: new("live.example.com")})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || len(got.Entries) != 1 || got.Entries[0].Key != "1" {
		t.Fatalf("calls = %d, report = %#v; want original registry snapshot", calls, got)
	}
}

func TestPlanReportsSpaceIdentities(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "alias.ipam.hujson")
	content := `{"siteIDs":{"2":"branch"},"tenants":{"acme":{"addressSpaces":{"corp":{` +
		`"sites":{"2":"Boston"},"subnetPools":{"10.1.0.0/16":"Boston"}}}}}}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	svc := &ipamsvc.Service{Ledger: testLedger(dir), CollectLive: func(
		context.Context, string, diagnostics.Logger,
	) (devices.Snapshot, error) {
		return devices.Snapshot{}, nil
	}}
	got, err := svc.Plan(t.Context(), &ipam.PlanPayload{Tailnet: "alias", LiveTailnet: new("live.example.com")})
	if err != nil {
		t.Fatal(err)
	}
	var named *ipam.ComparisonEntry
	for _, entry := range got.Entries {
		if entry.Space != nil {
			named = entry
		}
	}
	if named == nil || named.Tenant == nil || *named.Tenant != "acme" || *named.Space != "corp" ||
		named.State != "reserved_but_unadvertised" {
		t.Fatalf("named entry = %#v; want acme/corp reserved_but_unadvertised", named)
	}
	for _, entry := range got.Entries {
		if entry.Space == nil && (entry.Tenant != nil || entry.Mappings != nil) {
			t.Errorf("default-space entry carries space identity: %#v", entry)
		}
	}
}
