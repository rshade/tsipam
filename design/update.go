package design

import (
	. "goa.design/goa/v3/dsl" //nolint:staticcheck,revive // goa's DSL is designed for dot-import
)

// ifMatchAttribute declares the optional precondition every update and removal
// takes: the fingerprint of the stored entry the caller read.
func ifMatchAttribute() {
	Attribute("if_match", String,
		"Fingerprint of the entry the caller read. When it differs from the stored entry, "+
			"the call fails with stale and writes nothing. Absent means no precondition.")
}

// staleError declares the error a precondition that no longer holds returns.
func staleError() {
	Error("stale", func() {
		Description("The entry changed since the caller read it, so if_match no longer matches.")
	})
}

// clearAttribute declares the metadata fields an update removes.
func clearAttribute() {
	Attribute("clear", ArrayOf(String),
		"Metadata fields to remove: owner, description, ticket, or reserved_at. "+
			"A field may not also be set in the same call.")
}

func updateMetadataResult() {
	reservationMetadataAttributes()
}

func updateMethods() {
	updateSiteIDMethod()
	updateSubnetPoolMethod()
	updateServiceAddressMethod()
	updateUDPPortMethod()
	updateTenantMethod()
	updateSpaceMethod()
}

func updateErrors(what string) {
	Error("invalid_input", func() {
		Description(what + " does not exist, nothing is asked to change, or a value is invalid.")
	})
	staleError()
}

func updateSiteIDMethod() {
	Method("update_site_id", func() {
		Description("Change a reserved site ID's metadata, its site, or both, without releasing it.")
		Payload(func() {
			tailnetAttribute()
			Attribute("id", String, "4via6 site ID to update.")
			Attribute("new_site", String, "Site to reassign the ID to; the stored site when absent.")
			reservationMetadataAttributes()
			clearAttribute()
			ifMatchAttribute()
			dryRunAttribute()
			Required("tailnet", "id")
		})
		Result(func() {
			Attribute("id", String, "Canonical site ID.")
			Attribute("site", String, "Site the ID is reserved for after the update.")
			Attribute("changed", Boolean, "False when the update changed nothing.")
			updateMetadataResult()
			Required("id", "site", "changed")
		})
		Error("collision", func() {
			Description("An address space maps the ID, so its site cannot change.")
		})
		updateErrors("The ID")
		HTTP(func() {
			PATCH("/tailnet/{tailnet}/ipam/site-ids/{id}")
			Response(StatusOK)
			Response("invalid_input", StatusBadRequest)
			Response("collision", StatusConflict)
			Response("stale", StatusPreconditionFailed)
		})
	})
}

func updateSubnetPoolMethod() {
	Method("update_subnet_pool", func() {
		Description("Change a subnet pool's owner, description, usage, or reservation time. " +
			"A pool keeps its site and its ticket: moving one is a release and a reserve.")
		Payload(func() {
			tailnetAttribute()
			Attribute("cidr", String, "Canonical IPv4 or IPv6 CIDR prefix to update.", func() {
				Meta("struct:field:name", "CIDR")
			})
			spaceAttributes()
			usageInputAttribute()
			Attribute("owner", String, "Operator or team that owns this reservation.")
			Attribute("description", String, "Free-text description of why this address space is reserved.")
			Attribute("reserved_at", String, "RFC 3339 timestamp this reservation's metadata was recorded.", func() {
				Format(FormatDateTime)
			})
			clearAttribute()
			ifMatchAttribute()
			dryRunAttribute()
			Required("tailnet", "cidr")
		})
		Result(func() {
			Attribute("cidr", String, "Canonical subnet CIDR.", func() {
				Meta("struct:field:name", "CIDR")
			})
			Attribute("site", String, "Site the pool is reserved for.")
			Attribute("changed", Boolean, "False when the update changed nothing.")
			spaceAttributes()
			usageAttribute()
			mappingsAttribute()
			reservationMetadataAttributes()
			Required("cidr", "site", "changed")
		})
		updateErrors("The tenant, space, or pool")
		HTTP(func() {
			// cidr is in the body: a CIDR contains "/" and cannot be a path segment.
			PATCH("/tailnet/{tailnet}/ipam/subnet-pools")
			Response(StatusOK)
			Response("invalid_input", StatusBadRequest)
			Response("stale", StatusPreconditionFailed)
		})
	})
}

func updateServiceAddressMethod() {
	Method("update_service_address", func() {
		Description("Change a reserved Service address's metadata, its service, or both, without releasing it.")
		Payload(func() {
			tailnetAttribute()
			Attribute("address", String, "Bare IPv4 host or exact IPv4 /32 prefix to update.")
			Attribute("new_service", String, "Service to reassign the address to; the stored service when absent.")
			reservationMetadataAttributes()
			clearAttribute()
			ifMatchAttribute()
			dryRunAttribute()
			Required("tailnet", "address")
		})
		Result(func() {
			Attribute("address", String, "Canonical bare IPv4 host address.")
			Attribute("service", String, "Service the address is reserved for after the update.")
			Attribute("changed", Boolean, "False when the update changed nothing.")
			updateMetadataResult()
			Required("address", "service", "changed")
		})
		updateErrors("The address")
		HTTP(func() {
			PATCH("/tailnet/{tailnet}/ipam/service-addresses")
			Response(StatusOK)
			Response("invalid_input", StatusBadRequest)
			Response("stale", StatusPreconditionFailed)
		})
	})
}

func updateUDPPortMethod() {
	Method("update_udp_port", func() {
		Description("Change the device a reserved UDP port belongs to. The site is half the key and does not change.")
		Payload(func() {
			tailnetAttribute()
			Attribute("site", String, "Site/firewall-boundary label containing the reservation.")
			Attribute("port", String, "Decimal UDP listen port to update, 1024-65535.")
			Attribute("new_device", String, "Device to reassign the port to.")
			ifMatchAttribute()
			dryRunAttribute()
			Required("tailnet", "site", "port", "new_device")
		})
		Result(func() {
			Attribute("site", String, "Canonical site label.")
			Attribute("port", String, "Canonical decimal UDP port.")
			Attribute("device", String, "Device the port belongs to after the update.")
			Attribute("changed", Boolean, "False when the port already belonged to the device.")
			Required("site", "port", "device", "changed")
		})
		updateErrors("The port")
		HTTP(func() {
			PATCH("/tailnet/{tailnet}/ipam/udp-ports")
			Response(StatusOK)
			Response("invalid_input", StatusBadRequest)
			Response("stale", StatusPreconditionFailed)
		})
	})
}

func updateTenantMethod() {
	Method("update_tenant", func() {
		Description("Change a tenant's metadata. The default tenant cannot be updated.")
		Payload(func() {
			tailnetAttribute()
			Attribute("name", String, "Tenant to update.")
			reservationMetadataAttributes()
			clearAttribute()
			ifMatchAttribute()
			dryRunAttribute()
			Required("tailnet", "name")
		})
		Result(func() {
			Attribute("name", String, "Tenant name.")
			Attribute("changed", Boolean, "False when the update changed nothing.")
			updateMetadataResult()
			Required("name", "changed")
		})
		updateErrors("The tenant")
		HTTP(func() {
			PATCH("/tailnet/{tailnet}/ipam/tenants")
			Response(StatusOK)
			Response("invalid_input", StatusBadRequest)
			Response("stale", StatusPreconditionFailed)
		})
	})
}

func updateSpaceMethod() {
	Method("update_space", func() {
		Description("Change a named address space's metadata. The tailnet space cannot be updated.")
		Payload(func() {
			tailnetAttribute()
			tenantAttribute()
			Attribute("space", String, "Address space to update.")
			reservationMetadataAttributes()
			clearAttribute()
			ifMatchAttribute()
			dryRunAttribute()
			Required("tailnet", "space")
		})
		Result(func() {
			spaceAttributes()
			Attribute("changed", Boolean, "False when the update changed nothing.")
			updateMetadataResult()
			Required("space", "changed")
		})
		updateErrors("The tenant or space")
		HTTP(func() {
			PATCH("/tailnet/{tailnet}/ipam/spaces")
			Response(StatusOK)
			Response("invalid_input", StatusBadRequest)
			Response("stale", StatusPreconditionFailed)
		})
	})
}
