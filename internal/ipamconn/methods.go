package ipamconn

import (
	ipamclient "github.com/rshade/tsipam/gen/http/ipam/client"
	ipam "github.com/rshade/tsipam/gen/ipam"
)

// Methods returns the service's typed methods, each sent through client. A
// caller that wants the service interface rather than raw endpoints uses it.
func Methods(client *ipamclient.Client) *ipam.Client {
	return &ipam.Client{
		PlanEndpoint:                  client.Plan(),
		CheckPolicyEndpoint:           client.CheckPolicy(),
		ListHistoryEndpoint:           client.ListHistory(),
		ListTenantsEndpoint:           client.ListTenants(),
		ReserveTenantEndpoint:         client.ReserveTenant(),
		ReleaseTenantEndpoint:         client.ReleaseTenant(),
		ListSpacesEndpoint:            client.ListSpaces(),
		ReserveSpaceEndpoint:          client.ReserveSpace(),
		ReleaseSpaceEndpoint:          client.ReleaseSpace(),
		MapSpaceEndpoint:              client.MapSpace(),
		UnmapSpaceEndpoint:            client.UnmapSpace(),
		ListSourcesEndpoint:           client.ListSources(),
		AddSourceEndpoint:             client.AddSource(),
		RemoveSourceEndpoint:          client.RemoveSource(),
		ListSpaceObservationsEndpoint: client.ListSpaceObservations(),
		ExportRegistryEndpoint:        client.ExportRegistry(),
		ImportRegistryEndpoint:        client.ImportRegistry(),
		ListSiteIdsEndpoint:           client.ListSiteIds(),
		ReserveSiteIDEndpoint:         client.ReserveSiteID(),
		ReleaseSiteIDEndpoint:         client.ReleaseSiteID(),
		ListSubnetPoolsEndpoint:       client.ListSubnetPools(),
		ReserveSubnetPoolEndpoint:     client.ReserveSubnetPool(),
		AllocateSubnetPoolEndpoint:    client.AllocateSubnetPool(),
		ReleaseSubnetPoolEndpoint:     client.ReleaseSubnetPool(),
		ListServiceAddressesEndpoint:  client.ListServiceAddresses(),
		ReserveServiceAddressEndpoint: client.ReserveServiceAddress(),
		ReleaseServiceAddressEndpoint: client.ReleaseServiceAddress(),
		ListUDPPortsEndpoint:          client.ListUDPPorts(),
		ReserveUDPPortEndpoint:        client.ReserveUDPPort(),
		ReleaseUDPPortEndpoint:        client.ReleaseUDPPort(),
		UpdateSiteIDEndpoint:          client.UpdateSiteID(),
		UpdateSubnetPoolEndpoint:      client.UpdateSubnetPool(),
		UpdateServiceAddressEndpoint:  client.UpdateServiceAddress(),
		UpdateUDPPortEndpoint:         client.UpdateUDPPort(),
		UpdateTenantEndpoint:          client.UpdateTenant(),
		UpdateSpaceEndpoint:           client.UpdateSpace(),
	}
}
