package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// transferRegistry is a hand-edited file: comments, a raw key spelling, and
// every kind of reservation.
const transferRegistry = `{
	// sites
	"siteIDs": {"01": "hq", "3": {"site": "Boston", "owner": "netops"}},
	"subnetPools": {"10.0.0.0/24": "hq"},
	"serviceAddresses": {"100.100.100.7": "svc:payments"},
	"udpPorts": {"hq": {"41642": "fw01"}},
	"tenants": {
		"acme": {"owner": "netops", "addressSpaces": {"corp": {
			"sites": {"3": "Boston"},
			"subnetPools": {"10.1.0.0/16": {"site": "plant", "usage": "external"}},
			"sources": {"use1": {"type": "aws-vpc", "settings": {"region": "us-east-1"}}},
		}}},
		"globex": {"addressSpaces": {"corp": {"subnetPools": {"10.1.0.0/16": "Chicago"}}}},
	},
}
`

// transferRun is one run of the CLI.
type transferRun struct {
	code           int
	stdout, stderr string
}

// runTransfer runs args with stdin, adding --registry-dir dir unless args
// select a registry themselves.
func runTransfer(t *testing.T, dir, stdin string, args ...string) transferRun {
	t.Helper()
	if !slices.Contains(args, "--registry") {
		args = append(args, "--registry-dir", dir)
	}
	var stdout, stderr bytes.Buffer
	code := invocation{
		args: args, getenv: emptyEnvironment, stdin: strings.NewReader(stdin), stdout: &stdout, stderr: &stderr,
	}.run(t.Context())
	return transferRun{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

func registryDirWith(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	if content != "" {
		writeAggregateRegistry(t, dir, localTailnet, content)
	}
	return dir
}

func exportDocument(t *testing.T, dir string, args ...string) string {
	t.Helper()
	run := runTransfer(t, dir, "", append([]string{commandRegistry, "export", "--format", formatHuman}, args...)...)
	if run.code != exitOK {
		t.Fatalf("export: exit %d: %s", run.code, run.stderr)
	}
	return run.stdout
}

func TestExportWritesTheCanonicalDocument(t *testing.T) {
	t.Parallel()
	document := exportDocument(t, registryDirWith(t, transferRegistry))
	assertGolden(t, "transfer/export.hujson", []byte(document))
	if strings.Contains(document, "//") || strings.Contains(document, `"01"`) {
		t.Errorf("document kept a comment or a raw key:\n%s", document)
	}
}

func TestExportEnvelope(t *testing.T) {
	t.Parallel()
	dir := registryDirWith(t, transferRegistry)
	run := runTransfer(t, dir, "", commandRegistry, "export", "--format", formatJSON)
	if run.code != exitOK {
		t.Fatalf("exit %d: %s", run.code, run.stderr)
	}
	assertGolden(t, "transfer/export.golden.json", []byte(maskRun(t, run.stdout)))
	var data outputEnvelope
	if err := decodeData([]byte(run.stdout), &data); err != nil {
		t.Fatal(err)
	}
	if data.Document == nil || *data.Document != exportDocument(t, dir) {
		t.Errorf("document = %v, want the human export", data.Document)
	}
	want := transferCountsOutput{
		SiteIDs: 2, Tenants: 2, AddressSpaces: 2, SiteMappings: 1, Sources: 1, SubnetPools: 3,
		ServiceAddresses: 1, UDPPorts: 1,
	}
	if data.Counts == nil || *data.Counts != want {
		t.Errorf("counts = %+v, want %+v", data.Counts, want)
	}
}

func TestExportToAFile(t *testing.T) {
	t.Parallel()
	dir := registryDirWith(t, transferRegistry)
	path := filepath.Join(t.TempDir(), "snapshot.hujson")
	if err := os.WriteFile(path, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := runTransfer(t, dir, "", commandRegistry, "export", "--output", path, "--format", formatJSON)
	if run.code != exitOK {
		t.Fatalf("exit %d: %s", run.code, run.stderr)
	}
	var data outputEnvelope
	if err := decodeData([]byte(run.stdout), &data); err != nil {
		t.Fatal(err)
	}
	if data.Document != nil || data.Counts == nil || !strings.Contains(data.Message, path) {
		t.Errorf("summary = %+v, want counts and the path, and no document", data)
	}
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(written) != exportDocument(t, dir) {
		t.Errorf("file =\n%s\nwant the document", written)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != exportFileMode {
		t.Errorf("mode = %v, %v; want %v", info.Mode().Perm(), err, os.FileMode(exportFileMode))
	}
}

func TestExportFileFailureLeavesNothing(t *testing.T) {
	t.Parallel()
	dir := registryDirWith(t, transferRegistry)
	out := t.TempDir()
	target := filepath.Join(out, "snapshot.hujson")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	run := runTransfer(t, dir, "", commandRegistry, "export", "--output", target)
	if failure := decodeFailure(t, run.stderr); run.code != exitUsage || failure.ErrorCode != codeOutputFailed ||
		run.stdout != "" {
		t.Errorf("run = %+v, want %s", run, codeOutputFailed)
	}
	if left, err := os.ReadDir(out); err != nil || len(left) != 1 {
		t.Errorf("the output directory holds %v, %v; want only the directory in the way", left, err)
	}
}

func TestExportRefusesAnIncompleteRegistry(t *testing.T) {
	t.Parallel()
	for name, content := range map[string]string{
		"missing":        "",
		"malformed map":  `{"siteIDs": {"1": "hq"}, "udpPorts": []}`,
		"invalid tenant": `{"tenants": {"acme": {"addressSpaces": {"corp": {"subnetPools": {"10.0.0.1/8": "x"}}}}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			run := runTransfer(t, registryDirWith(t, content), "", commandRegistry, "export")
			if run.code != exitUsage || run.stdout != "" {
				t.Errorf("run = %+v, want exit %d and empty stdout", run, exitUsage)
			}
		})
	}
}

// importDecoded returns an import run's report, failing unless it exited want.
func importDecoded(t *testing.T, run transferRun, want int) *importOutput {
	t.Helper()
	if run.code != want {
		t.Fatalf("exit %d, want %d: %s", run.code, want, run.stderr)
	}
	var data outputEnvelope
	if err := decodeData([]byte(run.stdout), &data); err != nil {
		t.Fatal(err)
	}
	if data.Import == nil {
		t.Fatalf("no import report: %s", run.stdout)
	}
	return data.Import
}

func writeSource(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "source.hujson")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestImportIntoAnEmptyRegistry(t *testing.T) {
	t.Parallel()
	source := exportDocument(t, registryDirWith(t, transferRegistry))
	target := t.TempDir()
	run := runTransfer(t, target, "", commandRegistry, "import", writeSource(t, source))
	report := importDecoded(t, run, exitOK)
	var data outputEnvelope
	if err := decodeData([]byte(run.stdout), &data); err != nil {
		t.Fatal(err)
	}
	if data.Status != statusOK || report.Mode != "empty" || report.Planned || report.Changed != 13 {
		t.Errorf("status %s, report %+v; want 13 entries applied", data.Status, report)
	}
	if got := exportDocument(t, target); got != source {
		t.Errorf("re-export =\n%s\nwant\n%s", got, source)
	}
}

func TestImportFromStdin(t *testing.T) {
	t.Parallel()
	source := exportDocument(t, registryDirWith(t, transferRegistry))
	target := t.TempDir()
	importDecoded(t, runTransfer(t, target, source, commandRegistry, "import", stdinSource), exitOK)
	if got := exportDocument(t, target); got != source {
		t.Errorf("re-export =\n%s\nwant\n%s", got, source)
	}
}

func TestImportReportsWhatItDrops(t *testing.T) {
	t.Parallel()
	source := writeSource(t, "{\n\t// sites\n\t\"siteIDs\": {\"007\": \"hq\"},\n\t\"tenants\": {\"acme\": {}},\n}\n")
	report := importDecoded(t, runTransfer(t, t.TempDir(), "", commandRegistry, "import", source), exitOK)
	dropped := report.Dropped
	if !dropped.Comments || len(dropped.UnknownKeys) != 0 || len(dropped.RawKeys) != 1 ||
		dropped.RawKeys[0].Raw != "007" || dropped.RawKeys[0].Canonical != "7" {
		t.Errorf("dropped = %+v, want the comment and raw key 007, and tenants known", dropped)
	}
}

func TestImportMergeOfNothingNew(t *testing.T) {
	t.Parallel()
	dir := registryDirWith(t, transferRegistry)
	source := writeSource(t, exportDocument(t, dir))
	run := runTransfer(t, dir, "", commandRegistry, "import", source, "--merge")
	report := importDecoded(t, run, exitOK)
	var data outputEnvelope
	if err := decodeData([]byte(run.stdout), &data); err != nil {
		t.Fatal(err)
	}
	if data.Status != statusNoChanges || report.Changed != 0 {
		t.Errorf("status %s, changed %d; want no_changes", data.Status, report.Changed)
	}
}

// importRefusals are sources that each refuse the whole import for one reason,
// against transferRegistry.
func importRefusals() map[string]struct {
	source string
	extra  []string
} {
	return map[string]struct {
		source string
		extra  []string
	}{
		"non_empty_target": {source: `{"siteIDs": {"9": "nine"}}`},
		"conflict":         {source: `{"siteIDs": {"3": "Chicago"}}`, extra: []string{"--merge"}},
		"unknown_keys":     {source: `{"vlanPools": {"10": "hq"}}`, extra: []string{"--merge"}},
	}
}

func TestImportRefusalWritesNothing(t *testing.T) {
	t.Parallel()
	for refusal, test := range importRefusals() {
		t.Run(refusal, func(t *testing.T) {
			t.Parallel()
			dir := registryDirWith(t, transferRegistry)
			before := directoryFiles(t, dir)
			args := slices.Concat([]string{commandRegistry, "import", writeSource(t, test.source)}, test.extra)
			run := runTransfer(t, dir, "", args...)
			failure := decodeFailure(t, run.stderr)
			if run.code != exitFailure || run.stdout != "" || failure.ErrorCode != codeImportRefused ||
				failure.Context[contextRefusal] != refusal {
				t.Errorf("run = %+v, failure %+v; want %s refused for %s", run, failure, codeImportRefused, refusal)
			}
			if after := directoryFiles(t, dir); !slicesEqualMaps(before, after) {
				t.Errorf("the registry changed: %v", after)
			}
		})
	}
}

func TestRefusedPlanKeepsItsReport(t *testing.T) {
	t.Parallel()
	for refusal, test := range importRefusals() {
		for _, mode := range []string{"--plan", "--dry-run"} {
			t.Run(refusal+mode, func(t *testing.T) {
				t.Parallel()
				dir := registryDirWith(t, transferRegistry)
				before := directoryFiles(t, dir)
				args := slices.Concat(
					[]string{commandRegistry, "import", writeSource(t, test.source), mode},
					test.extra,
				)
				run := runTransfer(t, dir, "", args...)
				report := importDecoded(t, run, exitFailure)
				failure := decodeFailure(t, run.stderr)
				if report.Refusal != refusal || !report.Planned || failure.ErrorCode != codeImportRefused {
					t.Errorf("report %+v, failure %+v; want a plan refused for %s", report, failure, refusal)
				}
				if after := directoryFiles(t, dir); !slicesEqualMaps(before, after) {
					t.Errorf("the registry changed: %v", after)
				}
			})
		}
	}
}

func TestPlanEqualsDryRun(t *testing.T) {
	t.Parallel()
	dir := registryDirWith(t, transferRegistry)
	source := writeSource(t, `{"siteIDs": {"9": "nine", "3": "Boston"}}`)
	data := map[string]json.RawMessage{}
	for _, mode := range []string{"--plan", "--dry-run"} {
		run := runTransfer(t, dir, "", commandRegistry, "import", source, "--merge", mode)
		document, err := decodeDocument([]byte(run.stdout))
		if err != nil || run.code != exitOK {
			t.Fatalf("%s: exit %d, %v: %s", mode, run.code, err, run.stderr)
		}
		data[mode] = document.Data
	}
	if string(data["--plan"]) != string(data["--dry-run"]) {
		t.Errorf("plan %s, dry run %s", data["--plan"], data["--dry-run"])
	}
}

func TestImportSourceByFlag(t *testing.T) {
	t.Parallel()
	source := writeSource(t, `{"siteIDs": {"9": "nine"}}`)
	byPosition := runTransfer(t, t.TempDir(), "", commandRegistry, "import", source, "--format", formatHuman)
	byFlag := runTransfer(t, t.TempDir(), "", commandRegistry, "import", "--source", source, "--format", formatHuman)
	if byPosition.code != exitOK || byFlag.code != byPosition.code || byFlag.stdout != byPosition.stdout {
		t.Errorf("by flag %+v, by position %+v", byFlag, byPosition)
	}
}

func TestImportRefusesAnInvalidSource(t *testing.T) {
	t.Parallel()
	for name, content := range map[string]string{
		"host bits":    `{"subnetPools": {"10.0.0.1/24": "hq"}}`,
		"not UTF-8":    "{\"siteIDs\": {\"1\": \"\xff\"}}",
		"not a record": `[]`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			run := runTransfer(t, t.TempDir(), "", commandRegistry, "import", writeSource(t, content))
			if failure := decodeFailure(t, run.stderr); run.code != exitUsage || run.stdout != "" ||
				failure.ErrorCode != codeValidationError {
				t.Errorf("run = %+v, want %s", run, codeValidationError)
			}
		})
	}
}

// A HuJSON registry moves into SQLite and back out unchanged.
func TestExportImportAcrossBackends(t *testing.T) {
	t.Parallel()
	first := exportDocument(t, registryDirWith(t, transferRegistry))
	database := "sqlite://" + filepath.Join(t.TempDir(), "tsipam.db")
	importDecoded(t, runTransfer(t, "", "", commandRegistry, "import", writeSource(t, first), "--registry", database),
		exitOK)
	second := exportDocument(t, "", "--registry", database)
	if second != first {
		t.Errorf("sqlite export =\n%s\nwant\n%s", second, first)
	}
}

func slicesEqualMaps(left, right map[string]string) bool {
	if len(left) != len(right) {
		return false
	}
	for key, value := range left {
		if other, ok := right[key]; !ok || other != value {
			return false
		}
	}
	return true
}

func TestExportDryRunWritesNoFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "snapshot.hujson")
	run := runTransfer(t, registryDirWith(t, transferRegistry), "",
		commandRegistry, "export", "--output", path, "--dry-run", "--format", formatHuman)
	if run.code != exitOK || !strings.HasPrefix(run.stdout, "dry run: would export 13 reservation(s)") {
		t.Errorf("run = %+v, want a rehearsal", run)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("a rehearsal wrote %s: %v", path, err)
	}
}

// An export to the registry's own file would replace the registry with a
// document, perhaps a sanitized one, behind the store's back.
func TestExportRefusesTheRegistryFile(t *testing.T) {
	t.Parallel()
	dir := registryDirWith(t, transferRegistry)
	path := writeAggregateRegistry(t, dir, localTailnet, transferRegistry)
	for _, output := range []string{path, filepath.Join(dir, ".", filepath.Base(path))} {
		run := runTransfer(t, dir, "", commandRegistry, "export", "--output", output, "--sanitize", "identity")
		if failure := decodeFailure(t, run.stderr); run.code != exitUsage || failure.ErrorCode != codeValidationError {
			t.Errorf("--output %s: run = %+v, want %s", output, run, codeValidationError)
		}
	}
	other := filepath.Join(dir, "staging.ipam.hujson")
	run := runTransfer(t, dir, "", commandRegistry, "export", "--output", other)
	if failure := decodeFailure(t, run.stderr); run.code != exitUsage || failure.ErrorCode != codeValidationError {
		t.Errorf("--output %s: run = %+v, want %s", other, run, codeValidationError)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != transferRegistry {
		t.Errorf("the registry changed: %s, %v", raw, err)
	}
}

// A file named like a registry, but outside the registry's directory, is just
// a file.
func TestExportWritesARegistryNameElsewhere(t *testing.T) {
	t.Parallel()
	output := filepath.Join(t.TempDir(), localTailnet+".ipam.hujson")
	run := runTransfer(t, registryDirWith(t, transferRegistry), "", commandRegistry, "export", "--output", output)
	if run.code != exitOK {
		t.Fatalf("run = %+v", run)
	}
	if _, err := os.Stat(output); err != nil {
		t.Errorf("no file at %s: %v", output, err)
	}
}

func TestReadAllCancelableEndsWithItsContext(t *testing.T) {
	t.Parallel()
	reader, writer := io.Pipe()
	t.Cleanup(func() { _ = writer.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := readAllCancelable(ctx, reader); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled from a read that never ends", err)
	}
}

// A refusal names its conflicts in words: one entry, or many.
func TestRefusalCountsConflictsInWords(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]string{
		`{"siteIDs": {"3": "Chicago"}}`:              "(conflict): 1 conflicting entry\n",
		`{"siteIDs": {"3": "Chicago", "01": "lab"}}`: "(conflict): 2 conflicting entries\n",
	} {
		run := runTransfer(t, registryDirWith(t, transferRegistry), "",
			commandRegistry, "import", writeSource(t, source), "--merge", "--plan", "--format", formatHuman)
		first, _, _ := strings.Cut(run.stdout, "\n")
		if run.code != exitFailure || !strings.HasSuffix(first+"\n", want) {
			t.Errorf("run = %+v, want a first line ending %q", run, want)
		}
	}
}
