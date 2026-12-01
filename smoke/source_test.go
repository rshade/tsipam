//go:build smoke

package smoke_test

import (
	"testing"
)

type sourceRow struct {
	Tenant   string            `json:"tenant"`
	Space    string            `json:"space"`
	Name     string            `json:"name"`
	Type     string            `json:"type"`
	Settings map[string]string `json:"settings"`
}

// TestSourceCommandsOnEveryBackend runs the README's source examples, and an
// --only that names no sourced space, against a file and a SQLite registry.
// --only needs no Tailscale variable when it leaves the tailnet out.
func TestSourceCommandsOnEveryBackend(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{"file", "sqlite"} {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			w := &spaceWalk{t: t, url: registryURL(t, backend)}
			w.ok("tenant reserve acme", "tenant", "reserve", "acme")
			w.ok("space reserve prod", "space", "reserve", "prod", "--tenant", "acme")

			var rows []sourceRow
			w.ok("source list empty", "source", "list").field(t, "sources", &rows)
			if rows == nil || len(rows) != 0 {
				t.Fatalf("sources = %#v, want an empty array", rows)
			}

			assertChanged(t, w.ok("source add", "source", "add", "prod", "use1", "--tenant", "acme",
				"--type", "aws-vpc", "--set", "region=us-east-1"), true)
			w.ok("source list", "source", "list", "--tenant", "acme").field(t, "sources", &rows)
			if len(rows) != 1 || rows[0].Name != "use1" || rows[0].Type != "aws-vpc" ||
				rows[0].Settings["region"] != "us-east-1" || rows[0].Tenant != "acme" {
				t.Errorf("sources = %+v, want use1 of acme", rows)
			}

			w.refuse("check --only an unsourced space", exitInvalid, "validation_error",
				"check", "--only", "acme/absent")

			assertChanged(t, w.ok("source remove", "source", "remove", "prod", "use1", "--tenant", "acme", "--yes"), true)
		})
	}
}
