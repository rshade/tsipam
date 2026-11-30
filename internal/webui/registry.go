package webui

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"slices"

	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/addrplan"
	"github.com/rshade/tsipam/internal/diagnostics"
	"github.com/rshade/tsipam/internal/redact"
	"github.com/rshade/tsipam/internal/registry"
)

// tailnet is the registry a page shows, resolved for the request's caller.
type tailnet struct {
	real    string
	r       *redact.Redactor
	tenants []*ipam.TenantRecord
	// listErr is set when the tenants could not be listed.
	listErr error
	// whole is true when the caller may read the whole registry: drift and
	// history.
	whole bool
}

// Nav is the part of every registry page that names it and links its pages.
type Nav struct {
	Name    string
	Base    string
	Whole   bool
	Current string
}

func (t *tailnet) nav(current string) Nav {
	name := t.r.Value(redact.KindTailnet, t.real)
	return Nav{Name: name, Base: "/ui/" + url.PathEscape(name), Whole: t.whole, Current: current}
}

// resolve finds the registry whose rendered name is shown, and checks that the
// caller may read it. Every refusal, and an absent name, is the same 403.
func (s *server) resolve(ctx context.Context, shown string) (*tailnet, error) {
	names, err := s.cfg.Tailnets(ctx)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		r, rErr := s.cfg.Redact.For(name)
		if rErr != nil {
			return nil, rErr
		}
		if r.Value(redact.KindTailnet, name) == shown {
			return s.open(ctx, name, r)
		}
	}
	return nil, errNoAccess
}

func (s *server) open(ctx context.Context, name string, r *redact.Redactor) (*tailnet, error) {
	t := &tailnet{real: name, r: r}
	t.tenants, t.listErr = s.cfg.API.ListTenants(ctx, &ipam.ListTenantsPayload{Tailnet: name})
	if isForbidden(t.listErr) {
		return nil, errNoAccess
	}
	// The API has no method that only checks a whole-registry read, so this
	// asks for one event.
	_, historyErr := s.cfg.API.ListHistory(ctx, &ipam.ListHistoryPayload{Tailnet: name, Limit: 1})
	t.whole = !isForbidden(historyErr)
	return t, nil
}

func (s *server) withRegistry(page func(http.ResponseWriter, *http.Request, *tailnet)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, err := s.resolve(r.Context(), r.PathValue("tailnet"))
		switch {
		case errors.Is(err, errNoAccess):
			s.fail(w, http.StatusForbidden)
		case err != nil:
			s.readFailed(w, "registry", err)
		default:
			page(w, r, t)
		}
	}
}

// Meta is a reservation's metadata as shown.
type Meta struct {
	Owner, Description, Ticket, ReservedAt string
}

func meta(r *redact.Redactor, owner, description, ticket, reservedAt *string) Meta {
	return Meta{
		Owner: r.Value(redact.KindOwner, text(owner)), Description: text(description),
		Ticket: text(ticket), ReservedAt: text(reservedAt),
	}
}

// Mapping is a 4via6 identity as shown.
type Mapping struct {
	Label, SiteID, Site, CIDR, Route string
}

// Pool is a subnet pool as shown, with the real prefix kept for arithmetic.
type Pool struct {
	Meta

	Tenant, Space, CIDR, Site string
	External                  bool
	Mappings                  []Mapping

	prefix netip.Prefix
}

// SiteMapping is a site ID a space maps, as shown.
type SiteMapping struct {
	SiteID, Site string
	PoolCount    int
}

// Space is one address space as shown.
type Space struct {
	Meta

	Tenant, Name string
	Default      bool
	PoolCount    int
	Mappings     []SiteMapping
	Unreadable   bool
	Pools        []Pool

	sites map[string]string
}

// Tenant is one tenant as shown.
type Tenant struct {
	Meta

	Name       string
	SpaceCount int
	Spaces     []Space
	Unreadable bool
}

// Section is one tailnet-wide kind: hidden when the caller may not list it,
// unreadable when listing it failed.
type Section[T any] struct {
	Rows       []T
	Hidden     bool
	Unreadable bool
}

// SiteID is a site ID reservation as shown.
type SiteID struct {
	Meta

	ID, Site string
}

// Service is a service address reservation as shown.
type Service struct {
	Meta

	Address, Name string
}

// Port is a UDP port reservation as shown.
type Port struct {
	Site, Port, Device string
}

// View is a registry as one caller may see it, with every identity rendered.
type View struct {
	Tenants []Tenant
	// Unlisted is true when the tenant list failed, so only the default tenant
	// is shown.
	Unlisted bool
	// Named is true when the caller sees a tenant or space other than the
	// defaults, so pages show tenant and space columns.
	Named    bool
	SiteIDs  Section[SiteID]
	Services Section[Service]
	Ports    Section[Port]
}

// Spaces returns every space shown, the default first.
func (v *View) Spaces() []Space {
	var out []Space
	for _, tenant := range v.Tenants {
		out = append(out, tenant.Spaces...)
	}
	return out
}

// UnlistedTenants returns the tenants whose named address spaces could not be
// listed, so none of their pools are shown. The tailnet space of the default
// tenant is read on its own and stays shown.
func (v *View) UnlistedTenants() []string {
	var out []string
	for _, tenant := range v.Tenants {
		if tenant.Unreadable {
			out = append(out, tenant.Name)
		}
	}
	return out
}

// PoolsIncomplete reports whether a failed read left out pools of a listed
// tenant, so a pool count would read as smaller than it is.
func (v *View) PoolsIncomplete() bool {
	if len(v.UnlistedTenants()) > 0 {
		return true
	}
	return slices.ContainsFunc(v.Spaces(), func(space Space) bool { return space.Unreadable })
}

func (s *server) view(ctx context.Context, t *tailnet) *View {
	v := &View{}
	names := []string{registry.DefaultTenant}
	records := map[string]*ipam.TenantRecord{}
	if t.listErr != nil {
		diagnostics.Warn(s.cfg.Logger, "web page could not list tenants")
		v.Unlisted = true
	} else {
		names = names[:0]
		for _, record := range t.tenants {
			names = append(names, record.Name)
			records[record.Name] = record
		}
	}
	for _, name := range names {
		if tenant, ok := s.tenant(ctx, t, name, records[name]); ok {
			v.Tenants = append(v.Tenants, tenant)
			v.Named = v.Named || name != registry.DefaultTenant || len(tenant.Spaces) > 1
		}
	}
	v.SiteIDs = s.siteIDs(ctx, t)
	v.Services = s.services(ctx, t)
	v.Ports = s.ports(ctx, t)
	return v
}

// tenant reads one tenant's spaces and pools. ok is false when the caller may
// not read the tenant at all.
func (s *server) tenant(ctx context.Context, t *tailnet, name string, record *ipam.TenantRecord) (Tenant, bool) {
	r := t.r
	tenant := Tenant{Name: r.Tenant(name)}
	if record != nil {
		tenant.SpaceCount = record.SpaceCount
		tenant.Meta = meta(r, record.Owner, record.Description, record.Ticket, record.ReservedAt)
	}
	var tenantArg *string
	if name != registry.DefaultTenant {
		tenantArg = &name
	}
	if tenantArg == nil {
		space := Space{Tenant: tenant.Name, Name: registry.DefaultSpace, Default: true}
		pools, err := s.cfg.API.ListSubnetPools(ctx, &ipam.ListSubnetPoolsPayload{Tailnet: t.real})
		switch {
		case isForbidden(err):
			return Tenant{}, false
		case err != nil:
			space.Unreadable = true
		default:
			space.Pools = s.rows(r, pools)
			space.PoolCount = len(pools)
		}
		tenant.Spaces = append(tenant.Spaces, space)
	}
	records, err := s.cfg.API.ListSpaces(ctx, &ipam.ListSpacesPayload{Tailnet: t.real, Tenant: tenantArg})
	switch {
	case isForbidden(err):
		return Tenant{}, false
	case err != nil:
		tenant.Unreadable = true
		return tenant, true
	}
	for _, record := range records {
		tenant.Spaces = append(tenant.Spaces, s.space(ctx, t, tenant.Name, tenantArg, record))
	}
	return tenant, true
}

func (s *server) space(
	ctx context.Context,
	t *tailnet,
	shownTenant string,
	tenant *string,
	record *ipam.SpaceRecord,
) Space {
	r := t.r
	space := Space{
		Tenant: shownTenant, Name: r.Value(redact.KindSpace, record.Name), PoolCount: record.PoolCount,
		Meta:  meta(r, record.Owner, record.Description, record.Ticket, record.ReservedAt),
		sites: make(map[string]string, len(record.Mappings)),
	}
	for _, mapping := range record.Mappings {
		space.sites[mapping.SiteID] = mapping.Site
		space.Mappings = append(space.Mappings, SiteMapping{
			SiteID: mapping.SiteID, Site: r.Value(redact.KindSite, mapping.Site), PoolCount: mapping.PoolCount,
		})
	}
	pools, err := s.cfg.API.ListSubnetPools(ctx, &ipam.ListSubnetPoolsPayload{
		Tailnet: t.real, Tenant: tenant, Space: &record.Name,
	})
	if err != nil {
		space.Unreadable = true
		return space
	}
	space.Pools = s.rows(r, pools)
	return space
}

func (s *server) rows(r *redact.Redactor, pools []*ipam.SubnetPoolReservation) []Pool {
	out := make([]Pool, len(pools))
	for i, pool := range pools {
		prefix, _ := netip.ParsePrefix(pool.CIDR)
		out[i] = Pool{
			Tenant: r.Tenant(cmp.Or(text(pool.Tenant), registry.DefaultTenant)),
			Space:  r.Value(redact.KindSpace, text(pool.Space)),
			CIDR:   r.Value(redact.KindCIDR, pool.CIDR), Site: r.Value(redact.KindSite, pool.Site),
			External: text(pool.Usage) == registry.UsageExternal,
			Mappings: mappings(r, pool.Mappings),
			Meta:     meta(r, pool.Owner, pool.Description, pool.Ticket, pool.ReservedAt),
			prefix:   prefix,
		}
		if out[i].Space == "" {
			out[i].Space = registry.DefaultSpace
		}
	}
	return out
}

// mappings rebuilds each label from its rendered parts, as the CLI does.
func mappings(r *redact.Redactor, in []*ipam.ViaMapping) []Mapping {
	out := make([]Mapping, len(in))
	for i, mapping := range in {
		site, cidr := r.Value(redact.KindSite, mapping.Site), r.Value(redact.KindCIDR, mapping.CIDR)
		out[i] = Mapping{
			Label: addrplan.Label(mapping.SiteID, site, cidr), SiteID: mapping.SiteID, Site: site, CIDR: cidr,
			Route: r.Value(redact.KindCIDR, mapping.Route),
		}
	}
	return out
}

func section[T, R any](rows []R, err error, render func(R) T) Section[T] {
	switch {
	case isForbidden(err):
		return Section[T]{Hidden: true}
	case err != nil:
		return Section[T]{Unreadable: true}
	}
	out := Section[T]{Rows: make([]T, len(rows))}
	for i, row := range rows {
		out.Rows[i] = render(row)
	}
	return out
}

func (s *server) siteIDs(ctx context.Context, t *tailnet) Section[SiteID] {
	rows, err := s.cfg.API.ListSiteIds(ctx, &ipam.ListSiteIdsPayload{Tailnet: t.real})
	return section(rows, err, func(row *ipam.SiteIDReservation) SiteID {
		return SiteID{
			ID: row.ID, Site: t.r.Value(redact.KindSite, row.Site),
			Meta: meta(t.r, row.Owner, row.Description, row.Ticket, row.ReservedAt),
		}
	})
}

func (s *server) services(ctx context.Context, t *tailnet) Section[Service] {
	rows, err := s.cfg.API.ListServiceAddresses(ctx, &ipam.ListServiceAddressesPayload{Tailnet: t.real})
	return section(rows, err, func(row *ipam.ServiceAddressReservation) Service {
		return Service{
			Address: t.r.Value(redact.KindIP, row.Address), Name: t.r.Value(redact.KindService, row.Service),
			Meta: meta(t.r, row.Owner, row.Description, row.Ticket, row.ReservedAt),
		}
	})
}

func (s *server) ports(ctx context.Context, t *tailnet) Section[Port] {
	rows, err := s.cfg.API.ListUDPPorts(ctx, &ipam.ListUDPPortsPayload{Tailnet: t.real})
	return section(rows, err, func(row *ipam.UDPPortReservation) Port {
		return Port{
			Site: t.r.Value(redact.KindSite, row.Site), Port: row.Port,
			Device: t.r.Value(redact.KindHostname, row.Device),
		}
	})
}

// readable lists the registries the caller may read, in the order given.
func (s *server) readable(ctx context.Context) ([]*tailnet, error) {
	names, err := s.cfg.Tailnets(ctx)
	if err != nil {
		return nil, err
	}
	names = slices.Clone(names)
	slices.Sort(names)
	var out []*tailnet
	for _, name := range names {
		r, rErr := s.cfg.Redact.For(name)
		if rErr != nil {
			return nil, rErr
		}
		t, openErr := s.open(ctx, name, r)
		if openErr == nil {
			out = append(out, t)
		}
	}
	return out, nil
}

func text(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
