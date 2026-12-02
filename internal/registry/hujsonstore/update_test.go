package hujsonstore_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/registry/hujsonstore"
)

// updatedFile runs update against a registry file that holds text and returns
// the file afterward.
func updatedFile(t *testing.T, text string, update func(*registry.Ledger) error) string {
	t.Helper()
	dir := t.TempDir()
	const tailnet = "example.ts.net"
	path := filepath.Join(dir, tailnet+".ipam.hujson")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := update(registry.NewLedger(hujsonstore.New(dir, nil), nil)); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

const commentedEntries = `{
	// Sites of the lab.
	"siteIDs": {
		// Headquarters.
		"1": {
			// Who asked for it.
			"site": "hq",
			"owner": "alice",
		},
		"2": "branch",
	},
}
`

// TestUpdateRewritesTheEntryItNames pins what the registry reference says: an
// update rewrites the entry it names, so a comment inside it is dropped, while a
// comment above its key stays.
func TestUpdateRewritesTheEntryItNames(t *testing.T) {
	t.Parallel()
	const tailnet = "example.ts.net"
	got := updatedFile(t, commentedEntries, func(led *registry.Ledger) error {
		_, _, err := led.UpdateSiteID(context.Background(), tailnet, "1", registry.SiteIDChange{
			Metadata: registry.MetadataChange{
				Set: registry.ReservationMetadata{Ticket: "T-1", ReservedAt: "2026-03-01T12:00:00Z"},
			},
		}, "")
		return err
	})
	const want = `{
	// Sites of the lab.
	"siteIDs": {
		// Headquarters.
		"1": {
			"site":       "hq",
			"owner":      "alice",
			"ticket":     "T-1",
			"reservedAt": "2026-03-01T12:00:00Z",
		},
		"2": "branch",
	},
}
`
	if got != want {
		t.Errorf("file after the update:\n%s\nwant:\n%s", got, want)
	}
}

func TestClearingTheLastFieldRestoresABareString(t *testing.T) {
	t.Parallel()
	const tailnet = "example.ts.net"
	got := updatedFile(t, commentedEntries, func(led *registry.Ledger) error {
		_, _, err := led.UpdateSiteID(context.Background(), tailnet, "1", registry.SiteIDChange{
			Metadata: registry.MetadataChange{Clear: []registry.MetadataField{registry.FieldOwner}},
		}, "")
		return err
	})
	const want = `{
	// Sites of the lab.
	"siteIDs": {
		// Headquarters.
		"1": "hq",
		"2": "branch",
	},
}
`
	if got != want {
		t.Errorf("file after the update:\n%s\nwant:\n%s", got, want)
	}
}
