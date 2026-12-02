package design

import (
	. "goa.design/goa/v3/dsl" //nolint:staticcheck,revive // goa's DSL is designed for dot-import
)

func tenantAttribute() {
	Attribute("tenant", String, "Tenant that owns the space; absent for the default tenant.")
}

// spaceAttributes declare which address space a payload or result is about.
// Both are absent for the default tenant's tailnet space.
func spaceAttributes() {
	tenantAttribute()
	Attribute("space", String, "Named address space; absent for the tailnet space.")
}

func usageAttribute() {
	Attribute("usage", String, "Set to external when no tailnet route may use the pool.")
}

func usageInputAttribute() {
	Attribute("usage", String, "routed or external; an absent usage keeps the stored one.")
}

func mappingsAttribute() {
	Attribute("mappings", ArrayOf(ViaMapping), "4via6 identities, ordered by site ID.")
}

func tailnetAttribute() {
	Attribute("tailnet", String, "Routing/storage key for the registry.")
}

//nolint:gochecknoglobals // goa's DSL requires a package-level var per declared type/service/API; this is design source, not application state.
var ViaMapping = Type("ViaMapping", func() {
	Description("The 4via6 identity of an IPv4 prefix at one site. It is derived, never stored.")
	Attribute("label", String, "4via6:<site ID>:<site>:<CIDR>.")
	Attribute("site_id", String, "Decimal site ID.", func() { Meta("struct:field:name", "SiteID") })
	Attribute("site", String, "Site the ID is bound to.")
	Attribute("cidr", String, "IPv4 prefix.", func() { Meta("struct:field:name", "CIDR") })
	Attribute("route", String, "Via prefix that encodes the site ID and CIDR.")
	Required("label", "site_id", "site", "cidr", "route")
})

//nolint:gochecknoglobals // goa's DSL requires a package-level var per declared type/service/API; this is design source, not application state.
var TenantRecord = Type("TenantRecord", func() {
	Description("A tenant of the registry.")
	Attribute("name", String, "Tenant name.")
	Attribute("space_count", Int, "Number of named address spaces.")
	reservationMetadataAttributes()
	Required("name", "space_count")
})

//nolint:gochecknoglobals // goa's DSL requires a package-level var per declared type/service/API; this is design source, not application state.
var SpaceMapping = Type("SpaceMapping", func() {
	Description("A site ID a space maps, and the site its routes serve.")
	Attribute("site_id", String, "Decimal site ID.", func() { Meta("struct:field:name", "SiteID") })
	Attribute("site", String, "Site the ID is bound to.")
	Attribute("pool_count", Int, "Number of the site's IPv4 pools in the space.")
	Required("site_id", "site", "pool_count")
})

//nolint:gochecknoglobals // goa's DSL requires a package-level var per declared type/service/API; this is design source, not application state.
var SpaceRecord = Type("SpaceRecord", func() {
	Description("A named address space of one tenant.")
	tenantAttribute()
	Attribute("name", String, "Space name.")
	Attribute("pool_count", Int, "Number of subnet pools.")
	Attribute("mappings", ArrayOf(SpaceMapping), "Mapped site IDs in numeric order.")
	reservationMetadataAttributes()
	Required("name", "pool_count", "mappings")
})

func tenantMethods() {
	Method("list_tenants", func() {
		Description("List the default tenant, then the others by name.")
		Payload(func() {
			tailnetAttribute()
			Required("tailnet")
		})
		Result(ArrayOf(TenantRecord))
		HTTP(func() {
			GET("/tailnet/{tailnet}/ipam/tenants")
			Response(StatusOK)
		})
	})

	Method("reserve_tenant", func() {
		Payload(func() {
			tailnetAttribute()
			Attribute("name", String, "Tenant to add.")
			reservationMetadataAttributes()
			dryRunAttribute()
			Required("tailnet", "name")
		})
		Result(func() {
			Attribute("name", String, "Tenant name.")
			Attribute("changed", Boolean, "False when the tenant and its metadata were already present.")
			reservationMetadataAttributes()
			Required("name", "changed")
		})
		Error("collision", func() {
			Description("name differs only in case from an existing tenant.")
		})
		Error("invalid_input", func() {
			Description("name or metadata is invalid.")
		})
		HTTP(func() {
			POST("/tailnet/{tailnet}/ipam/tenants")
			Response(StatusOK)
			Response("invalid_input", StatusBadRequest)
			Response("collision", StatusConflict)
		})
	})

	Method("release_tenant", func() {
		Payload(func() {
			tailnetAttribute()
			Attribute("name", String, "Tenant to remove.")
			ifMatchAttribute()
			dryRunAttribute()
			Required("tailnet", "name")
		})
		Result(func() {
			Attribute("name", String, "Tenant name.")
			Attribute("changed", Boolean, "False when the tenant was not present.")
			Required("name", "changed")
		})
		Error("collision", func() {
			Description("The tenant has address spaces.")
		})
		Error("invalid_input", func() {
			Description("name is invalid.")
		})
		staleError()
		HTTP(func() {
			// name is a query parameter because an invalid one may contain a slash.
			DELETE("/tailnet/{tailnet}/ipam/tenants")
			Param("name")
			Param("dry_run")
			Param("if_match")
			Response(StatusOK)
			Response("invalid_input", StatusBadRequest)
			Response("stale", StatusPreconditionFailed)
			Response("collision", StatusConflict)
		})
	})
}

func spaceMethods() {
	Method("list_spaces", func() {
		Description("List the named address spaces of one tenant by name.")
		Payload(func() {
			tailnetAttribute()
			tenantAttribute()
			Required("tailnet")
		})
		Result(ArrayOf(SpaceRecord))
		Error("invalid_input", func() {
			Description("The tenant does not exist or its name is invalid.")
		})
		HTTP(func() {
			GET("/tailnet/{tailnet}/ipam/spaces")
			Param("tenant")
			Response(StatusOK)
			Response("invalid_input", StatusBadRequest)
		})
	})

	Method("reserve_space", func() {
		Payload(func() {
			tailnetAttribute()
			tenantAttribute()
			Attribute("space", String, "Address space to add.")
			reservationMetadataAttributes()
			dryRunAttribute()
			Required("tailnet", "space")
		})
		Result(func() {
			spaceAttributes()
			Attribute("changed", Boolean, "False when the space and its metadata were already present.")
			reservationMetadataAttributes()
			Required("space", "changed")
		})
		Error("collision", func() {
			Description("space differs only in case from an existing space of the tenant.")
		})
		Error("invalid_input", func() {
			Description("The tenant does not exist, or the space name or metadata is invalid.")
		})
		HTTP(func() {
			POST("/tailnet/{tailnet}/ipam/spaces")
			Response(StatusOK)
			Response("invalid_input", StatusBadRequest)
			Response("collision", StatusConflict)
		})
	})

	Method("release_space", func() {
		Payload(func() {
			tailnetAttribute()
			tenantAttribute()
			Attribute("space", String, "Address space to remove.")
			ifMatchAttribute()
			dryRunAttribute()
			Required("tailnet", "space")
		})
		Result(func() {
			spaceAttributes()
			Attribute("changed", Boolean, "False when the space was not present.")
			Required("space", "changed")
		})
		Error("collision", func() {
			Description("The space holds a pool or maps a site ID.")
		})
		Error("invalid_input", func() {
			Description("The tenant does not exist or the space name is invalid.")
		})
		staleError()
		HTTP(func() {
			DELETE("/tailnet/{tailnet}/ipam/spaces")
			Param("tenant")
			Param("space")
			Param("dry_run")
			Param("if_match")
			Response(StatusOK)
			Response("invalid_input", StatusBadRequest)
			Response("stale", StatusPreconditionFailed)
			Response("collision", StatusConflict)
		})
	})

	mapSpaceMethod()
	unmapSpaceMethod()
}

func mapSpaceMethod() {
	Method("map_space", func() {
		Description("Bind a reserved site ID to one site of a space.")
		Payload(func() {
			tailnetAttribute()
			tenantAttribute()
			Attribute("space", String, "Address space to map the site ID in.")
			Attribute("site_id", String, "Decimal site ID, or a 4via6 prefix that encodes one.", func() {
				Meta("struct:field:name", "SiteID")
			})
			Attribute("site", String, "Site to bind; the site the ID is reserved for when absent.")
			dryRunAttribute()
			Required("tailnet", "space", "site_id")
		})
		Result(func() {
			spaceAttributes()
			Attribute("site_id", String, "Decimal site ID.", func() { Meta("struct:field:name", "SiteID") })
			Attribute("site", String, "Site the ID is bound to.")
			Attribute("changed", Boolean, "False when the ID was already bound to the site in the space.")
			Required("space", "site_id", "site", "changed")
		})
		Error("collision", func() {
			Description("The site ID is mapped elsewhere or to another site.")
		})
		Error("invalid_input", func() {
			Description("The tenant or space does not exist, the site ID is not reserved, or a value is invalid.")
		})
		HTTP(func() {
			POST("/tailnet/{tailnet}/ipam/spaces/mappings")
			Response(StatusOK)
			Response("invalid_input", StatusBadRequest)
			Response("collision", StatusConflict)
		})
	})
}

func unmapSpaceMethod() {
	Method("unmap_space", func() {
		Description("Remove a site ID's mapping, keeping its reservation and the space's pools.")
		Payload(func() {
			tailnetAttribute()
			tenantAttribute()
			Attribute("space", String, "Address space that maps the site ID.")
			Attribute("site_id", String, "Decimal site ID, or a 4via6 prefix that encodes one.", func() {
				Meta("struct:field:name", "SiteID")
			})
			ifMatchAttribute()
			dryRunAttribute()
			Required("tailnet", "space", "site_id")
		})
		Result(func() {
			spaceAttributes()
			Attribute("site_id", String, "Decimal site ID.", func() { Meta("struct:field:name", "SiteID") })
			Attribute("changed", Boolean, "False when the space did not map the site ID.")
			Required("space", "site_id", "changed")
		})
		Error("invalid_input", func() {
			Description("The tenant or space does not exist, or the site ID is invalid.")
		})
		staleError()
		HTTP(func() {
			// site_id is a query parameter because a via prefix contains a slash.
			DELETE("/tailnet/{tailnet}/ipam/spaces/mappings")
			Param("tenant")
			Param("space")
			Param("site_id")
			Param("dry_run")
			Param("if_match")
			Response(StatusOK)
			Response("invalid_input", StatusBadRequest)
			Response("stale", StatusPreconditionFailed)
		})
	})
}
