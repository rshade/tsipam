package planner

import (
	"github.com/rshade/tsipam/internal/registry"
)

func compareSiteIDs(reserved map[string]registry.Entry, live map[string]evidence) []Entry {
	entries := make([]Entry, 0, len(reserved)+len(live))
	for key, reservation := range reserved {
		item, exists := live[key]
		state := ReservedOnly
		if exists {
			state = Matched
		}
		entries = append(entries, Entry{
			Kind: KindSiteID, Key: key, State: state, Expected: reservation.Site,
			Observed: item.owners, Routes: item.routes,
		})
	}
	for key, item := range live {
		if _, exists := reserved[key]; !exists {
			entries = append(entries, Entry{
				Kind: KindSiteID, Key: key, State: LiveOnly, Observed: item.owners, Routes: item.routes,
			})
		}
	}
	return entries
}

func compareServiceAddresses(reserved map[string]registry.ServiceEntry, live map[string][]string) []Entry {
	entries := make([]Entry, 0, len(reserved)+len(live))
	for key, reservation := range reserved {
		owners := sortedUnique(live[key])
		state := ReservedOnly
		if len(owners) > 0 {
			state = Conflict
			if len(owners) == 1 && owners[0] == reservation.Service {
				state = Matched
			}
		}
		entries = append(entries, Entry{
			Kind: KindServiceAddress, Key: key, State: state, Expected: reservation.Service, Observed: owners,
		})
	}
	for key, owners := range live {
		if _, exists := reserved[key]; !exists {
			entries = append(entries, Entry{Kind: KindServiceAddress, Key: key, State: LiveOnly, Observed: owners})
		}
	}
	return entries
}
