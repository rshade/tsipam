package ipamsvc_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	goa "goa.design/goa/v3/pkg"

	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/ipamhttp"
	"github.com/rshade/tsipam/internal/ipamsvc"
	"github.com/rshade/tsipam/internal/registry/hujsonstore"
)

const transferTailnet = "example.ts.net"

// transferRegistry holds one reservation of each kind, a named space of the
// default tenant included.
const transferRegistry = `{
	"siteIDs": {"3": {"site": "Boston", "owner": "netops"}},
	"subnetPools": {"10.0.0.0/24": "hq"},
	"serviceAddresses": {"100.64.0.9": "svc:db"},
	"udpPorts": {"hq": {"41641": "router-1"}},
	"tenants": {
		"default": {"addressSpaces": {"lab": {"subnetPools": {"10.7.0.0/16": "lab"}}}},
		"acme": {"owner": "netops", "addressSpaces": {"corp": {
			"sources": {"use1": {"type": "aws-vpc", "settings": {"region": "us-east-1"}}},
			"sites": {"3": "Boston"},
			"subnetPools": {"10.1.0.0/16": {"site": "Boston", "usage": "external"}},
		}}},
	},
}`

func transferService(t *testing.T, document string) *ipamsvc.Service {
	t.Helper()
	dir := t.TempDir()
	if document != "" {
		if err := os.WriteFile(hujsonstore.Path(dir, transferTailnet), []byte(document), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return &ipamsvc.Service{Ledger: testLedger(dir)}
}

func exportOf(t *testing.T, svc *ipamsvc.Service) *ipam.RegistryContents {
	t.Helper()
	contents, err := svc.ExportRegistry(context.Background(), &ipam.ExportRegistryPayload{Tailnet: transferTailnet})
	if err != nil {
		t.Fatalf("ExportRegistry: %v", err)
	}
	return contents
}

func importInto(
	svc *ipamsvc.Service, contents *ipam.RegistryContents, merge, plan bool,
) (*ipam.ImportReport, error) {
	return svc.ImportRegistry(context.Background(), &ipam.ImportRegistryPayload{
		Tailnet: transferTailnet, Contents: contents, Merge: merge, Plan: plan,
	})
}

// What export returns, import accepts unchanged, so the payload and result
// conversions agree on every kind.
func TestExportImportRoundTrip(t *testing.T) {
	t.Parallel()
	first := exportOf(t, transferService(t, transferRegistry))
	if got := len(first.SiteIDs) + len(first.Tenants) + len(first.AddressSpaces) + len(first.Sources) +
		len(
			first.SiteMappings,
		) + len(first.SubnetPools) + len(first.ServiceAddresses) + len(first.UDPPorts); got != 11 {
		t.Fatalf("exported %d entries, want 11: %+v", got, first)
	}
	target := transferService(t, "")
	report, err := importInto(target, first, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if report.Mode != "empty" || report.Planned || report.Changed != 11 || report.Refusal != nil {
		t.Errorf("report = %+v, want 11 entries applied into an empty registry", report)
	}
	if second := exportOf(t, target); !reflect.DeepEqual(second, first) {
		t.Errorf("second export =\n%+v\nwant\n%+v", second, first)
	}
}

func TestImportPlanWritesNothing(t *testing.T) {
	t.Parallel()
	source := exportOf(t, transferService(t, transferRegistry))
	target := transferService(t, `{"siteIDs": {"9": "nine"}}`)
	report, err := importInto(target, source, false, true)
	if err != nil {
		t.Fatalf("a refused plan is a result, not an error: %v", err)
	}
	if !report.Planned || report.Refusal == nil || *report.Refusal != "non_empty_target" {
		t.Errorf("report = %+v, want a plan refused for a non-empty target", report)
	}
	report, err = importInto(target, source, true, true)
	if err != nil || report.Refusal != nil || report.Changed != 11 {
		t.Errorf("merge plan = %+v, %v; want 11 changes and no refusal", report, err)
	}
	if got := exportOf(t, target); len(got.SiteIDs) != 1 || got.SiteIDs[0].ID != "9" {
		t.Errorf("after two plans the registry holds %+v, want only site ID 9", got.SiteIDs)
	}
}

func TestImportRefusalIsTyped(t *testing.T) {
	t.Parallel()
	target := transferService(t, `{"siteIDs": {"3": "Chicago"}}`)
	source := &ipam.RegistryContents{SiteIDs: []*ipam.SiteIDReservation{{ID: "3", Site: "Boston"}}}
	for name, merge := range map[string]bool{"non_empty_target": false, "conflict": true} {
		_, err := importInto(target, source, merge, false)
		refused, ok := errors.AsType[*ipam.ImportRefusal](err)
		if !ok || refused.GoaErrorName() != "import_refused" || refused.Refusal != name {
			t.Errorf("%s: error = %#v, want import_refused for %s", name, err, name)
			continue
		}
		// Site ID 3 conflicts whether or not the target had to be empty.
		if refused.ConflictCount != 1 {
			t.Errorf("%s: conflict_count = %d, want 1", name, refused.ConflictCount)
		}
	}
}

func TestImportInvalidEntryIsInvalidInput(t *testing.T) {
	t.Parallel()
	source := &ipam.RegistryContents{SubnetPools: []*ipam.SubnetPoolReservation{{CIDR: "10.0.0.1/24", Site: "hq"}}}
	for _, plan := range []bool{false, true} {
		_, err := importInto(transferService(t, ""), source, false, plan)
		serviceErr, ok := errors.AsType[*goa.ServiceError](err)
		if !ok || serviceErr.Name != "invalid_input" {
			t.Errorf("plan %t: error = %v, want invalid_input", plan, err)
		}
	}
}

func TestExportMissingRegistryFails(t *testing.T) {
	t.Parallel()
	svc := transferService(t, "")
	if _, err := svc.ExportRegistry(
		context.Background(),
		&ipam.ExportRegistryPayload{Tailnet: transferTailnet},
	); err == nil {
		t.Error("ExportRegistry of a missing registry succeeded")
	}
}

// goa's validation lets a null array element through, so the service refuses
// it as invalid input instead of failing on it.
func TestImportNullElementIsInvalidInput(t *testing.T) {
	t.Parallel()
	for _, field := range []string{
		"site_ids", "tenants", "address_spaces", "sources", "site_mappings", "subnet_pools",
		"service_addresses", "udp_ports",
	} {
		t.Run(field, func(t *testing.T) {
			t.Parallel()
			request := httptest.NewRequestWithContext(
				t.Context(), http.MethodPost, "/tailnet/"+transferTailnet+"/ipam/import",
				strings.NewReader(`{"contents":{"`+field+`":[null]}}`),
			)
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			ipamhttp.NewHandler(transferService(t, "")).ServeHTTP(response, request)
			if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "invalid_input") {
				t.Errorf("status = %d, body %s; want invalid_input", response.Code, response.Body)
			}
		})
	}
}
