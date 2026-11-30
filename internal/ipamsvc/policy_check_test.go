package ipamsvc_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/ipamsvc"
)

func TestCheckPolicyService(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "alias.ipam.hujson")
	if err := os.WriteFile(
		path,
		[]byte(`{"subnetPools":{"192.0.2.0/24":"office"},"siteIDs":false}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	svc := &ipamsvc.Service{Ledger: testLedger(dir)}
	payload := &ipam.CheckPolicyPayload{Tailnet: "alias", Policy: `{"ipsets":{"ipset:a":["192.0.2.0/25"]}}`}
	report, err := svc.CheckPolicy(t.Context(), payload)
	if err != nil {
		t.Fatal(err)
	}
	if report.DriftCount != 0 || len(report.Authored) != 1 || len(report.Reserved) != 1 ||
		report.Authored[0].Pools[0] != "192.0.2.0/24" || report.Reserved[0].IPSets[0] != "ipset:a" {
		t.Fatalf("wrong result: %+v", report)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if result, canceledErr := svc.CheckPolicy(ctx, payload); canceledErr == nil || result != nil {
		t.Fatalf("canceled check = %+v, %v", result, canceledErr)
	}
	payload.Policy = `{"ipsets":{"ipset:a":["autogroup:internet"]}}`
	if result, invalidErr := svc.CheckPolicy(t.Context(), payload); invalidErr == nil || result != nil {
		t.Fatalf("incomplete check = %+v, %v", result, invalidErr)
	}
}

func TestCheckPolicyReportsSpaceIdentities(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	content := `{"tenants":{"acme":{"addressSpaces":{"corp":{` +
		`"sites":{"2":"Boston"},"subnetPools":{"10.1.0.0/16":"Boston"}}}}},"siteIDs":{"2":"branch"}}`
	if err := os.WriteFile(filepath.Join(dir, "alias.ipam.hujson"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	svc := &ipamsvc.Service{Ledger: testLedger(dir)}
	payload := &ipam.CheckPolicyPayload{Tailnet: "alias", Policy: `{"ipsets":{"ipset:corp":["10.1.0.0/24"]}}`}
	report, err := svc.CheckPolicy(t.Context(), payload)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Authored) != 1 || report.Authored[0].Tenant != nil || report.Authored[0].Space != nil {
		t.Fatalf("authored row = %+v; want the default space", report.Authored)
	}
	if len(report.Reserved) != 1 || report.Reserved[0].Tenant == nil || *report.Reserved[0].Tenant != "acme" ||
		*report.Reserved[0].Space != "corp" {
		t.Fatalf("reserved row = %+v; want acme/corp", report.Reserved)
	}
}
