package design

import (
	. "goa.design/goa/v3/dsl" //nolint:staticcheck,revive // goa's DSL is designed for dot-import
)

//nolint:gochecknoglobals // goa's DSL requires a package-level var per declared type/service/API; this is design source, not application state.
var TenantReservation = Type("TenantReservation", func() {
	Description("A reserved tenant, without its spaces.")
	Attribute("name", String, "Tenant name.")
	reservationMetadataAttributes()
	Required("name")
})

//nolint:gochecknoglobals // goa's DSL requires a package-level var per declared type/service/API; this is design source, not application state.
var AddressSpaceReservation = Type("AddressSpaceReservation", func() {
	Description("A reserved named address space, without its contents.")
	tenantAttribute()
	Attribute("name", String, "Space name.")
	reservationMetadataAttributes()
	Required("name")
})

//nolint:gochecknoglobals // goa's DSL requires a package-level var per declared type/service/API; this is design source, not application state.
var SiteMappingReservation = Type("SiteMappingReservation", func() {
	Description("A site ID a named space maps, and the site its routes serve.")
	tenantAttribute()
	Attribute("space", String, "Named address space that maps the site ID.")
	Attribute("site_id", String, "Decimal site ID.", func() { Meta("struct:field:name", "SiteID") })
	Attribute("site", String, "Site the ID is bound to.")
	Required("space", "site_id", "site")
})

//nolint:gochecknoglobals // goa's DSL requires a package-level var per declared type/service/API; this is design source, not application state.
var RegistryContents = Type("RegistryContents", func() {
	Description("Every reservation of one registry. An export lists each kind in list order.")
	Attribute("site_ids", ArrayOf(SiteIDReservation), "Site IDs.", func() { Meta("struct:field:name", "SiteIDs") })
	Attribute("tenants", ArrayOf(TenantReservation), "Tenants; the default tenant only when it carries metadata.")
	Attribute("address_spaces", ArrayOf(AddressSpaceReservation), "Named address spaces.")
	Attribute("sources", ArrayOf(SourceRecord), "Live-source declarations of named spaces.")
	Attribute("site_mappings", ArrayOf(SiteMappingReservation), "Site IDs mapped by named spaces.")
	Attribute("subnet_pools", ArrayOf(SubnetPoolReservation), "Subnet pools of every space.")
	Attribute("service_addresses", ArrayOf(ServiceAddressReservation), "Service addresses.")
	Attribute("udp_ports", ArrayOf(UDPPortReservation), "UDP ports.", func() { Meta("struct:field:name", "UDPPorts") })
})

// importKinds are the kinds an import reports, in planning order.
//
//nolint:gochecknoglobals // shared enum of a design attribute; this is design source, not application state.
var importKinds = []any{
	"site_id", "tenant", "address_space", "source", "site_mapping", "subnet_pool", "service_address", "udp_port",
}

//nolint:gochecknoglobals // goa's DSL requires a package-level var per declared type/service/API; this is design source, not application state.
var ImportEntry = Type("ImportEntry", func() {
	Description("One source entry and what the import does, or would do, with it.")
	Attribute("kind", String, "Reservation kind.", func() { Enum(importKinds...) })
	Attribute("key", String, "Canonical key: a site ID, name, CIDR, address, or port.")
	Attribute("target", String, "Site, service, device, or source type; absent for a tenant or space.")
	Attribute("site", String, "Site of a UDP port.")
	spaceAttributes()
	Attribute("settings", MapOf(String, String), "Settings of a source.")
	Attribute("action", String, "What the import does with the entry.", func() {
		Enum("add", "unchanged", "update", "conflict")
	})
	Attribute("existing", String, "What the target holds that the entry was compared with.")
	Attribute("reason", String, "Why a conflict is one.")
	Required("kind", "key", "action")
})

//nolint:gochecknoglobals // goa's DSL requires a package-level var per declared type/service/API; this is design source, not application state.
var ImportKindCounts = Type("ImportKindCounts", func() {
	Description("The actions of one kind.")
	Attribute("kind", String, "Reservation kind.", func() { Enum(importKinds...) })
	Attribute("add", Int, "Entries added.")
	Attribute("unchanged", Int, "Entries the target already held as given.")
	Attribute("update", Int, "Entries whose metadata was merged.")
	Attribute("conflict", Int, "Entries the reserve rules refuse.")
	Required("kind", "add", "unchanged", "update", "conflict")
})

//nolint:gochecknoglobals // goa's DSL requires a package-level var per declared type/service/API; this is design source, not application state.
var ImportReport = Type("ImportReport", func() {
	Description("The outcome of an import, or of its plan.")
	Attribute("mode", String, "Whether the import required an empty target.", func() { Enum("empty", "merge") })
	Attribute("planned", Boolean, "Nothing was written because only a plan was asked.")
	Attribute("changed", Int, "Entries added or updated, or that a plan would add or update.")
	Attribute("counts", ArrayOf(ImportKindCounts), "Action counts, one row per kind in planning order.")
	Attribute("entries", ArrayOf(ImportEntry), "Source entries in planning order.")
	Attribute("refusal", String, "Why a plan would be refused; absent when it would apply.", func() {
		Enum("non_empty_target", "conflict")
	})
	Required("mode", "planned", "changed", "counts", "entries")
})

//nolint:gochecknoglobals // goa's DSL requires a package-level var per declared type/service/API; this is design source, not application state.
var ImportRefusal = Type("ImportRefusal", func() {
	Description("An import refused as a whole. Nothing was written.")
	ErrorName("name", String, "Error name: import_refused.")
	Attribute("message", String, "What refused the import, naming the first conflict when there is one.")
	Attribute("refusal", String, "Why the import was refused.", func() { Enum("non_empty_target", "conflict") })
	Attribute("conflict_count", Int, "Number of conflicting entries.")
	Required("name", "message", "refusal", "conflict_count")
})

func transferMethods() {
	Method("export_registry", func() {
		Description("Return every reservation of the registry. Every map must validate.")
		Payload(func() {
			tailnetAttribute()
			Required("tailnet")
		})
		Result(RegistryContents)
		HTTP(func() {
			GET("/tailnet/{tailnet}/ipam/export")
			Response(StatusOK)
		})
	})

	Method("import_registry", func() {
		Description("Apply reservations to the registry in one transaction: every entry, or none. " +
			"An import adds and updates, and never deletes.")
		Payload(func() {
			tailnetAttribute()
			Attribute("contents", RegistryContents, "Reservations to apply.")
			Attribute("merge", Boolean, "Add to a registry that holds reservations.", func() { Default(false) })
			Attribute("plan", Boolean, "Report what the import would do and write nothing.", func() {
				Default(false)
			})
			Required("tailnet", "contents")
		})
		Result(ImportReport)
		Error("invalid_input", func() {
			Description("A source entry is not one any reserve would accept.")
		})
		Error("import_refused", ImportRefusal, "The import was refused as a whole; nothing was written.")
		HTTP(func() {
			POST("/tailnet/{tailnet}/ipam/import")
			Response(StatusOK)
			Response("invalid_input", StatusBadRequest)
			Response("import_refused", StatusConflict)
		})
	})
}
