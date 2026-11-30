package webui

import (
	"net/http"
	"net/netip"
	"strings"
)

// Filter is the reservations page's query. Every value is compared with what
// the page shows, so on a sanitized server a real name matches nothing.
type Filter struct {
	Kind, Tenant, Space, Site, Service, Owner, Ticket, Q string
}

func filterOf(r *http.Request) Filter {
	query := r.URL.Query()
	get := func(name string) string { return strings.TrimSpace(query.Get(name)) }
	return Filter{
		Kind: get("kind"), Tenant: get("tenant"), Space: get("space"), Site: get("site"),
		Service: get("service"), Owner: get("owner"), Ticket: get("ticket"), Q: get("q"),
	}
}

// Any reports whether the filter narrows anything.
func (f Filter) Any() bool {
	return f != Filter{}
}

func equal(want, got string) bool {
	return want == "" || want == got
}

// scoped reports whether rows outside any space may match: a tenant or space
// filter keeps only subnet pools.
func (f Filter) scoped() bool {
	return f.Tenant != "" || f.Space != ""
}

func (f Filter) text(values ...string) bool {
	if f.Q == "" {
		return true
	}
	q := strings.ToLower(f.Q)
	for _, value := range values {
		if strings.Contains(strings.ToLower(value), q) {
			return true
		}
	}
	return false
}

func (f Filter) metadata(m Meta) bool {
	return equal(f.Owner, m.Owner) && equal(f.Ticket, m.Ticket)
}

func (f Filter) pool(p Pool) bool {
	if !equal(f.Kind, "subnet_pool") || !equal(f.Tenant, p.Tenant) || !equal(f.Space, p.Space) ||
		!equal(f.Site, p.Site) || f.Service != "" || !f.metadata(p.Meta) {
		return false
	}
	return f.text(p.CIDR, p.Site) || f.inside(p.CIDR)
}

// inside reports whether the query is an address or prefix within the shown
// CIDR. A placeholder parses as neither, so a sanitized page finds nothing.
func (f Filter) inside(cidr string) bool {
	pool, err := netip.ParsePrefix(cidr)
	if err != nil {
		return false
	}
	if addr, addrErr := netip.ParseAddr(f.Q); addrErr == nil {
		return pool.Contains(addr)
	}
	if prefix, prefixErr := netip.ParsePrefix(f.Q); prefixErr == nil {
		return pool.Overlaps(prefix)
	}
	return false
}

func (f Filter) siteID(row SiteID) bool {
	return equal(f.Kind, "site_id") && !f.scoped() && equal(f.Site, row.Site) && f.Service == "" &&
		f.metadata(row.Meta) && f.text(row.ID, row.Site)
}

func (f Filter) service(row Service) bool {
	return equal(f.Kind, "service_address") && !f.scoped() && f.Site == "" && equal(f.Service, row.Name) &&
		f.metadata(row.Meta) && f.text(row.Address, row.Name)
}

func (f Filter) port(row Port) bool {
	return equal(f.Kind, "udp_port") && !f.scoped() && equal(f.Site, row.Site) && f.Service == "" &&
		f.Owner == "" && f.Ticket == "" && f.text(row.Port, row.Device, row.Site)
}

func keep[T any](section Section[T], match func(T) bool) Section[T] {
	out := Section[T]{Hidden: section.Hidden, Unreadable: section.Unreadable}
	for _, row := range section.Rows {
		if match(row) {
			out.Rows = append(out.Rows, row)
		}
	}
	return out
}
