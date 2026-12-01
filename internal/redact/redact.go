// Package redact decides which registry values are identities, and replaces
// them for output that a server renders itself.
package redact

import (
	"sync"

	"github.com/rshade/tsacl/pkg/policycore/sanitize"

	"github.com/rshade/tsipam/internal/registry"
)

// Sanitizer kinds. A kind is part of the placeholder, so every output must use
// the same one for the same field.
const (
	KindSite     = "site"
	KindSiteID   = "site-id"
	KindCIDR     = "cidr"
	KindIP       = "ip"
	KindService  = "service"
	KindTailnet  = "tailnet"
	KindTenant   = "tenant"
	KindSpace    = "space"
	KindPath     = "path"
	KindOwner    = "owner"
	KindHostname = "hostname"
	KindLogin    = "login"
	KindTag      = "tag"
	KindPort     = "port"
	KindAddress  = "address"
	KindUsage    = "usage"
	KindSource   = "source"
	KindSetting  = "setting"
)

const toolName = "tsipam"

// EventKinds returns the kinds of a registry event's key and target. "" is a
// value that is not an identity: a site ID, a port, or an absent target.
func EventKinds(event string) (string, string) {
	switch event {
	case registry.MapSubnetPools.String():
		return KindCIDR, KindSite
	case registry.MapServiceAddresses.String():
		return KindIP, KindService
	case registry.MapUDPPorts.String():
		return "", KindHostname
	case registry.MapTenants.String():
		return KindTenant, ""
	case registry.MapAddressSpaces.String():
		return KindSpace, ""
	case registry.MapSources.String():
		return KindSource, ""
	default:
		return "", KindSite
	}
}

// Set holds one long-lived redactor for each registry tailnet. It is safe for
// concurrent use.
type Set struct {
	level  sanitize.Level
	keyHex string

	mu        sync.Mutex
	byTailnet map[string]*Redactor
}

// NewSet returns a set at level. Without a key, placeholders last as long as
// the set does.
func NewSet(level sanitize.Level, keyHex string) (*Set, error) {
	set := &Set{level: level, keyHex: keyHex, byTailnet: make(map[string]*Redactor)}
	if _, err := set.newRedactor(""); err != nil {
		return nil, err
	}
	return set, nil
}

// For returns the redactor of one registry tailnet. It keeps what it returns,
// so callers pass only tailnets that exist.
func (s *Set) For(tailnet string) (*Redactor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if found, ok := s.byTailnet[tailnet]; ok {
		return found, nil
	}
	created, err := s.newRedactor(tailnet)
	if err != nil {
		return nil, err
	}
	s.byTailnet[tailnet] = created
	return created, nil
}

func (s *Set) newRedactor(tailnet string) (*Redactor, error) {
	sanitizer, err := sanitize.New(sanitize.Options{
		Level: s.level, Tool: toolName, Tailnet: tailnet, KeyHex: s.keyHex,
	})
	if err != nil {
		return nil, err
	}
	return &Redactor{sanitizer: sanitizer}, nil
}

// Redactor replaces the identities of one registry tailnet. It is safe for
// concurrent use.
type Redactor struct {
	mu        sync.Mutex
	sanitizer *sanitize.Sanitizer
}

// Active reports whether values are replaced.
func (r *Redactor) Active() bool {
	return r.sanitizer.Level() != sanitize.Off
}

// Value returns what to show for a value of kind. A value without a kind is not
// an identity. Unlike [sanitize.Sanitizer.Value], the result does not depend on
// which field rendered the same text first.
func (r *Redactor) Value(kind, value string) string {
	if kind == "" {
		return value
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sanitizer.Pseudonym(kind, value)
}

// Tenant returns what to show for a tenant. The implicit tenant stays visible:
// its name is tsipam's own.
func (r *Redactor) Tenant(name string) string {
	if name == registry.DefaultTenant {
		return name
	}
	return r.Value(KindTenant, name)
}
