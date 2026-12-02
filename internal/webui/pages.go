package webui

import (
	"fmt"
	"html/template"
	"maps"
	"math"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/addrplan"
	"github.com/rshade/tsipam/internal/diagnostics"
	"github.com/rshade/tsipam/internal/redact"
	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/sources/catalog/specs"
	"github.com/rshade/tsipam/internal/usage"
)

const (
	historyPageSize = 100
	timeLayout      = "2006-01-02 15:04 UTC"
	eventLayout     = "2006-01-02 15:04:05 UTC"
	stateMatched    = "matched"
	stateExternal   = "external"
	kindServiceAddr = "service_address"
	kindSiteID      = "site_id"
	// exactCounts is the largest block count shown as a whole number.
	exactCounts = 1e15
)

//nolint:gochecknoglobals // a template FuncMap is read-only configuration
var funcs = template.FuncMap{
	"addr": splitCIDR,
	"link": link,
	"rows": func(rows []DriftRow, named bool) driftTable { return driftTable{Rows: rows, Named: named} },
}

// driftTable is one table of comparison rows.
type driftTable struct {
	Rows  []DriftRow
	Named bool
}

// CIDR is a network shown as its address and its prefix length, which pages
// set apart. A placeholder has no length.
type CIDR struct {
	Net, Len string
}

func splitCIDR(shown string) CIDR {
	if at := strings.LastIndexByte(shown, '/'); at > 0 {
		return CIDR{Net: shown[:at], Len: shown[at:]}
	}
	return CIDR{Net: shown}
}

// link builds a page URL from shown values, escaping each one. The result is
// marked safe because nothing in it is unescaped input.
func link(base, page string, pairs ...string) template.URL {
	query := url.Values{}
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			query.Set(pairs[i], pairs[i+1])
		}
	}
	target := base + "/" + page
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	return template.URL(target) //nolint:gosec // built from escaped parts only
}

func when(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(timeLayout)
}

// eventTime shows an event's RFC 3339 time as the other pages do, keeping the
// seconds because several changes often share a minute.
func eventTime(raw string) string {
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return raw
	}
	return at.UTC().Format(eventLayout)
}

// Summary is one registry on the overview.
type Summary struct {
	Nav

	View  *View
	Pools int
	// PoolsIncomplete is true when a failed read left pools out of Pools.
	PoolsIncomplete bool
	Drift           *DriftStatus
}

// DriftStatus is the overview's one line about drift.
type DriftStatus struct {
	Configured bool
	Complete   bool
	Count      int
	At         string
	Stale      bool
	Unreadable bool
}

type overviewPage struct {
	Nav

	Title      string
	Local      bool
	Registries []Summary
}

func (s *server) overview(w http.ResponseWriter, r *http.Request) {
	tailnets, err := s.readable(r.Context())
	if err != nil {
		s.readFailed(w, "overview", err)
		return
	}
	page := overviewPage{Title: "Registries", Local: s.cfg.Local}
	for _, t := range tailnets {
		v := s.view(r.Context(), t)
		summary := Summary{Nav: t.nav("overview"), View: v, PoolsIncomplete: v.PoolsIncomplete()}
		for _, space := range v.Spaces() {
			summary.Pools += len(space.Pools)
		}
		if t.whole && s.cfg.Drift != nil {
			switch d, driftErr := s.cfg.Drift.LatestDrift(r.Context(), t.real); {
			case driftErr == nil:
				summary.Drift = status(d)
			case !isForbidden(driftErr):
				diagnostics.Warn(s.cfg.Logger, "web page could not read the latest drift run", "page", "overview")
				summary.Drift = &DriftStatus{Unreadable: true}
			}
		}
		page.Registries = append(page.Registries, summary)
	}
	s.render(w, http.StatusOK, "overview", page)
}

func status(d Drift) *DriftStatus {
	out := &DriftStatus{Configured: d.Configured, Complete: d.Report != nil}
	if d.Report != nil {
		out.Count = d.Report.DriftCount
		out.At = when(d.LastSuccess)
	}
	out.Stale = d.Report != nil && d.LastRun != nil && d.LastRun.Err != ""
	return out
}

type spacesPage struct {
	Nav

	Title  string
	Local  bool
	View   *View
	Tenant string
}

func (s *server) spaces(w http.ResponseWriter, r *http.Request, t *tailnet) {
	v := s.view(r.Context(), t)
	page := spacesPage{Nav: t.nav("spaces"), Title: "Tenants and spaces", Local: s.cfg.Local, View: v}
	if wanted := r.URL.Query().Get("tenant"); wanted != "" {
		page.Tenant = wanted
		v.Tenants = onlyTenant(v.Tenants, wanted)
		if len(v.Tenants) == 0 {
			s.fail(w, http.StatusForbidden)
			return
		}
	}
	s.render(w, http.StatusOK, "spaces", page)
}

func onlyTenant(tenants []Tenant, name string) []Tenant {
	for _, tenant := range tenants {
		if tenant.Name == name {
			return []Tenant{tenant}
		}
	}
	return nil
}

type reservationsPage struct {
	Nav

	Title    string
	Filter   Filter
	Named    bool
	Unlisted bool
	Pools    []Pool
	Partial  []string
	// UnlistedTenants are tenants whose named address spaces, and so their
	// pools, are not shown.
	UnlistedTenants []string
	SiteIDs         Section[SiteID]
	Services        Section[Service]
	Ports           Section[Port]
	Count           int
	// Incomplete is true when a failed read left reservations out of Count.
	Incomplete bool
}

func (s *server) reservations(w http.ResponseWriter, r *http.Request, t *tailnet) {
	v := s.view(r.Context(), t)
	f := filterOf(r)
	page := reservationsPage{
		Nav: t.nav("reservations"), Title: "Reservations", Filter: f, Named: v.Named, Unlisted: v.Unlisted,
		UnlistedTenants: v.UnlistedTenants(),
		SiteIDs:         keep(v.SiteIDs, f.siteID),
		Services:        keep(v.Services, f.service),
		Ports:           keep(v.Ports, f.port),
	}
	for _, space := range v.Spaces() {
		if space.Unreadable {
			page.Partial = append(page.Partial, space.Tenant+" / "+space.Name)
		}
		for _, pool := range space.Pools {
			if f.pool(pool) {
				page.Pools = append(page.Pools, pool)
			}
		}
	}
	page.Count = len(page.Pools) + len(page.SiteIDs.Rows) + len(page.Services.Rows) + len(page.Ports.Rows)
	page.Incomplete = v.Unlisted || v.PoolsIncomplete() ||
		v.SiteIDs.Unreadable || v.Services.Unreadable || v.Ports.Unreadable
	s.render(w, http.StatusOK, "reservations", page)
}

// RootView is a root pool with its usage.
type RootView struct {
	Pool

	Nested  []Pool
	Ratio   string
	Percent string
	Free    []Free
	// Unknown is why free blocks are not counted, or "" when they are.
	Unknown string
}

// Free is the number of free blocks of one size.
type Free struct {
	Size  int
	Count string
}

// SpaceUsage is the root pools of one space.
type SpaceUsage struct {
	Space

	Roots []RootView
}

type poolsPage struct {
	Nav

	Title    string
	Named    bool
	Unlisted bool
	// UnlistedTenants are tenants whose spaces, and so pools, are not shown.
	UnlistedTenants []string
	Spaces          []SpaceUsage
	Sizes           []int
}

func (s *server) pools(w http.ResponseWriter, r *http.Request, t *tailnet) {
	v := s.view(r.Context(), t)
	query := r.URL.Query()
	routes, unknown := s.liveRoutes(r, t)
	page := poolsPage{
		Nav: t.nav("pools"), Title: "Pool usage", Named: v.Named, Unlisted: v.Unlisted, Sizes: s.cfg.BlockSizes,
	}
	for _, tenant := range v.UnlistedTenants() {
		if equal(query.Get("tenant"), tenant) {
			page.UnlistedTenants = append(page.UnlistedTenants, tenant)
		}
	}
	for _, space := range v.Spaces() {
		if !equal(query.Get("tenant"), space.Tenant) || !equal(query.Get("space"), space.Name) {
			continue
		}
		page.Spaces = append(page.Spaces, s.spaceUsage(space, routes, unknown))
	}
	s.render(w, http.StatusOK, "pools", page)
}

const (
	routesNoRun      = "no completed drift run covers this registry"
	routesHidden     = "your grant does not cover the live routes"
	routesUnreadable = "the latest drift run could not be read"
	routesLocal      = "no comparison with the live tailnet runs here"
)

// liveRoutes returns the routes of the latest complete drift run, or why there
// are none to count free blocks against.
func (s *server) liveRoutes(r *http.Request, t *tailnet) ([]netip.Prefix, string) {
	switch {
	case !t.whole:
		return nil, routesHidden
	case s.cfg.Local:
		return nil, routesLocal
	case s.cfg.Drift == nil:
		return nil, routesNoRun
	}
	d, err := s.cfg.Drift.LatestDrift(r.Context(), t.real)
	switch {
	case isForbidden(err):
		return nil, routesHidden
	case err != nil:
		diagnostics.Warn(s.cfg.Logger, "web page could not read the latest drift run", "page", "pools")
		return nil, routesUnreadable
	case d.Report == nil:
		return nil, routesNoRun
	}
	return d.Routes, ""
}

func (s *server) spaceUsage(space Space, routes []netip.Prefix, unknown string) SpaceUsage {
	byPrefix := make(map[netip.Prefix]Pool, len(space.Pools))
	prefixes := make([]netip.Prefix, 0, len(space.Pools))
	for _, pool := range space.Pools {
		if pool.prefix.IsValid() {
			normalized := addrplan.Normalize(pool.prefix)
			byPrefix[normalized] = pool
			prefixes = append(prefixes, normalized)
		}
	}
	live := routes
	if !space.Default {
		live = addrplan.Taken(space.sites, routes)
	}
	out := SpaceUsage{Space: space}
	for _, root := range usage.Roots(prefixes) {
		// The root itself is not taken: free blocks are what allocating from it
		// would find among the reservations inside it and the live routes.
		taken := append(slices.Clone(root.Nested), live...)
		ratio := root.Utilization()
		view := RootView{
			Pool: byPrefix[root.Prefix], Ratio: fmt.Sprintf("%g", ratio), Percent: percent(ratio), Unknown: unknown,
		}
		for _, nested := range root.Nested {
			view.Nested = append(view.Nested, byPrefix[nested])
		}
		for _, size := range s.cfg.BlockSizes {
			if unknown != "" {
				break
			}
			if count, ok := usage.FreeBlocks(root.Prefix, size, taken); ok {
				view.Free = append(view.Free, Free{Size: size, Count: count2text(count)})
			}
		}
		out.Roots = append(out.Roots, view)
	}
	return out
}

func percent(ratio float64) string {
	switch {
	case ratio > 0 && ratio < 0.01:
		return "under 1%"
	case ratio < 1 && ratio > 0.99:
		return "over 99%"
	default:
		return fmt.Sprintf("%.0f%%", ratio*100) //nolint:mnd // a percentage
	}
}

func count2text(count float64) string {
	if count < exactCounts {
		return fmt.Sprintf("%.0f", count)
	}
	return fmt.Sprintf("about 2^%.0f", math.Log2(count))
}

// DriftRow is one comparison row as shown.
type DriftRow struct {
	Kind, State, Tenant, Space, Key, Expected string
	Observed, Routes                          []string
	Mappings                                  []Mapping
}

type driftPage struct {
	Nav

	Title       string
	Local       bool
	Configured  bool
	Complete    bool
	Stale       bool
	RunAt       string
	RunErr      string
	LastSuccess string
	LiveTailnet string
	Count       int
	Rows        []DriftRow
	External    []DriftRow
	Matched     []DriftRow
	Named       bool
}

func (s *server) drift(w http.ResponseWriter, r *http.Request, t *tailnet) {
	if !t.whole {
		s.fail(w, http.StatusForbidden)
		return
	}
	page := driftPage{Nav: t.nav("drift"), Title: "Drift", Local: s.cfg.Local}
	if s.cfg.Drift == nil {
		s.render(w, http.StatusOK, "drift", page)
		return
	}
	d, err := s.cfg.Drift.LatestDrift(r.Context(), t.real)
	if err != nil {
		s.readFailed(w, "drift", err)
		return
	}
	page.Configured, page.Complete = d.Configured, d.Report != nil
	page.LastSuccess = when(d.LastSuccess)
	if d.LastRun != nil && d.LastRun.Err != "" {
		page.Stale, page.RunAt = true, when(d.LastRun.CompletedAt)
		// A failure message is free text, which a sanitized page cannot redact
		// field by field.
		if !t.r.Active() {
			page.RunErr = d.LastRun.Err
		}
	}
	if d.Report == nil {
		s.render(w, http.StatusOK, "drift", page)
		return
	}
	page.LiveTailnet = t.r.Value(redact.KindTailnet, d.Report.LiveTailnet)
	page.Count = d.Report.DriftCount
	for _, entry := range d.Report.Entries {
		row := driftRow(t.r, entry)
		page.Named = page.Named || row.Tenant != ""
		switch entry.State {
		case stateMatched:
			page.Matched = append(page.Matched, row)
		case stateExternal:
			page.External = append(page.External, row)
		default:
			page.Rows = append(page.Rows, row)
		}
	}
	s.render(w, http.StatusOK, "drift", page)
}

// driftRow renders a comparison entry the way the CLI sanitizes one.
func driftRow(r *redact.Redactor, entry *ipam.ComparisonEntry) DriftRow {
	keyKind, expectedKind, observedKind := redact.KindCIDR, redact.KindSite, redact.KindHostname
	if entry.Kind == kindServiceAddr {
		keyKind, expectedKind, observedKind = redact.KindIP, redact.KindService, redact.KindService
	}
	if entry.Kind == kindSiteID {
		keyKind = ""
	}
	row := DriftRow{
		Kind: entry.Kind, State: entry.State, Key: r.Value(keyKind, entry.Key),
		Expected: r.Value(expectedKind, text(entry.Expected)), Mappings: mappings(r, entry.Mappings),
	}
	if entry.Tenant != nil || entry.Space != nil {
		row.Tenant = r.Tenant(cmpOr(text(entry.Tenant), registry.DefaultTenant))
		row.Space = r.Value(redact.KindSpace, text(entry.Space))
	}
	for _, observed := range entry.Observed {
		row.Observed = append(row.Observed, r.Value(observedKind, observed))
	}
	for _, route := range entry.Routes {
		row.Routes = append(row.Routes, r.Value(redact.KindCIDR, route))
	}
	return row
}

// Event is one history row as shown.
type Event struct {
	At, Action, Kind, Key, Tenant, Space, Site, Actor string
	Before, After                                     *EventValue
}

// EventValue is a reservation's value before or after a change, as shown.
type EventValue struct {
	Meta

	Target   string
	External bool
	// Settings is a source's settings as name=value pairs in name order.
	Settings string
}

type historyPage struct {
	Nav

	Title       string
	Unsupported bool
	Events      []Event
	Limit       int
}

func (s *server) history(w http.ResponseWriter, r *http.Request, t *tailnet) {
	if !t.whole {
		s.fail(w, http.StatusForbidden)
		return
	}
	page := historyPage{Nav: t.nav("history"), Title: "History", Limit: historyPageSize}
	events, err := s.cfg.API.ListHistory(r.Context(), &ipam.ListHistoryPayload{
		Tailnet: t.real, Limit: historyPageSize,
	})
	switch {
	case errorName(err) == errorUnsupported:
		page.Unsupported = true
	case err != nil:
		s.readFailed(w, "history", err)
		return
	}
	for _, event := range events {
		page.Events = append(page.Events, eventRow(t.r, event))
	}
	s.render(w, http.StatusOK, "history", page)
}

func eventRow(r *redact.Redactor, event *ipam.RegistryEvent) Event {
	keyKind, targetKind := redact.EventKinds(event.Kind)
	key := r.Value(keyKind, event.Key)
	if event.Kind == registry.MapTenants.String() {
		key = r.Tenant(event.Key)
	}
	row := Event{
		At: eventTime(event.At), Action: event.Action, Kind: event.Kind, Key: key,
		Space: r.Value(redact.KindSpace, text(event.Space)), Site: r.Value(redact.KindSite, text(event.Site)),
		Actor: r.Value(redact.KindOwner, text(event.Actor)),
	}
	if event.Tenant != nil {
		row.Tenant = r.Tenant(*event.Tenant)
	}
	value := func(v *ipam.RegistryEventValue) *EventValue {
		if v == nil {
			return nil
		}
		return &EventValue{
			Meta:   meta(r, v.Owner, v.Description, v.Ticket, v.ReservedAt),
			Target: r.Value(targetKind, v.Target), External: text(v.Usage) == registry.UsageExternal,
			Settings: settingsText(r, v.Target, v.Settings),
		}
	}
	row.Before, row.After = value(event.Before), value(event.After)
	return row
}

func cmpOr(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// settingsText shows a source's settings, redacting the values of identifying
// settings but not the enum and bool ones its type declares, as the CLI does.
func settingsText(r *redact.Redactor, sourceType string, settings map[string]string) string {
	pairs := make([]string, 0, len(settings))
	for _, name := range slices.Sorted(maps.Keys(settings)) {
		value := settings[name]
		if specs.Identifying(sourceType, name) {
			value = r.Value(redact.KindSetting, value)
		}
		pairs = append(pairs, name+"="+value)
	}
	return strings.Join(pairs, ",")
}
