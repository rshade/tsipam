package hujsonstore_test

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/registry/hujsonstore"
)

//nolint:gochecknoglobals // a test flag is package state by design
var updateRendered = flag.Bool("update", false, "update rendered registry goldens")

//nolint:gochecknoglobals // immutable fixtures
var (
	renderOwner = registry.ReservationMetadata{
		Owner: "netops", Description: "core", Ticket: "NET-1", ReservedAt: "2026-01-02T03:04:05Z",
	}
	renderCorp = registry.SpaceRef{Tenant: "acme", Name: "corp"}
)

func renderCases() map[string]registry.Contents {
	return map[string]registry.Contents{
		"empty": {},
		"bare-and-metadata": {
			SiteIDs: []registry.SiteIDEntry{
				{ID: "1", Site: "hq"}, {ID: "2", Site: "branch", ReservationMetadata: renderOwner},
			},
			ServiceAddresses: []registry.ServiceAddressEntry{
				{Address: "100.64.0.9", Service: "svc:db"},
				{Address: "100.64.0.10", Service: "svc:web", ReservationMetadata: renderOwner},
			},
		},
		"pools": {SubnetPools: []registry.SubnetPoolEntry{
			{CIDR: "10.0.0.0/24", Site: "hq"},
			{CIDR: "10.9.0.0/16", Site: "plant", Usage: registry.UsageExternal},
			{CIDR: "10.10.0.0/16", Site: "lab", Usage: registry.UsageExternal, ReservationMetadata: renderOwner},
			{CIDR: "2001:db8::/48", Site: "hq"},
		}},
		"udp-ports": {UDPPorts: []registry.UDPPortEntry{
			{Site: "branch", Port: "41641", Device: "router-3"},
			{Site: "hq", Port: "5000", Device: "router-2"},
			{Site: "hq", Port: "41641", Device: "router-1"},
		}},
		"tenant": {
			SiteIDs: []registry.SiteIDEntry{{ID: "3", Site: "Boston"}},
			Tenants: []registry.TenantRecord{{Name: "acme", ReservationMetadata: renderOwner}, {Name: "globex"}},
			Spaces: []registry.SpaceRecord{
				{Space: registry.SpaceRef{Tenant: registry.DefaultTenant, Name: "lab"}},
				{Space: renderCorp, ReservationMetadata: renderOwner},
				{Space: registry.SpaceRef{Tenant: "globex", Name: "corp"}},
			},
			Sources: []registry.SourceListing{
				{Space: renderCorp, Name: "use1", Entry: registry.SourceEntry{
					Type: "aws-vpc", Settings: map[string]string{"region": "us-east-1"},
				}},
				{Space: renderCorp, Name: "usw2", Entry: registry.SourceEntry{
					Type: "aws-vpc", Settings: map[string]string{"region": "us-west-2", "resource": "subnet"},
				}},
			},
			SiteMappings: []registry.SiteMappingRecord{{Space: renderCorp, SiteID: "3", Site: "Boston"}},
			SubnetPools: []registry.SubnetPoolEntry{
				{Space: renderCorp, CIDR: "10.1.0.0/16", Site: "Boston"},
				{Space: renderCorp, CIDR: "10.50.0.0/16", Site: "plant", Usage: registry.UsageExternal},
				{Space: registry.SpaceRef{Tenant: "globex", Name: "corp"}, CIDR: "10.1.0.0/16", Site: "Chicago"},
			},
		},
	}
}

func TestRenderDocumentGoldens(t *testing.T) {
	t.Parallel()
	for name, contents := range renderCases() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rendered, err := hujsonstore.RenderDocument(contents)
			if err != nil {
				t.Fatal(err)
			}
			golden := filepath.Join("testdata", "render", name+".hujson")
			if *updateRendered {
				if err = os.WriteFile(golden, rendered, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(rendered, want) {
				t.Errorf("rendered =\n%s\nwant\n%s", rendered, want)
			}
			wantLoadsAs(t, rendered, contents)
			wantImportWrites(t, contents, rendered)
		})
	}
}

// wantLoadsAs checks that the registry loader accepts a rendered document and
// reads back the contents it was rendered from.
func wantLoadsAs(t *testing.T, rendered []byte, want registry.Contents) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, registryTailnet+".ipam.hujson")
	if err := os.WriteFile(path, rendered, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := registry.NewLedger(hujsonstore.New(dir, nil), nil).Export(regCtx(), registryTailnet)
	if err != nil {
		t.Fatalf("loading the rendered document: %v", err)
	}
	if !reflect.DeepEqual(emptyAsNil(got), emptyAsNil(want)) {
		t.Errorf("loaded =\n%+v\nwant\n%+v", got, want)
	}
}

// wantImportWrites checks that an import into an empty file registry writes the
// rendered bytes.
func wantImportWrites(t *testing.T, contents registry.Contents, rendered []byte) {
	t.Helper()
	dir := t.TempDir()
	if _, err := registry.NewLedger(hujsonstore.New(dir, nil), nil).Import(
		regCtx(), registryTailnet, contents, false,
	); err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(filepath.Join(dir, registryTailnet+".ipam.hujson"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(written, rendered) {
		t.Errorf("an import wrote\n%s\nwant the rendered\n%s", written, rendered)
	}
}

func emptyAsNil(contents registry.Contents) registry.Contents {
	for _, field := range reflect.ValueOf(&contents).Elem().Fields() {
		if field.Len() == 0 {
			field.SetZero()
		}
	}
	return contents
}

// Contents that no registry could hold fail the render instead of producing a
// document, in every map.
func TestRenderDocumentRefusesInvalidContents(t *testing.T) {
	t.Parallel()
	for name, contents := range map[string]registry.Contents{
		"site ID": {SiteIDs: []registry.SiteIDEntry{{ID: "bogus", Site: "hq"}}},
		"pool":    {SubnetPools: []registry.SubnetPoolEntry{{CIDR: "10.0.0.1/24", Site: "hq"}}},
		"address": {ServiceAddresses: []registry.ServiceAddressEntry{{Address: "100.64.0.0/24", Service: "svc:web"}}},
		"port":    {UDPPorts: []registry.UDPPortEntry{{Site: "hq", Port: "70000", Device: "router-1"}}},
		"source": {
			Tenants: []registry.TenantRecord{{Name: "acme"}},
			Spaces:  []registry.SpaceRecord{{Space: renderCorp}},
			Sources: []registry.SourceListing{
				{Space: renderCorp, Name: "use1", Entry: registry.SourceEntry{Type: "aws-vpc"}},
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rendered, err := hujsonstore.RenderDocument(contents)
			if err == nil || rendered != nil {
				t.Errorf("RenderDocument = %q, %v; want an error and no document", rendered, err)
			}
		})
	}
}

// A routed pool is stored without a usage, so naming the usage renders the
// same document as leaving it out.
func TestRenderDocumentOmitsRoutedUsage(t *testing.T) {
	t.Parallel()
	render := func(usage string) []byte {
		t.Helper()
		rendered, err := hujsonstore.RenderDocument(registry.Contents{
			SubnetPools: []registry.SubnetPoolEntry{{CIDR: "10.0.0.0/24", Site: "hq", Usage: usage}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return rendered
	}
	if routed, omitted := render(registry.UsageRouted), render(""); !bytes.Equal(routed, omitted) {
		t.Errorf("routed =\n%s\nwant\n%s", routed, omitted)
	}
}
