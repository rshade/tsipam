//go:build smoke

package smoke_test

import (
	"path/filepath"
	"testing"
)

// TestRegistryTransferExamples runs the README's export and merge-import
// examples and checks what they print.
func TestRegistryTransferExamples(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	local := []string{flagRegistryDir, dir}
	staging := []string{flagRegistryDir, dir, flagTailnet, "staging"}

	expect(t, run(t, nil, append([]string{"site-id", "reserve", "1", "hq-vpc"}, local...)...), exitOK)
	exported := run(t, nil, append([]string{"registry", "export", "--format", "human"}, local...)...)
	expect(t, exported, exitOK)
	if want := "{\"siteIDs\": {\n\t\"1\": \"hq-vpc\"\n}}\n"; exported.stdout != want {
		t.Errorf("export = %q, want %q", exported.stdout, want)
	}

	snapshot := filepath.Join(t.TempDir(), "snapshot.hujson")
	written := run(t, nil, append([]string{"registry", "export", "--output", snapshot}, local...)...)
	expect(t, written, exitOK)
	expect(t, run(t, nil, append([]string{"site-id", "reserve", "2", "branch-office"}, staging...)...), exitOK)
	imported := run(t, nil, append([]string{"registry", "import", snapshot, "--merge"}, staging...)...)
	expect(t, imported, exitOK)
	if want := "imported 1 entry (1 added, 0 updated; 0 unchanged)\nadd\tsite_id\t1\thq-vpc\n"; imported.stdout != want {
		t.Errorf("import = %q, want %q", imported.stdout, want)
	}

	refused := run(t, nil, append([]string{"registry", "import", snapshot}, staging...)...)
	expect(t, refused, exitRefused)
}
