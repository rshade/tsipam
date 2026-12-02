package registry_test

import (
	"testing"

	"github.com/rshade/tsipam/internal/registry"
)

func TestFingerprintsTellEntriesApart(t *testing.T) {
	t.Parallel()
	meta := registry.ReservationMetadata{
		Owner:       "alice",
		Description: "lab",
		Ticket:      "T-1",
		ReservedAt:  "2026-03-01T12:00:00Z",
	}
	corp := registry.SpaceRef{Tenant: "acme", Name: "corp"}
	source := registry.SourceEntry{Type: "aws-vpc", Settings: map[string]string{"region": "us-east-1", "role": "r"}}
	for _, testCase := range []struct {
		kind string
		base string
		// others each differ from base in exactly one field.
		others map[string]string
	}{
		{
			"site ID", registry.SiteIDFingerprint("1", registry.Entry{Site: "hq", ReservationMetadata: meta}),
			map[string]string{
				"key":         registry.SiteIDFingerprint("2", registry.Entry{Site: "hq", ReservationMetadata: meta}),
				"site":        registry.SiteIDFingerprint("1", registry.Entry{Site: "lab", ReservationMetadata: meta}),
				"owner":       registry.SiteIDFingerprint("1", registry.Entry{Site: "hq", ReservationMetadata: bobOwned(meta)}),
				"description": registry.SiteIDFingerprint("1", registry.Entry{Site: "hq", ReservationMetadata: withDescription(meta, "x")}),
				"ticket":      registry.SiteIDFingerprint("1", registry.Entry{Site: "hq", ReservationMetadata: withTicket(meta, "T-2")}),
				"reserved at": registry.SiteIDFingerprint("1", registry.Entry{Site: "hq", ReservationMetadata: withReservedAt(meta, "2026-03-02T00:00:00Z")}),
				"no metadata": registry.SiteIDFingerprint("1", registry.Entry{Site: "hq"}),
				"other kind":  registry.ServiceAddressFingerprint("1", registry.ServiceEntry{Service: "hq", ReservationMetadata: meta}),
			},
		},
		{
			"subnet pool", registry.SubnetPoolFingerprint(corp, "10.0.0.0/24", registry.PoolEntry{Site: "hq", ReservationMetadata: meta, Usage: registry.UsageExternal}),
			map[string]string{
				"cidr":          registry.SubnetPoolFingerprint(corp, "10.0.1.0/24", registry.PoolEntry{Site: "hq", ReservationMetadata: meta, Usage: registry.UsageExternal}),
				"site":          registry.SubnetPoolFingerprint(corp, "10.0.0.0/24", registry.PoolEntry{Site: "lab", ReservationMetadata: meta, Usage: registry.UsageExternal}),
				"usage":         registry.SubnetPoolFingerprint(corp, "10.0.0.0/24", registry.PoolEntry{Site: "hq", ReservationMetadata: meta}),
				"owner":         registry.SubnetPoolFingerprint(corp, "10.0.0.0/24", registry.PoolEntry{Site: "hq", ReservationMetadata: bobOwned(meta), Usage: registry.UsageExternal}),
				"space":         registry.SubnetPoolFingerprint(registry.SpaceRef{Tenant: "acme", Name: "lab"}, "10.0.0.0/24", registry.PoolEntry{Site: "hq", ReservationMetadata: meta, Usage: registry.UsageExternal}),
				"tenant":        registry.SubnetPoolFingerprint(registry.SpaceRef{Tenant: "globex", Name: "corp"}, "10.0.0.0/24", registry.PoolEntry{Site: "hq", ReservationMetadata: meta, Usage: registry.UsageExternal}),
				"default space": registry.SubnetPoolFingerprint(registry.SpaceRef{}, "10.0.0.0/24", registry.PoolEntry{Site: "hq", ReservationMetadata: meta, Usage: registry.UsageExternal}),
			},
		},
		{
			"service address", registry.ServiceAddressFingerprint("100.100.100.8", registry.ServiceEntry{Service: "svc:a", ReservationMetadata: meta}),
			map[string]string{
				"address": registry.ServiceAddressFingerprint("100.100.100.9", registry.ServiceEntry{Service: "svc:a", ReservationMetadata: meta}),
				"service": registry.ServiceAddressFingerprint("100.100.100.8", registry.ServiceEntry{Service: "svc:b", ReservationMetadata: meta}),
				"ticket":  registry.ServiceAddressFingerprint("100.100.100.8", registry.ServiceEntry{Service: "svc:a", ReservationMetadata: withTicket(meta, "")}),
			},
		},
		{
			"UDP port", registry.UDPPortFingerprint("hq", "41641", "router1"),
			map[string]string{
				"site":   registry.UDPPortFingerprint("lab", "41641", "router1"),
				"port":   registry.UDPPortFingerprint("hq", "41642", "router1"),
				"device": registry.UDPPortFingerprint("hq", "41641", "router2"),
			},
		},
		{
			"tenant", registry.TenantFingerprint("acme", meta),
			map[string]string{
				"name":  registry.TenantFingerprint("globex", meta),
				"owner": registry.TenantFingerprint("acme", bobOwned(meta)),
				"none":  registry.TenantFingerprint("acme", registry.ReservationMetadata{}),
			},
		},
		{
			"space", registry.SpaceFingerprint(corp, meta),
			map[string]string{
				"name":   registry.SpaceFingerprint(registry.SpaceRef{Tenant: "acme", Name: "lab"}, meta),
				"tenant": registry.SpaceFingerprint(registry.SpaceRef{Tenant: "globex", Name: "corp"}, meta),
				"owner":  registry.SpaceFingerprint(corp, bobOwned(meta)),
			},
		},
		{
			"site mapping", registry.SiteMappingFingerprint(corp, "3", "hq"),
			map[string]string{
				"id":    registry.SiteMappingFingerprint(corp, "4", "hq"),
				"site":  registry.SiteMappingFingerprint(corp, "3", "lab"),
				"space": registry.SiteMappingFingerprint(registry.SpaceRef{Tenant: "acme", Name: "lab"}, "3", "hq"),
			},
		},
		{
			"source", registry.SourceFingerprint(corp, "east", source),
			map[string]string{
				"name": registry.SourceFingerprint(corp, "west", source),
				"type": registry.SourceFingerprint(corp, "east", registry.SourceEntry{Type: "other", Settings: source.Settings}),
				"setting value": registry.SourceFingerprint(corp, "east", registry.SourceEntry{
					Type: "aws-vpc", Settings: map[string]string{"region": "us-west-2", "role": "r"},
				}),
				"setting key": registry.SourceFingerprint(corp, "east", registry.SourceEntry{
					Type: "aws-vpc", Settings: map[string]string{"zone": "us-east-1", "role": "r"},
				}),
				"fewer settings": registry.SourceFingerprint(corp, "east", registry.SourceEntry{
					Type: "aws-vpc", Settings: map[string]string{"region": "us-east-1"},
				}),
				"space": registry.SourceFingerprint(registry.SpaceRef{Tenant: "acme", Name: "lab"}, "east", source),
			},
		},
	} {
		t.Run(testCase.kind, func(t *testing.T) {
			t.Parallel()
			for name, other := range testCase.others {
				if other == testCase.base {
					t.Errorf("a different %s has the same fingerprint", name)
				}
			}
		})
	}
}

func TestEqualEntriesShareAFingerprint(t *testing.T) {
	t.Parallel()
	meta := registry.ReservationMetadata{Owner: "alice"}
	corp := registry.SpaceRef{Tenant: "acme", Name: "corp"}
	first := registry.SiteIDFingerprint("1", registry.Entry{Site: "hq", ReservationMetadata: meta})
	second := registry.SiteIDFingerprint("1", registry.Entry{Site: "hq", ReservationMetadata: meta})
	if first != second {
		t.Error("equal site IDs differ")
	}
	forward := registry.SourceEntry{Type: "aws-vpc", Settings: map[string]string{"a": "1", "b": "2", "c": "3"}}
	backward := registry.SourceEntry{Type: "aws-vpc", Settings: map[string]string{"c": "3", "b": "2", "a": "1"}}
	for range 20 {
		if registry.SourceFingerprint(corp, "east", forward) != registry.SourceFingerprint(corp, "east", backward) {
			t.Fatal("the order of settings changed the fingerprint")
		}
	}
}

func TestFingerprintsAreUnambiguous(t *testing.T) {
	t.Parallel()
	// Moving a character across a field boundary must change the digest.
	left := registry.SiteIDFingerprint(
		"1",
		registry.Entry{Site: "ab", Owner: "c"},
	)
	right := registry.SiteIDFingerprint(
		"1",
		registry.Entry{Site: "a", Owner: "bc"},
	)
	if left == right {
		t.Error("a field boundary is ambiguous")
	}
	empty := registry.SiteIDFingerprint("1", registry.Entry{Site: "hq"})
	moved := registry.SiteIDFingerprint(
		"1",
		registry.Entry{Site: "hq", Ticket: "x"},
	)
	owner := registry.SiteIDFingerprint(
		"1",
		registry.Entry{Site: "hq", Owner: "x"},
	)
	if empty == moved || moved == owner {
		t.Error("an empty field and a set one, or two different fields, are alike")
	}
}

func bobOwned(m registry.ReservationMetadata) registry.ReservationMetadata {
	m.Owner = "bob"
	return m
}

func withDescription(m registry.ReservationMetadata, v string) registry.ReservationMetadata {
	m.Description = v
	return m
}

func withTicket(m registry.ReservationMetadata, v string) registry.ReservationMetadata {
	m.Ticket = v
	return m
}

func withReservedAt(m registry.ReservationMetadata, v string) registry.ReservationMetadata {
	m.ReservedAt = v
	return m
}
