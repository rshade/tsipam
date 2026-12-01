package backend_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/registry/hujsonstore"
	"github.com/rshade/tsipam/internal/registry/sqlitestore"
	"github.com/rshade/tsipam/internal/registry/storetest"
)

const transferTailnet = "example.ts.net"

// transferFixtures are hand-edited registry files: comments, raw key
// spellings, and every kind of reservation.
func transferFixtures() map[string]string {
	return map[string]string{
		"flat": `{
	// Sites
	"siteIDs": {"007": {"site": "hq", "owner": "netops", "reservedAt": "2026-01-02T03:04:05Z"}, "2": "branch"},
	"subnetPools": {
		"10.0.0.0/24": "hq",
		" 2001:db8::/48": {"site": "branch", "ticket": "NET-1"},
		"10.9.0.0/16": {"site": "plant", "usage": "external"},
	},
	"serviceAddresses": {"100.64.0.9/32": "web", "100.64.0.10": {"service": "svc:db", "description": "primary"}},
	"udpPorts": {"hq": {"41641": "router-1", "5000": "router-2"}, "branch": {"41641": "router-3"}},
}`,
		"two tenants share a space name": `{
	"tenants": {
		"globex": {"addressSpaces": {"corp": {"subnetPools": {"10.1.0.0/16": "Chicago"}}}},
		"acme": {"owner": "netops", "addressSpaces": {"corp": {"subnetPools": {"10.1.0.0/16": "Boston"}}}},
	},
}`,
		"site mapping": `{
	"siteIDs": {"3": "Boston"},
	"tenants": {"acme": {"addressSpaces": {"corp": {
		"sites": {"03": "Boston"},
		"subnetPools": {"10.1.0.0/16": "Boston", "10.50.0.0/16": {"site": "plant", "usage": "external"}},
	}}}},
}`,
		"sources and the default tenant": `{
	"tenants": {
		"default": {"addressSpaces": {"lab": {"subnetPools": {"10.7.0.0/16": "lab"}}}},
		"acme": {"addressSpaces": {"corp": {"sources": {
			"use1": {"type": "aws-vpc", "settings": {"region": "us-east-1"}},
			"usw2": {"type": "aws-vpc", "settings": {"region": "us-west-2", "resource": "subnet"}},
		}}}},
	},
}`,
	}
}

// For every fixture, the rendered export of a file registry survives being
// parsed, imported into an empty registry of each backend, exported, and
// rendered again, byte for byte.
func TestExportRoundTripsThroughEveryBackend(t *testing.T) {
	t.Parallel()
	for name, fixture := range transferFixtures() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			first := renderedExport(t, fileWith(t, fixture))
			for backendName, store := range map[string]registry.Store{
				"memory": storetest.NewMemStore(),
				"file":   hujsonstore.New(t.TempDir(), nil),
				"sqlite": sqliteStore(t),
			} {
				source, _, err := hujsonstore.ParseSourceDocument(first)
				if err != nil {
					t.Fatalf("parsing the export: %v", err)
				}
				if _, err = registry.NewLedger(store, nil).Import(
					context.Background(), transferTailnet, source, false,
				); err != nil {
					t.Fatalf("%s: Import: %v", backendName, err)
				}
				if again := renderedExport(t, store); !bytes.Equal(again, first) {
					t.Errorf("%s: second export =\n%s\nwant\n%s", backendName, again, first)
				}
			}
		})
	}
}

func fileWith(t *testing.T, document string) registry.Store {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(hujsonstore.Path(dir, transferTailnet), []byte(document), 0o600); err != nil {
		t.Fatal(err)
	}
	return hujsonstore.New(dir, nil)
}

func sqliteStore(t *testing.T) registry.Store {
	t.Helper()
	store, err := sqlitestore.Open(filepath.Join(t.TempDir(), "tsipam.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return store
}

func renderedExport(t *testing.T, store registry.Store) []byte {
	t.Helper()
	contents, err := registry.NewLedger(store, nil).Export(context.Background(), transferTailnet)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	rendered, err := hujsonstore.RenderDocument(contents)
	if err != nil {
		t.Fatalf("RenderDocument: %v", err)
	}
	return rendered
}
