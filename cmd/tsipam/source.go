package main

import (
	"context"
	"fmt"

	"github.com/rshade/ax-go"
	"github.com/spf13/cobra"

	"github.com/rshade/tsacl/pkg/policycore/sanitize"

	ipamclient "github.com/rshade/tsipam/gen/http/ipam/client"
	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/registry"
	"github.com/rshade/tsipam/internal/sources"
)

// newSourceCommand groups the live-source commands. A source belongs to a
// named space of a tenant; --tenant selects the tenant.
func newSourceCommand(state *commandState) *cobra.Command {
	cmd := &cobra.Command{
		Use:   commandSource,
		Short: "Manage the read-only live sources of an address space.",
	}
	cmd.AddCommand(newSourceListCommand(state))
	cmd.AddCommand(newSourceAddCommand(state))
	cmd.AddCommand(newSourceRemoveCommand(state))
	return cmd
}

func newSourceListCommand(state *commandState) *cobra.Command {
	var (
		scope     scopeFlags
		spaceFlag string
	)
	// The space may come by position or by --space, never both.
	space := func(args []string) (string, error) {
		if len(args) == 0 {
			return spaceFlag, nil
		}
		if spaceFlag != "" {
			return "", mixedInputs("space")
		}
		return args[0], nil
	}
	cmd := newScopeLeafCommand(state, scopeLeaf{
		use:   "list [space]",
		short: "List source declarations, reading nothing but the registry.",
		scope: &scope,
		validate: func(sanitizer *sanitize.Sanitizer, args []string) error {
			if _, err := scope.resolveTenant(sanitizer); err != nil {
				return err
			}
			name, err := space(args)
			if err != nil || name == "" {
				return err
			}
			return registerAndValidate(sanitizer, kindSpace, name, spaceNameNormalizer(&scope))
		},
		call: func(ctx context.Context, client *ipamclient.Client, args []string, tailnet string) (*outputEnvelope, error) {
			name, err := space(args)
			if err != nil {
				return nil, err
			}
			payload := &ipam.ListSourcesPayload{
				Tailnet: tailnet, Tenant: optionalString(scope.tenant), Space: optionalString(name),
			}
			res, err := client.ListSources()(ctx, payload)
			if err != nil {
				return nil, err
			}
			records, ok := res.([]*ipam.SourceRecord)
			if !ok {
				return nil, fmt.Errorf("unexpected list_sources result type %T", res)
			}
			entries := make([]sourceOutput, len(records))
			for index, record := range records {
				entries[index] = sourceOutputFrom(record)
			}
			output := newOutput(commandSourceList, statusOK, fmt.Sprintf("listed %d source(s)", len(entries)), tailnet)
			output.Sources = &entries
			return output, nil
		},
	})
	cmd.Args = cobra.MaximumNArgs(1)
	addTenantFlag(cmd, &scope)
	cmd.Flags().StringVar(&spaceFlag, "space", "", "space name (instead of [space])")
	return cmd
}

func newSourceAddCommand(state *commandState) *cobra.Command {
	var (
		scope      scopeFlags
		sourceType string
		pairs      []string
	)
	cmd := newScopeLeafCommand(state, scopeLeaf{
		use:   "add <space> <name>",
		short: "Declare a read-only live source on a space; contacts nothing.",
		specs: []inputSpec{spaceInput(), sourceNameInput()},
		scope: &scope,
		validate: func(sanitizer *sanitize.Sanitizer, args []string) error {
			settings, err := sources.ParseSettings(pairs)
			registerSourceIdentities(sanitizer, args[1], sourceType, settings)
			if err != nil {
				return invalidInput(err)
			}
			if err = registerAndValidate(sanitizer, kindSpace, args[0], sourceSpaceNormalizer(&scope)); err != nil {
				return err
			}
			if _, err = registry.NormalizeSourceName(args[1]); err != nil {
				return err
			}
			return registry.ValidateSource(registry.SourceEntry{Type: sourceType, Settings: settings})
		},
		call: func(ctx context.Context, client *ipamclient.Client, args []string, tailnet string) (*outputEnvelope, error) {
			ref, err := registry.NormalizeSpaceRef(scope.tenant, args[0])
			if err != nil {
				return nil, err
			}
			settings, err := sources.ParseSettings(pairs)
			if err != nil {
				return nil, invalidInput(err)
			}
			res, err := client.AddSource()(ctx, &ipam.AddSourcePayload{
				DryRun: ax.DryRunFromContext(ctx), Tailnet: tailnet, Tenant: tenantPointer(ref), Space: ref.Name,
				Name: args[1], Type: sourceType, Settings: settings,
			})
			if err != nil {
				return nil, err
			}
			result, ok := res.(*ipam.AddSourceResult)
			if !ok {
				return nil, fmt.Errorf("unexpected add_source result type %T", res)
			}
			declared := sourceOutputFrom(result.Source)
			output := newOutput(commandSourceAdd, changedStatus(result.Changed), "", tailnet)
			output.Changed = &result.Changed
			output.Source = &declared
			output.messageBuilder = sourceAddMessage
			return output, nil
		},
	})
	addTenantFlag(cmd, &scope)
	cmd.Flags().StringVar(&sourceType, "type", "", "plugin type of the source, such as aws-vpc")
	cmd.Flags().StringArrayVar(&pairs, "set", nil,
		"a setting as key=value (repeatable); credentials are never settings")
	return cmd
}

func newSourceRemoveCommand(state *commandState) *cobra.Command {
	var scope scopeFlags
	cmd := newScopeLeafCommand(state, scopeLeaf{
		use:   "remove <space> <name>",
		short: "Remove a source declaration; the space's pools are unaffected.",
		specs: []inputSpec{spaceInput(), sourceNameInput()},
		scope: &scope,
		validate: func(sanitizer *sanitize.Sanitizer, args []string) error {
			registerSourceIdentities(sanitizer, args[1], "", nil)
			if err := registerAndValidate(sanitizer, kindSpace, args[0], sourceSpaceNormalizer(&scope)); err != nil {
				return err
			}
			_, err := registry.NormalizeSourceName(args[1])
			return err
		},
		normalize: spaceNameNormalizer(&scope),
		call: func(ctx context.Context, client *ipamclient.Client, args []string, tailnet string) (*outputEnvelope, error) {
			ref, err := registry.NormalizeSpaceRef(scope.tenant, args[0])
			if err != nil {
				return nil, err
			}
			res, err := client.RemoveSource()(ctx, &ipam.RemoveSourcePayload{
				DryRun: ax.DryRunFromContext(ctx), Tailnet: tailnet, Tenant: tenantPointer(ref), Space: ref.Name,
				Name: args[1],
			})
			if err != nil {
				return nil, err
			}
			result, ok := res.(*ipam.RemoveSourceResult)
			if !ok {
				return nil, fmt.Errorf("unexpected remove_source result type %T", res)
			}
			output := newOutput(commandSourceRemove, changedStatus(result.Changed), "", tailnet)
			output.Changed = &result.Changed
			output.Source = &sourceOutput{Tenant: stringValue(result.Tenant), Space: result.Space, Name: result.Name}
			output.messageBuilder = sourceRemoveMessage
			return output, nil
		},
	})
	addTenantFlag(cmd, &scope)
	return cmd
}

// sourceSpaceNormalizer refuses the default tenant's tailnet space, which
// declares no sources, before any approval question.
func sourceSpaceNormalizer(scope *scopeFlags) func(string) (string, error) {
	return func(name string) (string, error) {
		ref, err := registry.NormalizeSpaceRef(scope.tenant, name)
		if err != nil {
			return "", err
		}
		if ref.IsDefault() {
			return "", invalidInput(fmt.Errorf("space %q declares no sources; name a space of a tenant", name))
		}
		return name, nil
	}
}

// registerSourceIdentities registers a source name and its setting values for
// the error sweep before anything is validated, so that a refusal never echoes
// one. The enum and bool settings a type declares name nothing and are left visible.
func registerSourceIdentities(sanitizer *sanitize.Sanitizer, name, sourceType string, settings sources.Settings) {
	registerSweepValue(sanitizer, kindSource, name)
	for _, value := range registry.IdentitySettingValues(sourceType, settings) {
		registerSweepValue(sanitizer, kindSetting, value)
	}
}
