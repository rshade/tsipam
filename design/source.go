package design

import (
	. "goa.design/goa/v3/dsl" //nolint:staticcheck,revive // goa's DSL is designed for dot-import
)

//nolint:gochecknoglobals // goa's DSL requires a package-level var per declared type/service/API; this is design source, not application state.
var SourceRecord = Type("SourceRecord", func() {
	Description("A live-source declaration of a named address space.")
	tenantAttribute()
	Attribute("space", String, "Named address space that declares the source.")
	Attribute("name", String, "Source name, unique within its space.")
	Attribute("type", String, "Plugin type, such as aws-vpc.")
	Attribute("settings", MapOf(String, String), "Validated settings, by name.")
	Required("space", "name", "type", "settings")
})

//nolint:gochecknoglobals // goa's DSL requires a package-level var per declared type/service/API; this is design source, not application state.
var SpaceObservation = Type("SpaceObservation", func() {
	Description("One prefix a source of a space reports in use.")
	Attribute("source", String, "Source that reported it.")
	Attribute("prefix", String, "Canonical CIDR prefix.")
	Attribute("resource", String, "Provider resource that holds it, such as a VPC ID.")
	Required("source", "prefix", "resource")
})

func sourceErrors() {
	Error("source_credentials", func() {
		Description("A source to be read has no usable credentials.")
	})
	Error("source_failed", func() {
		Description("A source to be read failed, timed out, or returned malformed data.")
	})
}

func sourceErrorResponses() {
	Response("source_credentials", StatusFailedDependency)
	Response("source_failed", StatusBadGateway)
}

func sourceMethods() {
	Method("list_sources", func() {
		Description("List source declarations by tenant (the default first), then space, then name. " +
			"Reads nothing but the registry.")
		Payload(func() {
			tailnetAttribute()
			Attribute("tenant", String, "Limit the list to one tenant; every tenant when absent.")
			Attribute("space", String, "Limit the list to one space of the tenant.")
			Required("tailnet")
		})
		Result(ArrayOf(SourceRecord))
		Error("invalid_input", func() {
			Description("The tenant or space does not exist, or a value is invalid.")
		})
		HTTP(func() {
			GET("/tailnet/{tailnet}/ipam/sources")
			Param("tenant")
			Param("space")
			Response(StatusOK)
			Response("invalid_input", StatusBadRequest)
		})
	})

	Method("add_source", func() {
		Description("Declare a read-only live source on a named space. Validates the type and settings " +
			"and contacts nothing.")
		Payload(func() {
			tailnetAttribute()
			tenantAttribute()
			Attribute("space", String, "Named address space to declare the source on.")
			Attribute("name", String, "Source name, unique within its space.")
			Attribute("type", String, "Plugin type, such as aws-vpc.")
			Attribute("settings", MapOf(String, String), "Settings, by name.")
			dryRunAttribute()
			Required("tailnet", "space", "name", "type")
		})
		Result(func() {
			Attribute("source", SourceRecord, "The declaration as stored.")
			Attribute("changed", Boolean, "False when the same declaration was already present.")
			Required("source", "changed")
		})
		Error("invalid_input", func() {
			Description("The space does not exist or is the tailnet space, or the name, type, or settings are invalid.")
		})
		Error("collision", func() {
			Description("The name is declared in the space with another type or other settings.")
		})
		HTTP(func() {
			POST("/tailnet/{tailnet}/ipam/spaces/{space}/sources")
			Response(StatusOK)
			Response("invalid_input", StatusBadRequest)
			Response("collision", StatusConflict)
		})
	})

	Method("remove_source", func() {
		Description("Remove a source declaration. The space's pools are unaffected.")
		Payload(func() {
			tailnetAttribute()
			tenantAttribute()
			Attribute("space", String, "Named address space that declares the source.")
			Attribute("name", String, "Source to remove.")
			ifMatchAttribute()
			dryRunAttribute()
			Required("tailnet", "space", "name")
		})
		Result(func() {
			tenantAttribute()
			Attribute("space", String, "Named address space.")
			Attribute("name", String, "Source name.")
			Attribute("changed", Boolean, "False when the space did not declare the source.")
			Required("space", "name", "changed")
		})
		Error("invalid_input", func() {
			Description("The space does not exist or is the tailnet space, or the name is invalid.")
		})
		staleError()
		HTTP(func() {
			DELETE("/tailnet/{tailnet}/ipam/spaces/{space}/sources/{name}")
			Param("tenant")
			Param("dry_run")
			Param("if_match")
			Response(StatusOK)
			Response("invalid_input", StatusBadRequest)
			Response("stale", StatusPreconditionFailed)
		})
	})

	observationsMethod()
}

func observationsMethod() {
	Method("list_space_observations", func() {
		Description("Read every source of a space and return the prefixes they report, ordered by prefix, " +
			"then source, then resource.")
		Payload(func() {
			tailnetAttribute()
			tenantAttribute()
			Attribute("space", String, "Named address space whose sources to read.")
			Required("tailnet", "space")
		})
		Result(ArrayOf(SpaceObservation))
		Error("invalid_input", func() {
			Description("The tenant or space does not exist, or a value is invalid.")
		})
		sourceErrors()
		HTTP(func() {
			GET("/tailnet/{tailnet}/ipam/spaces/{space}/observations")
			Param("tenant")
			Response(StatusOK)
			Response("invalid_input", StatusBadRequest)
			sourceErrorResponses()
		})
	})
}
