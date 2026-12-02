package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/rshade/ax-go"
	"github.com/spf13/cobra"

	"github.com/rshade/tsacl/pkg/policycore/sanitize"

	ipamclient "github.com/rshade/tsipam/gen/http/ipam/client"
	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/registry/hujsonstore"
	"github.com/rshade/tsipam/internal/registrywire"
)

const (
	commandRegistryExport = commandRegistry + " export"
	commandRegistryImport = commandRegistry + " import"
	// stdinSource is the import source that reads standard input.
	stdinSource = "-"
	// exportFileMode keeps an exported registry private to its owner.
	exportFileMode = 0o600
)

type importFlags struct {
	merge, plan, dropUnknown bool
}

func newRegistryExportCommand(state *commandState) *cobra.Command {
	var tailnetFlag, outputPath string
	const short = "Write the registry as one canonical HuJSON document."
	cmd := &cobra.Command{
		Use:   "export",
		Short: short,
		Long: short + "\n\n" +
			"The document holds every reservation, tenants, spaces, site mappings, pool usage, and\n" +
			"source declarations included, in list order with canonical keys and no comments, so the\n" +
			"same reservations always export to the same bytes, whichever registry holds them.\n" +
			"Every map must be valid; an export is never partial.\n\n" +
			"Without --output, human mode writes the document itself and JSON mode wraps it in the\n" +
			"envelope's document field. A pipe or a redirect selects JSON, so pass --format human\n" +
			"for the bare document, or --output to write a file (mode 0600, replaced atomically).\n\n" +
			"--output replaces the file; with --dry-run nothing is written, and an --output that\n" +
			"names the registry being exported is refused.\n\n" +
			"Under --sanitize identity or strict the document holds placeholders: it is for\n" +
			"sharing, and cannot restore a registry.",
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return executeExport(cmd, state, tailnetFlag, outputPath)
		},
	}
	bindInputs(cmd)
	cmd.Flags().StringVar(&outputPath, "output", "", "write the document to this file instead of stdout")
	addRegistryFlags(cmd, &tailnetFlag)
	return cmd
}

func executeExport(cmd *cobra.Command, state *commandState, tailnetFlag, outputPath string) error {
	tailnet := resolveTailnetWithEnv(tailnetFlag, state.getenv)
	outputSanitizer, err := state.outputSanitizer(tailnet)
	if err != nil {
		return err
	}
	registerSweepValue(outputSanitizer, kindPath, outputPath)
	if err = refuseRegistryOutput(cmd, state, tailnet, outputPath); err != nil {
		return err
	}
	rehearsing := ax.DryRunFromContext(cmd.Context())
	return state.runRegistryCall(cmd, outputSanitizer,
		func(ctx context.Context, client *ipamclient.Client) (*outputEnvelope, error) {
			res, callErr := client.ExportRegistry()(ctx, &ipam.ExportRegistryPayload{Tailnet: tailnet})
			if callErr != nil {
				return nil, callErr
			}
			wire, ok := res.(*ipam.RegistryContents)
			if !ok {
				return nil, fmt.Errorf("unexpected export_registry result type %T", res)
			}
			contents, callErr := registrywire.FromWire(wire)
			if callErr != nil {
				return nil, callErr
			}
			document, callErr := renderExport(contents, outputSanitizer)
			if callErr != nil {
				return nil, callErr
			}
			if outputPath == "" {
				return exportEnvelope(tailnet, contents, string(document)), nil
			}
			if rehearsing {
				return exportFileEnvelope(tailnet, contents, outputPath, true), nil
			}
			if callErr = writeExportFile(outputPath, document); callErr != nil {
				return nil, &outputError{err: fmt.Errorf("writing %s: %w", outputPath, pathFreeError(callErr))}
			}
			return exportFileEnvelope(tailnet, contents, outputPath, false), nil
		})
}

// refuseRegistryOutput refuses an --output that is the selected registry's own
// file: replacing it with a document, a sanitized one above all, would destroy
// the registry, and would bypass its lock.
func refuseRegistryOutput(cmd *cobra.Command, state *commandState, tailnet, outputPath string) error {
	if outputPath == "" {
		return nil
	}
	target, err := state.registryTarget(cmd)
	if err != nil {
		return err
	}
	output := resolvedPath(outputPath)
	for _, location := range target.locations(tailnet) {
		if resolvedPath(location) == output {
			return invalidInput(
				fmt.Errorf("--output %s is the registry being exported; choose another file", outputPath),
			)
		}
	}
	return nil
}

// resolvedPath is path made absolute, with symlinks resolved when it exists.
func resolvedPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	if absolute, err := filepath.Abs(path); err == nil {
		return absolute
	}
	return filepath.Clean(path)
}

// pathFreeError keeps an OS error's operation and cause but not its path, which
// for a temporary file names the destination directory unredacted.
func pathFreeError(err error) error {
	if pathErr, ok := errors.AsType[*os.PathError](err); ok {
		return fmt.Errorf("%s: %w", pathErr.Op, pathErr.Err)
	}
	if linkErr, ok := errors.AsType[*os.LinkError](err); ok {
		return fmt.Errorf("%s: %w", linkErr.Op, linkErr.Err)
	}
	return err
}

// renderExport renders contents in the order of their real values, then
// replaces identities with placeholders, so the order reveals nothing.
func renderExport(contents registry.Contents, outputSanitizer *sanitize.Sanitizer) ([]byte, error) {
	document, err := hujsonstore.RenderDocument(contents)
	if err != nil {
		return nil, err
	}
	if outputSanitizer.Level() == sanitize.Off {
		return document, nil
	}
	return sanitizeDocument(document, outputSanitizer)
}

// writeExportFile writes through a temporary file in the destination's own
// directory, so no reader ever sees a partial document, and the file is private
// whatever was at path before.
func writeExportFile(path string, document []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer func() { _ = os.Remove(tempPath) }()
	err = errors.Join(temp.Chmod(exportFileMode), write(temp, document), temp.Sync())
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tempPath, path)
}

func write(writer io.Writer, data []byte) error {
	_, err := writer.Write(data)
	return err
}

func newRegistryImportCommand(state *commandState) *cobra.Command {
	var (
		tailnetFlag string
		flags       importFlags
		bound       inputs
	)
	const short = "Apply a HuJSON registry document to the registry in one transaction."
	cmd := &cobra.Command{
		Use:   "import <file>",
		Short: short,
		Long: short + "\n\n" +
			"The source is a file, or - for stdin. It must pass every rule the registry loader\n" +
			"applies, and each entry the rules of its reserve command. Every entry is applied, or\n" +
			"none is. An import adds and updates, and never deletes.\n\n" +
			"Without --merge the registry must hold no reservation; with it, an entry the reserve\n" +
			"rules refuse is a conflict and refuses the whole import. --plan, like --dry-run,\n" +
			"reports what the import would do and writes nothing. A refused import exits 1.\n\n" +
			"Comments and non-canonical key spellings are reported and not carried over. A\n" +
			"top-level key this version does not know refuses the import unless --drop-unknown\n" +
			"is given.",
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := bound.resolve(cmd, args)
			if err != nil {
				return err
			}
			return executeImport(cmd, state, tailnetFlag, args[0], flags)
		},
	}
	bound = bindInputs(cmd, importSourceInput())
	cmdFlags := cmd.Flags()
	cmdFlags.BoolVar(&flags.merge, "merge", false, "add to a registry that already holds reservations")
	cmdFlags.BoolVar(&flags.plan, "plan", false, "report what the import would do and write nothing")
	cmdFlags.BoolVar(&flags.dropUnknown, "drop-unknown", false, "import without top-level keys this version "+
		"does not know, instead of refusing")
	addRegistryFlags(cmd, &tailnetFlag)
	return cmd
}

func executeImport(cmd *cobra.Command, state *commandState, tailnetFlag, source string, flags importFlags) error {
	tailnet := resolveTailnetWithEnv(tailnetFlag, state.getenv)
	outputSanitizer, err := state.outputSanitizer(tailnet)
	if err != nil {
		return err
	}
	if source != stdinSource {
		registerSweepValue(outputSanitizer, kindPath, source)
	}
	raw, err := readImportSource(cmd, source)
	if err != nil {
		return err
	}
	// A loader error may echo any value of the source, before it validates.
	registerIdentities(outputSanitizer, hujsonstore.IdentitiesFromBytes(raw))
	contents, dropped, err := hujsonstore.ParseSourceDocument(raw)
	if err != nil {
		return invalidInput(fmt.Errorf("import source: %w", err))
	}
	// A reason names what the target holds, which no row of the report does.
	registerKnownIdentityInventory(cmd, state)
	plan := flags.plan || ax.DryRunFromContext(cmd.Context())
	unknown := len(dropped.UnknownKeys) > 0 && !flags.dropUnknown
	if unknown && !plan {
		return unknownKeysRefusal(dropped.UnknownKeys)
	}
	var refused *importRefusedError
	err = state.runRegistryCall(cmd, outputSanitizer,
		func(ctx context.Context, client *ipamclient.Client) (*outputEnvelope, error) {
			res, callErr := client.ImportRegistry()(ctx, &ipam.ImportRegistryPayload{
				Tailnet: tailnet, Contents: registrywire.ToWire(contents), Merge: flags.merge, Plan: plan,
			})
			if refusal, ok := errors.AsType[*ipam.ImportRefusal](callErr); ok {
				return nil, &importRefusedError{
					message: refusal.Message, refusal: refusal.Refusal, conflicts: refusal.ConflictCount,
				}
			}
			if callErr != nil {
				return nil, callErr
			}
			report, ok := res.(*ipam.ImportReport)
			if !ok || report == nil {
				return nil, fmt.Errorf("unexpected import_registry result type %T", res)
			}
			output := importEnvelope(tailnet, report, droppedOutput(dropped), unknown)
			refused = output.Import.refusedError()
			return output, nil
		})
	if err != nil {
		return err
	}
	if refused != nil {
		return refused
	}
	return nil
}

// readImportSource reads the source and refuses text that is not UTF-8, which
// JSON encoding would otherwise repair into a different document.
func readImportSource(cmd *cobra.Command, source string) ([]byte, error) {
	var (
		raw []byte
		err error
	)
	if source == stdinSource {
		raw, err = readAllCancelable(cmd.Context(), cmd.InOrStdin())
	} else {
		raw, err = os.ReadFile(source)
	}
	if errors.Is(err, context.Canceled) {
		return nil, err
	}
	if err != nil {
		return nil, invalidInput(fmt.Errorf("reading the import source: %w", pathFreeError(err)))
	}
	if !utf8.Valid(raw) {
		return nil, invalidInput(errors.New("the import source must be valid UTF-8"))
	}
	return raw, nil
}

// readAllCancelable reads to EOF, or until ctx ends. The read itself cannot be
// canceled, so an interrupted one is left behind for the process to take with it.
func readAllCancelable(ctx context.Context, reader io.Reader) ([]byte, error) {
	type read struct {
		data []byte
		err  error
	}
	done := make(chan read, 1)
	go func() {
		data, err := io.ReadAll(reader)
		done <- read{data: data, err: err}
	}()
	select {
	case result := <-done:
		return result.data, result.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func droppedOutput(dropped hujsonstore.Dropped) importDroppedOutput {
	out := importDroppedOutput{
		Comments: dropped.Comments, RawKeys: make([]rawKeyOutput, len(dropped.RawKeys)),
		UnknownKeys: append([]string{}, dropped.UnknownKeys...),
	}
	for i, key := range dropped.RawKeys {
		out.RawKeys[i] = rawKeyOutput{
			Tenant: key.Tenant, Space: key.Space,
			Kind: key.Kind.String(), Site: key.Site, Raw: key.Raw, Canonical: key.Canonical,
		}
	}
	return out
}

func unknownKeysRefusal(keys []string) *importRefusedError {
	return &importRefusedError{
		message: fmt.Sprintf(
			"import refused: the source holds top-level keys this version does not know: %s",
			strings.Join(keys, ", "),
		),
		refusal: string(registry.RefusalUnknownKeys),
	}
}
