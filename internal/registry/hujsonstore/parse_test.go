package hujsonstore_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/registry/hujsonstore"
)

func TestParseSourceDocumentFindsComments(t *testing.T) {
	t.Parallel()
	for name, document := range map[string]string{
		"leading":       "// snapshot\n{}\n",
		"trailing":      "{}\n// end\n",
		"before a key":  "{\n\t// sites\n\t\"siteIDs\": {\"1\": \"hq\"},\n}\n",
		"inside a map":  "{\"siteIDs\": {\n\t\"1\": \"hq\", /* main */\n}}\n",
		"before close":  "{\"siteIDs\": {\"1\": \"hq\"\n\t// last\n}}\n",
		"in a tenant":   "{\"tenants\": {\"acme\": {\"addressSpaces\": {\"corp\": {} // lab\n}}}}\n",
		"after a value": "{\"siteIDs\": {\"1\": \"hq\" /* hq */}}\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, dropped, err := hujsonstore.ParseSourceDocument([]byte(document))
			if err != nil || !dropped.Comments {
				t.Errorf("Comments = %t, %v; want a comment found", dropped.Comments, err)
			}
		})
	}
	_, dropped, err := hujsonstore.ParseSourceDocument([]byte("{\"siteIDs\": {\"1\": \"hq\",},}\n"))
	if err != nil || dropped.Comments {
		t.Errorf("trailing commas: Comments = %t, %v; want none", dropped.Comments, err)
	}
}

func TestParseSourceDocumentReportsRawKeys(t *testing.T) {
	t.Parallel()
	contents, dropped, err := hujsonstore.ParseSourceDocument([]byte(`{
		"siteIDs": {"007": "hq", "3": "Boston"},
		"subnetPools": {" 10.0.0.0/24 ": "hq"},
		"serviceAddresses": {"100.64.0.1/32": "svc:web"},
		"udpPorts": {"hq": {"041641": "router-1"}, " branch ": {"41641": "router-2"}},
		"tenants": {"acme": {"addressSpaces": {"corp": {
			"sites": {"03": "Boston"},
			"subnetPools": {" 10.1.0.0/16": "Boston"},
		}}}},
	}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []hujsonstore.RawKey{
		{Kind: registry.MapSiteIDs, Raw: "007", Canonical: "7"},
		{Kind: registry.MapSubnetPools, Raw: " 10.0.0.0/24 ", Canonical: "10.0.0.0/24"},
		{Kind: registry.MapSubnetPools, Tenant: "acme", Space: "corp", Raw: " 10.1.0.0/16", Canonical: "10.1.0.0/16"},
		{Kind: registry.MapServiceAddresses, Raw: "100.64.0.1/32", Canonical: "100.64.0.1"},
		{Kind: registry.MapUDPPorts, Raw: " branch ", Canonical: "branch"},
		{Kind: registry.MapUDPPorts, Site: "hq", Raw: "041641", Canonical: "41641"},
		{Kind: registry.MapSiteMappings, Tenant: "acme", Space: "corp", Raw: "03", Canonical: "3"},
	}
	if !reflect.DeepEqual(dropped.RawKeys, want) {
		t.Errorf("RawKeys =\n%+v\nwant\n%+v", dropped.RawKeys, want)
	}
	if got := contents.SiteIDs[0].ID; got != "3" || contents.SiteIDs[1].ID != "7" {
		t.Errorf("site IDs = %+v, want the canonical keys 3 and 7", contents.SiteIDs)
	}
	if len(dropped.UnknownKeys) != 0 || dropped.Comments {
		t.Errorf("dropped = %+v, want only raw keys", dropped)
	}
}

func TestParseSourceDocumentUnknownKeys(t *testing.T) {
	t.Parallel()
	contents, dropped, err := hujsonstore.ParseSourceDocument([]byte(`{
		"vlanPools": {"10": "hq"},
		"siteIDs": {"1": "hq"},
		"tenants": {"acme": {}},
		"zones": [],
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"vlanPools", "zones"}; !reflect.DeepEqual(dropped.UnknownKeys, want) {
		t.Errorf("UnknownKeys = %v, want %v; tenants is a known key", dropped.UnknownKeys, want)
	}
	if len(contents.SiteIDs) != 1 || len(contents.Tenants) != 1 {
		t.Errorf("contents = %+v, want the known maps read", contents)
	}
}

// Every top-level map is optional; a document without any is empty.
func TestParseSourceDocumentAbsentMaps(t *testing.T) {
	t.Parallel()
	contents, dropped, err := hujsonstore.ParseSourceDocument([]byte("{}\n"))
	if err != nil || !reflect.DeepEqual(emptyAsNil(contents), registry.Contents{}) ||
		!reflect.DeepEqual(dropped, hujsonstore.Dropped{}) {
		t.Errorf("ParseSourceDocument({}) = %+v, %+v, %v; want nothing", contents, dropped, err)
	}
}

func TestParseSourceDocumentRejects(t *testing.T) {
	t.Parallel()
	for name, testCase := range map[string]struct{ document, want string }{
		"byte-order mark":  {"\xef\xbb\xbf{}", "byte-order mark"},
		"not hujson":       {`{"siteIDs": `, "decoding registry"},
		"not an object":    {`[]`, "must be a JSON object"},
		"near-miss key":    {`{"SiteIDs": {"1": "hq"}}`, `must be spelled "siteIDs"`},
		"duplicate key":    {`{"siteIDs": {"1": "hq", "01": "branch"}}`, "defined twice"},
		"invalid map":      {`{"udpPorts": []}`, "udpPorts"},
		"host bits":        {`{"subnetPools": {"10.0.0.1/24": "hq"}}`, "not canonical"},
		"invalid tenant":   {`{"tenants": {"acme": {"addressspaces": {}}}}`, "acme"},
		"near-miss tenant": {`{"Tenants": {"acme": {}}}`, `must be spelled "tenants"`},
		"source type": {
			`{"tenants": {"acme": {"addressSpaces": {"corp": {"sources": {"x": {"type": "nope"}}}}}}}`,
			`"nope" is not known`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, _, err := hujsonstore.ParseSourceDocument([]byte(testCase.document))
			if err == nil || !strings.Contains(err.Error(), testCase.want) {
				t.Errorf("error = %v, want it to mention %q", err, testCase.want)
			}
		})
	}
}

// A source the loader refuses still yields its identities, because the refusal
// is about to echo them.
func TestIdentitiesFromBytesReadsAnInvalidSource(t *testing.T) {
	t.Parallel()
	got := hujsonstore.IdentitiesFromBytes([]byte(`{
		"siteIDs": {"1": {"site": "hq-secret", "owner": "owner-secret"}},
		"subnetPools": {"10.0.0.1/24": "pool-site-secret"},
		"serviceAddresses": {"100.64.0.9": "svc:service-secret"},
		"udpPorts": {"udp-site-secret": {"41641": "device-secret"}},
		"tenants": {"tenant-secret": {"addressSpaces": {"space-secret": {
			"sources": {"source-secret": {"type": "aws-vpc", "settings": {"region": "region-secret", "resource": "vpc"}}},
		}}}},
	}`))
	want := []string{
		"hq-secret", "owner-secret", "10.0.0.1/24", "pool-site-secret", "100.64.0.9", "svc:service-secret",
		"udp-site-secret", "device-secret", "tenant-secret", "space-secret", "source-secret", "region-secret",
	}
	all := slices.Concat(got.Sites, got.Owners, got.CIDRs, got.Addresses, got.Services, got.Devices,
		got.Tenants, got.Spaces, got.Sources, got.SettingValues)
	for _, value := range want {
		if !slices.Contains(all, value) {
			t.Errorf("identities %+v lack %q", got, value)
		}
	}
	if slices.Contains(got.SettingValues, "vpc") {
		t.Errorf("setting values %v hold an enum value, which is not an identity", got.SettingValues)
	}
	if empty := hujsonstore.IdentitiesFromBytes(
		[]byte(`{"siteIDs": `),
	); !reflect.DeepEqual(
		empty,
		registry.Identities{},
	) {
		t.Errorf("identities of an unparsable document = %+v, want none", empty)
	}
}
