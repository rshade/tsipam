package registry

import (
	"errors"
	"reflect"
	"testing"
)

const (
	planAcme    = "acme"
	planGlobex  = "globex"
	planCorp    = "corp"
	planBoston  = "Boston"
	planChicago = "Chicago"
	planHQ      = "hq"
	planCIDR    = "10.1.0.0/16"
	planNested  = "10.1.2.0/24"
	planSource  = "use1"
	planVPC     = "aws-vpc"
	planRegion  = "region"
	planEast    = "us-east-1"
	planOwner   = "netops"
)

//nolint:gochecknoglobals // immutable fixtures
var (
	planAcmeCorp   = SpaceRef{Tenant: planAcme, Name: planCorp}
	planGlobexCorp = SpaceRef{Tenant: planGlobex, Name: planCorp}
)

type planRow struct {
	kind   MapKind
	key    string
	action ImportAction
}

func planSourceEntry(region string) SourceListing {
	return SourceListing{
		Space: planAcmeCorp, Name: planSource,
		Entry: SourceEntry{Type: planVPC, Settings: map[string]string{planRegion: region}},
	}
}

// planTarget holds site ID 3 for Boston, mapped in acme's corp space, which
// also holds a pool and a source; globex holds an empty corp space.
func planTarget() importState {
	state := emptyImportState()
	state.siteIDs["3"] = Entry{Site: planBoston}
	state.pools["10.0.0.0/24"] = PoolEntry{Site: planHQ}
	state.services["100.64.0.10"] = ServiceEntry{Service: "svc:web"}
	state.ports[planHQ] = map[string]string{"41641": "router-1"}
	acmeCorp := cloneSpace(SpaceEntry{})
	acmeCorp.Sites["3"] = planBoston
	acmeCorp.Pools[planCIDR] = PoolEntry{Site: planBoston, Usage: UsageExternal}
	acmeCorp.Sources[planSource] = planSourceEntry(planEast).Entry
	state.tenants[planAcme] = TenantEntry{Spaces: map[string]SpaceEntry{planCorp: acmeCorp}}
	state.tenants[planGlobex] = TenantEntry{Spaces: map[string]SpaceEntry{planCorp: cloneSpace(SpaceEntry{})}}
	return state
}

//nolint:maintidx // one table covers every action of every kind
func TestPlanImport(t *testing.T) {
	t.Parallel()
	owner := ReservationMetadata{Owner: planOwner}
	for _, testCase := range []struct {
		name    string
		target  func() importState
		source  Contents
		merge   bool
		want    []planRow
		refusal ImportRefusal
	}{
		{
			name:   "site IDs",
			target: planTarget,
			merge:  true,
			source: Contents{SiteIDs: []SiteIDEntry{
				{ID: "3", Site: planBoston}, {ID: "3", Site: planBoston, ReservationMetadata: owner},
				{ID: "4", Site: planChicago}, {ID: "3", Site: planChicago},
			}},
			want: []planRow{
				{MapSiteIDs, "3", ImportUnchanged}, {MapSiteIDs, "3", ImportUpdate},
				{MapSiteIDs, "4", ImportAdd}, {MapSiteIDs, "3", ImportConflict},
			},
			refusal: RefusalConflict,
		},
		{
			name:   "tenants",
			target: planTarget,
			merge:  true,
			source: Contents{Tenants: []TenantRecord{
				{Name: planAcme}, {Name: planAcme, ReservationMetadata: owner}, {Name: "initech"}, {Name: "Acme"},
			}},
			want: []planRow{
				{MapTenants, planAcme, ImportUnchanged}, {MapTenants, planAcme, ImportUpdate},
				{MapTenants, "initech", ImportAdd}, {MapTenants, "Acme", ImportConflict},
			},
			refusal: RefusalConflict,
		},
		{
			name:   "spaces",
			target: planTarget,
			merge:  true,
			source: Contents{Spaces: []SpaceRecord{
				{Space: planAcmeCorp}, {Space: planAcmeCorp, ReservationMetadata: owner},
				{Space: SpaceRef{Tenant: planAcme, Name: "lab"}}, {Space: SpaceRef{Tenant: planAcme, Name: "Corp"}},
				{Space: SpaceRef{Tenant: "nobody", Name: planCorp}},
			}},
			want: []planRow{
				{MapAddressSpaces, planCorp, ImportUnchanged}, {MapAddressSpaces, planCorp, ImportUpdate},
				{MapAddressSpaces, "lab", ImportAdd}, {MapAddressSpaces, "Corp", ImportConflict},
				{MapAddressSpaces, planCorp, ImportConflict},
			},
			refusal: RefusalConflict,
		},
		{
			name:   "sources are never updated",
			target: planTarget,
			merge:  true,
			source: Contents{Sources: []SourceListing{
				planSourceEntry(planEast), planSourceEntry("us-west-2"),
				{Space: planAcmeCorp, Name: "USE1", Entry: planSourceEntry(planEast).Entry},
				{Space: planGlobexCorp, Name: planSource, Entry: planSourceEntry(planEast).Entry},
			}},
			want: []planRow{
				{MapSources, planSource, ImportUnchanged}, {MapSources, planSource, ImportConflict},
				{MapSources, "USE1", ImportConflict}, {MapSources, planSource, ImportAdd},
			},
			refusal: RefusalConflict,
		},
		{
			name:   "a source with another type is a conflict",
			target: planTarget,
			merge:  true,
			source: Contents{Sources: []SourceListing{{
				Space: planAcmeCorp, Name: planSource,
				Entry: SourceEntry{Type: planVPC, Settings: map[string]string{planRegion: planEast, "profile": "x"}},
			}}},
			want:    []planRow{{MapSources, planSource, ImportConflict}},
			refusal: RefusalConflict,
		},
		{
			name:   "site mappings",
			target: planTarget,
			merge:  true,
			source: Contents{
				SiteIDs: []SiteIDEntry{{ID: "4", Site: planChicago}},
				SiteMappings: []SiteMappingRecord{
					{Space: planAcmeCorp, SiteID: "3", Site: planBoston},
					{Space: planGlobexCorp, SiteID: "3", Site: planBoston},
					{Space: planAcmeCorp, SiteID: "3", Site: planChicago},
					{Space: planGlobexCorp, SiteID: "4", Site: planChicago},
					{Space: planAcmeCorp, SiteID: "4", Site: planChicago},
					{Space: planAcmeCorp, SiteID: "5", Site: planChicago},
				},
			},
			want: []planRow{
				{MapSiteIDs, "4", ImportAdd},
				{MapSiteMappings, "3", ImportUnchanged}, {MapSiteMappings, "3", ImportConflict},
				{MapSiteMappings, "3", ImportConflict}, {MapSiteMappings, "4", ImportAdd},
				{MapSiteMappings, "4", ImportConflict}, {MapSiteMappings, "5", ImportConflict},
			},
			refusal: RefusalConflict,
		},
		{
			name:   "subnet pools",
			target: planTarget,
			merge:  true,
			source: Contents{SubnetPools: []SubnetPoolEntry{
				{Space: planAcmeCorp, CIDR: planCIDR, Site: planBoston},
				{Space: planAcmeCorp, CIDR: planCIDR, Site: planBoston, Usage: UsageRouted},
				{Space: planGlobexCorp, CIDR: planCIDR, Site: planChicago},
				{Space: planAcmeCorp, CIDR: planNested, Site: planChicago},
				{Space: planAcmeCorp, CIDR: planNested, Site: planBoston},
			}},
			want: []planRow{
				{MapSubnetPools, planCIDR, ImportUnchanged}, {MapSubnetPools, planCIDR, ImportUpdate},
				{MapSubnetPools, planCIDR, ImportAdd}, {MapSubnetPools, planNested, ImportConflict},
				{MapSubnetPools, planNested, ImportAdd},
			},
			refusal: RefusalConflict,
		},
		{
			name:   "service addresses and UDP ports",
			target: planTarget,
			merge:  true,
			source: Contents{
				ServiceAddresses: []ServiceAddressEntry{
					{Address: "100.64.0.10", Service: "web"}, {Address: "100.64.0.10", Service: "db"},
					{Address: "100.64.0.10", Service: "web", ReservationMetadata: owner},
					{Address: "100.64.0.11", Service: "db"},
				},
				UDPPorts: []UDPPortEntry{
					{Site: planHQ, Port: "41641", Device: "router-1"}, {Site: planHQ, Port: "41641", Device: "router-2"},
					{Site: planHQ, Port: "41642", Device: "router-2"},
				},
			},
			want: []planRow{
				{MapServiceAddresses, "100.64.0.10", ImportUnchanged},
				{MapServiceAddresses, "100.64.0.10", ImportConflict},
				{MapServiceAddresses, "100.64.0.10", ImportUpdate}, {MapServiceAddresses, "100.64.0.11", ImportAdd},
				{MapUDPPorts, "41641", ImportUnchanged}, {MapUDPPorts, "41641", ImportConflict},
				{MapUDPPorts, "41642", ImportAdd},
			},
			refusal: RefusalConflict,
		},
		{
			name:   "containers before their contents",
			target: emptyImportState,
			source: Contents{
				SiteIDs:      []SiteIDEntry{{ID: "3", Site: planBoston}},
				Tenants:      []TenantRecord{{Name: planAcme}},
				Spaces:       []SpaceRecord{{Space: planAcmeCorp}},
				Sources:      []SourceListing{planSourceEntry(planEast)},
				SiteMappings: []SiteMappingRecord{{Space: planAcmeCorp, SiteID: "3", Site: planBoston}},
				SubnetPools:  []SubnetPoolEntry{{Space: planAcmeCorp, CIDR: planCIDR, Site: planBoston}},
			},
			want: []planRow{
				{MapSiteIDs, "3", ImportAdd}, {MapTenants, planAcme, ImportAdd},
				{MapAddressSpaces, planCorp, ImportAdd}, {MapSources, planSource, ImportAdd},
				{MapSiteMappings, "3", ImportAdd}, {MapSubnetPools, planCIDR, ImportAdd},
			},
		},
		{
			name:   "a source pool overlapping another of the source",
			target: emptyImportState,
			source: Contents{SubnetPools: []SubnetPoolEntry{
				{CIDR: planCIDR, Site: planBoston}, {CIDR: planNested, Site: planChicago},
			}},
			want:    []planRow{{MapSubnetPools, planCIDR, ImportAdd}, {MapSubnetPools, planNested, ImportConflict}},
			refusal: RefusalConflict,
		},
		{
			name:    "a tenant alone makes the target non-empty",
			target:  func() importState { s := emptyImportState(); s.tenants[planAcme] = TenantEntry{}; return s },
			source:  Contents{SiteIDs: []SiteIDEntry{{ID: "1", Site: planHQ}}},
			want:    []planRow{{MapSiteIDs, "1", ImportAdd}},
			refusal: RefusalNonEmptyTarget,
		},
		{
			name:   "the default tenant is implicit unless it carries metadata",
			target: emptyImportState,
			source: Contents{Tenants: []TenantRecord{
				{Name: DefaultTenant}, {Name: DefaultTenant, ReservationMetadata: owner},
			}},
			want: []planRow{{MapTenants, DefaultTenant, ImportAdd}},
		},
		{
			name: "an empty default tenant is empty",
			target: func() importState {
				s := emptyImportState()
				s.tenants[DefaultTenant] = TenantEntry{Spaces: map[string]SpaceEntry{}}
				return s
			},
			source: Contents{SiteIDs: []SiteIDEntry{{ID: "1", Site: planHQ}}},
			want:   []planRow{{MapSiteIDs, "1", ImportAdd}},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			plan, err := planImport(testCase.target(), testCase.source, testCase.merge)
			if err != nil {
				t.Fatal(err)
			}
			wantPlan(t, plan, testCase.want, testCase.refusal)
		})
	}
}

func wantPlan(t *testing.T, plan importPlan, want []planRow, refusal ImportRefusal) {
	t.Helper()
	got := make([]planRow, len(plan.report.Entries))
	for i, entry := range plan.report.Entries {
		got[i] = planRow{entry.Kind, entry.Key, entry.Action}
		if entry.Action == ImportConflict && entry.Reason == "" {
			t.Errorf("conflict %s %s has no reason", entry.Kind, entry.Key)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("rows =\n%v\nwant\n%v", got, want)
	}
	if plan.report.Refusal != refusal {
		t.Errorf("refusal = %q, want %q", plan.report.Refusal, refusal)
	}
	changes := 0
	for _, row := range want {
		if row.action == ImportAdd || row.action == ImportUpdate {
			changes++
		}
	}
	if plan.report.Changed != changes || len(plan.writes) != changes {
		t.Errorf("changed = %d with %d writes, want %d", plan.report.Changed, len(plan.writes), changes)
	}
}

func TestPlanImportRejectsInvalidEntries(t *testing.T) {
	t.Parallel()
	for name, source := range map[string]Contents{
		"site ID":       {SiteIDs: []SiteIDEntry{{ID: "70000", Site: planHQ}}},
		"host bits":     {SubnetPools: []SubnetPoolEntry{{CIDR: "10.0.0.1/24", Site: planHQ}}},
		"reserved-at":   {SiteIDs: []SiteIDEntry{{ID: "1", Site: planHQ, ReservedAt: "x"}}},
		"default space": {Spaces: []SpaceRecord{{Space: SpaceRef{}}}},
		"empty tenant":  {Tenants: []TenantRecord{{Name: "", Owner: "x"}}},
		"source type":   {Sources: []SourceListing{{Space: planAcmeCorp, Name: planSource, Entry: SourceEntry{Type: "nope"}}}},
		"usage":         {SubnetPools: []SubnetPoolEntry{{CIDR: planCIDR, Site: planHQ, Usage: "sideways"}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := planImport(emptyImportState(), source, false)
			if _, ok := errors.AsType[*InvalidInputError](err); !ok {
				t.Errorf("error = %v, want invalid input", err)
			}
		})
	}
}

func TestImportRefusedErrorNamesTheFirstConflict(t *testing.T) {
	t.Parallel()
	plan, err := planImport(planTarget(), Contents{SiteIDs: []SiteIDEntry{
		{ID: "3", Site: planChicago}, {ID: "4", Site: planChicago}, {ID: "4", Site: planBoston},
	}}, true)
	if err != nil {
		t.Fatal(err)
	}
	refused, ok := errors.AsType[*ImportRefusedError](plan.refusal())
	if !ok || refused.Conflicts != 2 || refused.First == nil || refused.First.Key != "3" {
		t.Fatalf("refusal = %+v, want two conflicts, first site ID 3", refused)
	}
	want := `import refused: 2 conflicting entries; first: site_id 3: ` +
		`site ID 3 is already reserved for "Boston", not "Chicago"`
	if got := refused.Error(); got != want {
		t.Errorf("message = %q\nwant %q", got, want)
	}
}
