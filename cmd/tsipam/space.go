package main

import (
	"context"
	"fmt"
	"net/netip"
	"strings"

	"github.com/rshade/ax-go"
	"github.com/spf13/cobra"

	"github.com/rshade/tsacl/pkg/policycore/sanitize"

	ipamclient "github.com/rshade/tsipam/gen/http/ipam/client"
	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/addrplan"
	"github.com/rshade/tsipam/internal/registry"
)

// spaceNoun names a space in an outcome message, with its tenant when it has one.
func spaceNoun(o *outputEnvelope) string {
	if o.Tenant == "" {
		return fmt.Sprintf("space %q", o.Space)
	}
	return fmt.Sprintf("space %q of tenant %q", o.Space, o.Tenant)
}

func spaceReserveMessage(o *outputEnvelope) string {
	return outcomeMessage(o, "reserved", "reserve", spaceNoun(o), spaceNoun(o)+" already reserved")
}

func spaceReleaseMessage(o *outputEnvelope) string {
	return outcomeMessage(o, "released", "release", spaceNoun(o), spaceNoun(o)+" was not reserved")
}

func spaceMapMessage(o *outputEnvelope) string {
	return outcomeMessage(o, "mapped", "map",
		fmt.Sprintf("site ID %s for %q%s", o.ID, o.Site, o.phrase()),
		fmt.Sprintf("site ID %s for %q already mapped%s", o.ID, o.Site, o.phrase()))
}

func spaceUnmapMessage(o *outputEnvelope) string {
	return outcomeMessage(o, "unmapped", "unmap",
		fmt.Sprintf("site ID %s%s", o.ID, o.phrase()),
		fmt.Sprintf("site ID %s was not mapped%s", o.ID, o.phrase()))
}

// newSpaceCommand groups the address-space commands. A space belongs to a
// tenant; --tenant selects it, and the default tenant holds the tailnet space.
func newSpaceCommand(state *commandState) *cobra.Command {
	cmd := &cobra.Command{
		Use:   commandSpace,
		Short: "Manage the address spaces of a tenant.",
	}
	cmd.AddCommand(newSpaceListCommand(state))
	cmd.AddCommand(newSpaceReserveCommand(state))
	cmd.AddCommand(newSpaceReleaseCommand(state))
	cmd.AddCommand(newSpaceMapCommand(state))
	cmd.AddCommand(newSpaceUnmapCommand(state))
	return cmd
}

func newSpaceListCommand(state *commandState) *cobra.Command {
	var scope scopeFlags
	cmd := newScopeLeafCommand(state, scopeLeaf{
		use:      commandList,
		short:    "List the named address spaces of a tenant.",
		scope:    &scope,
		validate: tenantNameValidator(&scope),
		call: func(ctx context.Context, client *ipamclient.Client, _ []string, tailnet string) (*outputEnvelope, error) {
			res, err := client.ListSpaces()(ctx, &ipam.ListSpacesPayload{
				Tailnet: tailnet, Tenant: tenantPointer(registry.SpaceRef{Tenant: scope.tenant}),
			})
			if err != nil {
				return nil, err
			}
			entries, ok := res.([]*ipam.SpaceRecord)
			if !ok {
				return nil, fmt.Errorf("unexpected list_spaces result type %T", res)
			}
			outputEntries := make([]spaceOutput, len(entries))
			for index, entry := range entries {
				outputEntries[index] = spaceOutput{
					Tenant: stringValue(entry.Tenant), Name: entry.Name, PoolCount: entry.PoolCount,
					Mappings: spaceMappingsFrom(entry.Mappings),
					reservationMetadataOutput: metadataOutputFrom(
						entry.Owner, entry.Description, entry.Ticket, entry.ReservedAt,
					),
				}
			}
			output := newOutput(
				commandSpaceList, statusOK, fmt.Sprintf("listed %d space(s)", len(entries)), tailnet,
			)
			output.Spaces = &outputEntries
			return output, nil
		},
	})
	addTenantFlag(cmd, &scope)
	return cmd
}

func newSpaceReserveCommand(state *commandState) *cobra.Command {
	var scope scopeFlags
	var metadataFlags reservationMetadataFlags
	cmd := newScopeLeafCommand(state, scopeLeaf{
		use:      "reserve <space>",
		short:    "Reserve a named address space in a tenant.",
		specs:    []inputSpec{spaceInput()},
		scope:    &scope,
		metadata: &metadataFlags,
		validate: spaceNameValidator(&scope),
		call: func(ctx context.Context, client *ipamclient.Client, args []string, tailnet string) (*outputEnvelope, error) {
			ref, err := registry.NormalizeSpaceRef(scope.tenant, args[0])
			if err != nil {
				return nil, err
			}
			owner, description, ticket, reservedAt := metadataFlags.asPointers()
			res, err := client.ReserveSpace()(ctx, &ipam.ReserveSpacePayload{
				DryRun: ax.DryRunFromContext(ctx), Tailnet: tailnet, Tenant: tenantPointer(ref), Space: ref.Name,
				Owner: owner, Description: description, Ticket: ticket, ReservedAt: reservedAt,
			})
			if err != nil {
				return nil, err
			}
			result, ok := res.(*ipam.ReserveSpaceResult)
			if !ok {
				return nil, fmt.Errorf("unexpected reserve_space result type %T", res)
			}
			output := newOutput(commandSpaceReserve, changedStatus(result.Changed), "", tailnet)
			output.Changed = &result.Changed
			output.scopeOutput = scopeFrom(result.Tenant, &result.Space)
			output.reservationMetadataOutput = metadataOutputFrom(
				result.Owner, result.Description, result.Ticket, result.ReservedAt,
			)
			output.messageBuilder = spaceReserveMessage
			return output, nil
		},
	})
	addTenantFlag(cmd, &scope)
	addMetadataFlags(cmd, &metadataFlags)
	return cmd
}

func newSpaceReleaseCommand(state *commandState) *cobra.Command {
	var scope scopeFlags
	cmd := newScopeLeafCommand(state, scopeLeaf{
		use:       "release <space>",
		short:     "Release an empty, unmapped address space.",
		specs:     []inputSpec{spaceInput()},
		scope:     &scope,
		validate:  spaceNameValidator(&scope),
		normalize: spaceNameNormalizer(&scope),
		call: func(ctx context.Context, client *ipamclient.Client, args []string, tailnet string) (*outputEnvelope, error) {
			ref, err := registry.NormalizeSpaceRef(scope.tenant, args[0])
			if err != nil {
				return nil, err
			}
			res, err := client.ReleaseSpace()(ctx, &ipam.ReleaseSpacePayload{
				DryRun: ax.DryRunFromContext(ctx), Tailnet: tailnet, Tenant: tenantPointer(ref), Space: ref.Name,
			})
			if err != nil {
				return nil, err
			}
			result, ok := res.(*ipam.ReleaseSpaceResult)
			if !ok {
				return nil, fmt.Errorf("unexpected release_space result type %T", res)
			}
			output := newOutput(commandSpaceRelease, changedStatus(result.Changed), "", tailnet)
			output.Changed = &result.Changed
			output.scopeOutput = scopeFrom(result.Tenant, &result.Space)
			output.messageBuilder = spaceReleaseMessage
			return output, nil
		},
	})
	addTenantFlag(cmd, &scope)
	return cmd
}

func newSpaceMapCommand(state *commandState) *cobra.Command {
	var scope scopeFlags
	var site string
	cmd := newScopeLeafCommand(state, scopeLeaf{
		use:      "map <space> <site-id>",
		short:    "Map a reserved 4via6 site ID to a site of a space.",
		specs:    []inputSpec{spaceInput(), siteIDInput()},
		scope:    &scope,
		validate: siteSpaceValidator(&scope, &site),
		call: func(ctx context.Context, client *ipamclient.Client, args []string, tailnet string) (*outputEnvelope, error) {
			ref, err := registry.NormalizeSpaceRef(scope.tenant, args[0])
			if err != nil {
				return nil, err
			}
			res, err := client.MapSpace()(ctx, &ipam.MapSpacePayload{
				DryRun: ax.DryRunFromContext(ctx), Tailnet: tailnet, Tenant: tenantPointer(ref), Space: ref.Name,
				SiteID: args[1], Site: optionalString(site),
			})
			if err != nil {
				return nil, err
			}
			result, ok := res.(*ipam.MapSpaceResult)
			if !ok {
				return nil, fmt.Errorf("unexpected map_space result type %T", res)
			}
			output := newOutput(commandSpaceMap, changedStatus(result.Changed), "", tailnet)
			output.Changed = &result.Changed
			output.ID = result.SiteID
			output.Site = result.Site
			output.scopeOutput = scopeFrom(result.Tenant, &result.Space)
			output.messageBuilder = spaceMapMessage
			return output, nil
		},
	})
	addTenantFlag(cmd, &scope)
	cmd.Flags().StringVar(&site, "site", "",
		"site label to bind the site ID to (default: the site the ID is reserved for)")
	return cmd
}

func newSpaceUnmapCommand(state *commandState) *cobra.Command {
	var scope scopeFlags
	cmd := newScopeLeafCommand(state, scopeLeaf{
		use:       "unmap <space> <site-id>",
		short:     "Remove a site ID's mapping from a space.",
		specs:     []inputSpec{spaceInput(), siteIDInput()},
		scope:     &scope,
		validate:  siteSpaceValidator(&scope, nil),
		normalize: spaceNameNormalizer(&scope),
		call: func(ctx context.Context, client *ipamclient.Client, args []string, tailnet string) (*outputEnvelope, error) {
			ref, err := registry.NormalizeSpaceRef(scope.tenant, args[0])
			if err != nil {
				return nil, err
			}
			res, err := client.UnmapSpace()(ctx, &ipam.UnmapSpacePayload{
				DryRun: ax.DryRunFromContext(ctx), Tailnet: tailnet, Tenant: tenantPointer(ref), Space: ref.Name,
				SiteID: args[1],
			})
			if err != nil {
				return nil, err
			}
			result, ok := res.(*ipam.UnmapSpaceResult)
			if !ok {
				return nil, fmt.Errorf("unexpected unmap_space result type %T", res)
			}
			output := newOutput(commandSpaceUnmap, changedStatus(result.Changed), "", tailnet)
			output.Changed = &result.Changed
			output.ID = result.SiteID
			output.scopeOutput = scopeFrom(result.Tenant, &result.Space)
			output.messageBuilder = spaceUnmapMessage
			return output, nil
		},
	})
	addTenantFlag(cmd, &scope)
	return cmd
}

// scopeLeafCall is the registry call of one tenant or space leaf.
type scopeLeafCall func(
	ctx context.Context, client *ipamclient.Client, args []string, tailnet string,
) (*outputEnvelope, error)

// scopeLeaf describes one leaf of the tenant or space group. validate registers
// the caller's values for the error sweep and checks them before any approval
// question or registry call; normalize checks the first positional value before
// a removal is approved.
type scopeLeaf struct {
	use, short string
	specs      []inputSpec
	scope      *scopeFlags
	metadata   *reservationMetadataFlags
	validate   func(sanitizer *sanitize.Sanitizer, args []string) error
	normalize  func(string) (string, error)
	call       scopeLeafCall
}

// newScopeLeafCommand is the tenant and space analogue of newSiteIDLeafCommand:
// one RunE registers the selection and the positional values before anything
// can fail, then runs the call.
func newScopeLeafCommand(state *commandState, leaf scopeLeaf) *cobra.Command {
	var tailnetFlag string
	var bound inputs
	cmd := &cobra.Command{
		Use:           leaf.use,
		Short:         leaf.short,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := bound.resolve(cmd, args)
			if err != nil {
				return err
			}
			tailnet := resolveTailnetWithEnv(tailnetFlag, state.getenv)
			outputSanitizer, err := state.outputSanitizer(tailnet)
			if err != nil {
				return err
			}
			if leaf.scope != nil {
				leaf.scope.register(outputSanitizer)
			}
			if leaf.validate != nil {
				if err = leaf.validate(outputSanitizer, args); err != nil {
					return err
				}
			}
			if leaf.metadata != nil && leaf.metadata.owner != "" {
				registerSweepValue(outputSanitizer, kindOwner, leaf.metadata.owner)
			}
			if err = state.approve(cmd, args, leaf.normalize); err != nil {
				return err
			}
			return state.runRegistryCall(cmd, outputSanitizer,
				func(ctx context.Context, client *ipamclient.Client) (*outputEnvelope, error) {
					return leaf.call(ctx, client, args, tailnet)
				})
		},
	}
	bound = bindInputs(cmd, leaf.specs...)
	addRegistryFlags(cmd, &tailnetFlag)
	return cmd
}

// tenantNameValidator checks only the --tenant selection, for a list.
func tenantNameValidator(scope *scopeFlags) func(*sanitize.Sanitizer, []string) error {
	return func(sanitizer *sanitize.Sanitizer, _ []string) error {
		_, err := scope.resolveTenant(sanitizer)
		return err
	}
}

// spaceNameValidator checks the positional space name against the selected tenant.
func spaceNameValidator(scope *scopeFlags) func(*sanitize.Sanitizer, []string) error {
	return func(sanitizer *sanitize.Sanitizer, args []string) error {
		return registerAndValidate(sanitizer, kindSpace, args[0], spaceNameNormalizer(scope))
	}
}

// siteSpaceValidator checks the space and the site ID, and the --site label
// when site is non-nil.
func siteSpaceValidator(scope *scopeFlags, site *string) func(*sanitize.Sanitizer, []string) error {
	return func(sanitizer *sanitize.Sanitizer, args []string) error {
		if err := registerAndValidate(sanitizer, kindSpace, args[0], spaceNameNormalizer(scope)); err != nil {
			return err
		}
		if networkKey(strings.TrimSpace(args[1])) {
			registerSweepValue(sanitizer, kindCIDR, strings.TrimSpace(args[1]))
		}
		if err := registerAndValidate(sanitizer, kindSiteID, args[1], normalizeSiteIDArg); err != nil {
			return err
		}
		if site == nil || *site == "" {
			return nil
		}
		return registerAndValidate(sanitizer, kindSite, *site, registry.NormalizeSiteName)
	}
}

// spaceNameNormalizer validates a space name as the selected tenant would
// hold it. It returns the name unchanged, because only the error matters to
// callers that check it.
func spaceNameNormalizer(scope *scopeFlags) func(string) (string, error) {
	return func(name string) (string, error) {
		if _, err := registry.NormalizeSpaceRef(scope.tenant, name); err != nil {
			return "", err
		}
		return name, nil
	}
}

// normalizeSiteIDArg reads a site ID given as a decimal integer or as the 4via6
// prefix that encodes one. A bare value is always decimal.
func normalizeSiteIDArg(value string) (string, error) {
	prefix, err := netip.ParsePrefix(strings.TrimSpace(value))
	if err != nil {
		return registry.NormalizeSiteID(value)
	}
	id, _, ok := addrplan.Decode(prefix)
	if !ok {
		return "", invalidInput(fmt.Errorf("%q is not a 4via6 prefix", value))
	}
	return id, nil
}

func spaceMappingsFrom(mappings []*ipam.SpaceMapping) []spaceMappingOutput {
	out := make([]spaceMappingOutput, len(mappings))
	for index, mapping := range mappings {
		out[index] = spaceMappingOutput{SiteID: mapping.SiteID, Site: mapping.Site, PoolCount: mapping.PoolCount}
	}
	return out
}
