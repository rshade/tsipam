package main

import (
	"fmt"
	"io"
	"maps"
	"strings"

	"github.com/tailscale/hujson"

	"github.com/rshade/tsacl/pkg/policycore/sanitize"

	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/sources/catalog/specs"
)

// transferCountsOutput counts each kind of reservation in an export.
type transferCountsOutput struct {
	SiteIDs          int `json:"site_ids"`
	Tenants          int `json:"tenants"`
	AddressSpaces    int `json:"address_spaces"`
	SiteMappings     int `json:"site_mappings"`
	Sources          int `json:"sources"`
	SubnetPools      int `json:"subnet_pools"`
	ServiceAddresses int `json:"service_addresses"`
	UDPPorts         int `json:"udp_ports"`
}

func (c transferCountsOutput) total() int {
	return c.SiteIDs + c.Tenants + c.AddressSpaces + c.SiteMappings + c.Sources + c.SubnetPools +
		c.ServiceAddresses + c.UDPPorts
}

func countsOf(contents registry.Contents) transferCountsOutput {
	return transferCountsOutput{
		SiteIDs: len(contents.SiteIDs), Tenants: len(contents.Tenants), AddressSpaces: len(contents.Spaces),
		SiteMappings: len(contents.SiteMappings), Sources: len(contents.Sources),
		SubnetPools: len(contents.SubnetPools), ServiceAddresses: len(contents.ServiceAddresses),
		UDPPorts: len(contents.UDPPorts),
	}
}

func exportEnvelope(tailnet string, contents registry.Contents, document string) *outputEnvelope {
	counts := countsOf(contents)
	output := newOutput(commandRegistryExport, statusOK,
		fmt.Sprintf("exported %d reservation(s)", counts.total()), tailnet)
	output.Document = &document
	output.Counts = &counts
	return output
}

// exportFileEnvelope reports an export written to a file. The path is in the
// message only, which the sanitizer sweeps.
func exportFileEnvelope(tailnet string, contents registry.Contents, path string, rehearsed bool) *outputEnvelope {
	counts := countsOf(contents)
	message := fmt.Sprintf("exported %d reservation(s) to %s", counts.total(), path)
	if rehearsed {
		message = fmt.Sprintf("dry run: would export %d reservation(s) to %s", counts.total(), path)
	}
	output := newOutput(commandRegistryExport, statusOK, message, tailnet)
	output.Counts = &counts
	return output
}

// rehearsalPrefix begins the message of a run that writes nothing.
const rehearsalPrefix = "dry run: "

// importOutput is an import's report.
type importOutput struct {
	Mode    string               `json:"mode"`
	Planned bool                 `json:"planned"`
	Changed int                  `json:"changed"`
	Counts  []importCountsOutput `json:"counts"`
	Entries []importEntryOutput  `json:"entries"`
	Dropped importDroppedOutput  `json:"dropped"`
	Refusal string               `json:"refusal,omitempty"`
}

type importCountsOutput struct {
	Kind      string `json:"kind"`
	Add       int    `json:"add"`
	Unchanged int    `json:"unchanged"`
	Update    int    `json:"update"`
	Conflict  int    `json:"conflict"`
}

type importEntryOutput struct {
	scopeOutput

	Kind     string            `json:"kind"`
	Key      string            `json:"key"`
	Target   string            `json:"target,omitempty"`
	Site     string            `json:"site,omitempty"`
	Settings map[string]string `json:"settings,omitempty"`
	Action   string            `json:"action"`
	Existing string            `json:"existing,omitempty"`
	Reason   string            `json:"reason,omitempty"`
}

// importDroppedOutput is what the source held that the import does not carry.
type importDroppedOutput struct {
	Comments    bool           `json:"comments"`
	RawKeys     []rawKeyOutput `json:"raw_keys"`
	UnknownKeys []string       `json:"unknown_keys"`
}

type rawKeyOutput struct {
	scopeOutput

	Kind      string `json:"kind"`
	Site      string `json:"site,omitempty"`
	Raw       string `json:"raw"`
	Canonical string `json:"canonical"`
}

// importRefusedError is an import refused as a whole. Nothing was written.
type importRefusedError struct {
	message   string
	refusal   string
	conflicts int
}

func (e *importRefusedError) Error() string { return e.message }

func importEnvelope(
	tailnet string, report *ipam.ImportReport, dropped importDroppedOutput, unknown bool,
) *outputEnvelope {
	result := &importOutput{
		Mode: report.Mode, Planned: report.Planned, Changed: report.Changed,
		Counts:  make([]importCountsOutput, len(report.Counts)),
		Entries: make([]importEntryOutput, len(report.Entries)),
		Dropped: dropped,
		Refusal: stringValue(report.Refusal),
	}
	// The service never sees the unknown keys, so only this side can refuse
	// for them, and that reason comes first: no merge can help it.
	if unknown {
		result.Refusal = string(registry.RefusalUnknownKeys)
	}
	for i, counts := range report.Counts {
		result.Counts[i] = importCountsOutput{
			Kind: counts.Kind, Add: counts.Add, Unchanged: counts.Unchanged, Update: counts.Update,
			Conflict: counts.Conflict,
		}
	}
	for i, entry := range report.Entries {
		result.Entries[i] = importEntryOutput{
			scopeOutput: scopeFrom(entry.Tenant, entry.Space),
			Kind:        entry.Kind, Key: entry.Key, Target: stringValue(entry.Target), Site: stringValue(entry.Site),
			Settings: maps.Clone(entry.Settings), Action: entry.Action,
			Existing: stringValue(entry.Existing), Reason: stringValue(entry.Reason),
		}
	}
	changed := result.Changed > 0
	output := newOutput(commandRegistryImport, changedStatus(changed), "", tailnet)
	output.Changed = &changed
	output.Import = result
	output.messageBuilder = importMessage
	return output
}

// importMessage words the outcome with counts alone, so it names no identity.
// It runs at emit time, when the envelope knows whether it was a rehearsal.
func importMessage(o *outputEnvelope) string {
	report := o.Import
	if report.Refusal != "" {
		return rehearsalPrefix + report.refusalText()
	}
	var add, update, unchanged int
	for _, counts := range report.Counts {
		add, update, unchanged = add+counts.Add, update+counts.Update, unchanged+counts.Unchanged
	}
	object := fmt.Sprintf("%s (%d added, %d updated; %d unchanged)", entries(add+update), add, update, unchanged)
	const nothing = "every entry is unchanged"
	// --plan and --dry-run are one rehearsal, so they say the same.
	switch {
	case report.Planned && report.Changed > 0:
		return rehearsalPrefix + "would import " + object
	case report.Planned:
		return rehearsalPrefix + "would change nothing: " + nothing
	case report.Changed > 0:
		return "imported " + object
	default:
		return nothing
	}
}

// entries counts import entries in words.
func entries(count int) string {
	if count == 1 {
		return "1 entry"
	}
	return fmt.Sprintf("%d entries", count)
}

func (o *importOutput) conflicts() int {
	conflicts := 0
	for _, counts := range o.Counts {
		conflicts += counts.Conflict
	}
	return conflicts
}

func (o *importOutput) refusalText() string {
	text := "the import would be refused (" + o.Refusal + ")"
	if conflicts := o.conflicts(); conflicts > 0 {
		text += ": " + strings.Replace(entries(conflicts), "entr", "conflicting entr", 1)
	}
	return text
}

// refusedError is the error a refused plan returns after its report.
func (o *importOutput) refusedError() *importRefusedError {
	if o.Refusal == "" {
		return nil
	}
	return &importRefusedError{message: rehearsalPrefix + o.refusalText(), refusal: o.Refusal, conflicts: o.conflicts()}
}

// renderImport writes the outcome, then one line per entry.
func renderImport(writer io.Writer, result *importOutput, message string) error {
	if _, err := fmt.Fprintln(writer, message); err != nil {
		return err
	}
	for _, entry := range result.Entries {
		columns := []string{entry.Action, entry.Kind, entry.Key, entry.Target}
		if entry.Site != "" {
			columns = append(columns, "site="+entry.Site)
		}
		columns = append(columns, scopeColumns(entry.scopeOutput)...)
		if entry.Existing != "" && entry.Action != string(registry.ImportAdd) {
			columns = append(columns, "existing="+entry.Existing)
		}
		if entry.Reason != "" {
			columns = append(columns, "reason="+entry.Reason)
		}
		if _, err := fmt.Fprintln(writer, strings.Join(columns, "\t")); err != nil {
			return err
		}
	}
	return nil
}

// sanitizeImport redacts a report as the list commands redact the same
// fields. A reason is free text, so its values are swept after every
// identity of the report is registered.
func sanitizeImport(input *importOutput, output *sanitize.Sanitizer) *importOutput {
	if input == nil {
		return nil
	}
	result := *input
	result.Entries = make([]importEntryOutput, len(input.Entries))
	for i, entry := range input.Entries {
		result.Entries[i] = sanitizeImportEntry(entry, output)
	}
	for i, entry := range input.Entries {
		result.Entries[i].Reason = output.Text(entry.Reason)
	}
	result.Dropped.RawKeys = make([]rawKeyOutput, len(input.Dropped.RawKeys))
	for i, key := range input.Dropped.RawKeys {
		kind := keyKind(key.Kind)
		if key.Kind == registry.MapUDPPorts.String() && key.Site == "" {
			kind = kindSite
		}
		result.Dropped.RawKeys[i] = rawKeyOutput{
			scopeOutput: key.scopeOutput.sanitized(output), Kind: key.Kind,
			Site: output.Value(kindSite, key.Site),
			Raw:  sanitizeKey(kind, key.Raw, output), Canonical: sanitizeKey(kind, key.Canonical, output),
		}
	}
	return &result
}

func sanitizeImportEntry(entry importEntryOutput, output *sanitize.Sanitizer) importEntryOutput {
	keyKind, targetKind := keyKind(entry.Kind), targetKind(entry.Kind)
	existingKind := targetKind
	switch {
	case entry.Target == "":
		// A tenant or space compares its name with a held one.
		existingKind = keyKind
	case entry.Kind == registry.MapSources.String() && entry.Existing != entry.Key &&
		strings.EqualFold(entry.Existing, entry.Key):
		// A source holds its stored type, which stays visible, unless it was
		// refused as a case variant of a held name.
		existingKind = keyKind
	}
	entry.scopeOutput = entry.scopeOutput.sanitized(output)
	entry.Key = sanitizeKey(keyKind, entry.Key, output)
	entry.Target = sanitizeKey(targetKind, entry.Target, output)
	entry.Existing = sanitizeKey(existingKind, entry.Existing, output)
	entry.Site = output.Value(kindSite, entry.Site)
	if entry.Kind == registry.MapSources.String() {
		entry.Settings = sanitizeSettings(entry.Target, entry.Settings, output)
	}
	return entry
}

// keyKind is the sanitizer kind of an entry's key; "" keeps it visible.
func keyKind(kind string) string {
	return map[string]string{
		registry.MapTenants.String():          kindTenant,
		registry.MapAddressSpaces.String():    kindSpace,
		registry.MapSources.String():          kindSource,
		registry.MapSubnetPools.String():      kindCIDR,
		registry.MapServiceAddresses.String(): kindIP,
	}[kind]
}

// targetKind is the sanitizer kind of an entry's target; "" keeps it visible.
func targetKind(kind string) string {
	return map[string]string{
		registry.MapSiteIDs.String():          kindSite,
		registry.MapSiteMappings.String():     kindSite,
		registry.MapSubnetPools.String():      kindSite,
		registry.MapServiceAddresses.String(): kindService,
		registry.MapUDPPorts.String():         kindHostname,
	}[kind]
}

func sanitizeKey(kind, value string, output *sanitize.Sanitizer) string {
	switch kind {
	case "":
		return value
	case kindTenant:
		return sanitizeTenant(value, output)
	default:
		return output.Value(kind, value)
	}
}

// sanitizeDocument replaces each identity of a rendered registry document
// with its placeholder, by where it sits in the format. Site IDs, ports,
// source types, setting names, and the default tenant stay visible.
func sanitizeDocument(document []byte, output *sanitize.Sanitizer) ([]byte, error) {
	value, err := hujson.Parse(document)
	if err != nil {
		return nil, err
	}
	top, ok := value.Value.(*hujson.Object)
	if !ok {
		return nil, fmt.Errorf("a registry document is an object, not %c", value.Value.Kind())
	}
	for i := range top.Members {
		member := &top.Members[i]
		object := objectOf(&member.Value)
		switch literalString(member.Name.Value) {
		case "siteIDs":
			eachMember(object, func(_ *hujson.Value, entry *hujson.Value) {
				sanitizeEntryValue(entry, "site", kindSite, output)
			})
		case "subnetPools":
			sanitizePoolsObject(object, output)
		case "serviceAddresses":
			eachMember(object, func(name, entry *hujson.Value) {
				renameTo(name, output.Value(kindIP, literalString(name.Value)))
				sanitizeEntryValue(entry, "service", kindService, output)
			})
		case "udpPorts":
			eachMember(object, func(site, ports *hujson.Value) {
				renameTo(site, output.Value(kindSite, literalString(site.Value)))
				eachMember(objectOf(ports), func(_, device *hujson.Value) {
					renameTo(device, output.Value(kindHostname, literalString(device.Value)))
				})
			})
		case "tenants":
			eachMember(object, func(name, tenant *hujson.Value) {
				renameTo(name, sanitizeTenant(literalString(name.Value), output))
				sanitizeTenantObject(objectOf(tenant), output)
			})
		}
	}
	return value.Pack(), nil
}

func sanitizeTenantObject(tenant *hujson.Object, output *sanitize.Sanitizer) {
	sanitizeOwner(tenant, output)
	eachField(tenant, "addressSpaces", func(spaces *hujson.Value) {
		eachMember(objectOf(spaces), func(name, space *hujson.Value) {
			renameTo(name, output.Value(kindSpace, literalString(name.Value)))
			spaceObject := objectOf(space)
			sanitizeOwner(spaceObject, output)
			eachField(spaceObject, "sites", func(sites *hujson.Value) {
				eachMember(objectOf(sites), func(_, site *hujson.Value) {
					renameTo(site, output.Value(kindSite, literalString(site.Value)))
				})
			})
			eachField(spaceObject, "subnetPools", func(pools *hujson.Value) {
				sanitizePoolsObject(objectOf(pools), output)
			})
			eachField(spaceObject, "sources", func(sources *hujson.Value) {
				eachMember(objectOf(sources), func(name, source *hujson.Value) {
					renameTo(name, output.Value(kindSource, literalString(name.Value)))
					sanitizeSourceObject(objectOf(source), output)
				})
			})
		})
	})
}

func sanitizeSourceObject(source *hujson.Object, output *sanitize.Sanitizer) {
	sourceType := ""
	eachField(source, "type", func(value *hujson.Value) { sourceType = literalString(value.Value) })
	eachField(source, "settings", func(settings *hujson.Value) {
		eachMember(objectOf(settings), func(name, setting *hujson.Value) {
			if specs.Identifying(sourceType, literalString(name.Value)) {
				renameTo(setting, output.Value(kindSetting, literalString(setting.Value)))
			}
		})
	})
}

func sanitizePoolsObject(pools *hujson.Object, output *sanitize.Sanitizer) {
	eachMember(pools, func(name, entry *hujson.Value) {
		renameTo(name, output.Value(kindCIDR, literalString(name.Value)))
		sanitizeEntryValue(entry, "site", kindSite, output)
	})
}

// sanitizeEntryValue redacts an entry in its bare string form, or the subject
// field and owner of its object form.
func sanitizeEntryValue(entry *hujson.Value, subject, kind string, output *sanitize.Sanitizer) {
	if object := objectOf(entry); object != nil {
		eachField(object, subject, func(value *hujson.Value) {
			renameTo(value, output.Value(kind, literalString(value.Value)))
		})
		sanitizeOwner(object, output)
		return
	}
	renameTo(entry, output.Value(kind, literalString(entry.Value)))
}

func sanitizeOwner(object *hujson.Object, output *sanitize.Sanitizer) {
	eachField(object, "owner", func(value *hujson.Value) {
		renameTo(value, output.Value(kindOwner, literalString(value.Value)))
	})
}

func objectOf(value *hujson.Value) *hujson.Object {
	if value == nil {
		return nil
	}
	object, _ := value.Value.(*hujson.Object)
	return object
}

// eachMember calls fn with each member's name and value.
func eachMember(object *hujson.Object, fn func(name, value *hujson.Value)) {
	if object == nil {
		return
	}
	for i := range object.Members {
		fn(&object.Members[i].Name, &object.Members[i].Value)
	}
}

// eachField calls fn with the value of the member named field.
func eachField(object *hujson.Object, field string, fn func(value *hujson.Value)) {
	eachMember(object, func(name, value *hujson.Value) {
		if literalString(name.Value) == field {
			fn(value)
		}
	})
}

func literalString(value hujson.ValueTrimmed) string {
	literal, ok := value.(hujson.Literal)
	if !ok {
		return ""
	}
	return literal.String()
}

// renameTo replaces a string literal, a key or a value.
func renameTo(value *hujson.Value, replacement string) {
	if _, ok := value.Value.(hujson.Literal); ok {
		value.Value = hujson.String(replacement)
	}
}
