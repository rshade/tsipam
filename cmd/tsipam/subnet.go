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
	"github.com/rshade/tsipam/internal/diagnostics"
	"github.com/rshade/tsipam/internal/registry"
)

// subnetReserveMessage and subnetReleaseMessage render their command's
// outcome message from o's own CIDR/Site fields, at emit time -- see
// outputEnvelope.messageBuilder's doc comment. Reading o.Site rather than
// closing over the raw API result means a builder invoked after
// sanitizeOutput sees the already-redacted placeholder.
func subnetReserveMessage(o *outputEnvelope) string {
	return outcomeMessage(o, "reserved", "reserve",
		fmt.Sprintf("subnet CIDR %s for %q", o.CIDR, o.Site),
		fmt.Sprintf("subnet CIDR %s already reserved for %q", o.CIDR, o.Site)) + o.phrase()
}

func subnetReleaseMessage(o *outputEnvelope) string {
	return outcomeMessage(o, "released", "release",
		fmt.Sprintf("subnet CIDR %s", o.CIDR),
		fmt.Sprintf("subnet CIDR %s was not reserved", o.CIDR)) + o.phrase()
}

func subnetAllocateMessage(o *outputEnvelope) string {
	return outcomeMessage(o, "allocated", "allocate",
		fmt.Sprintf("subnet CIDR %s for %q", o.CIDR, o.Site),
		fmt.Sprintf("subnet CIDR %s already allocated for %q", o.CIDR, o.Site)) + o.phrase()
}

// newSubnetCommand groups subnet-CIDR registry commands. Like site-id, every
// operation traverses the generated Goa HTTP client and loopback server.
func newSubnetCommand(state *commandState, listDevices devicesListFunc) *cobra.Command {
	cmd := &cobra.Command{
		Use:   commandSubnet,
		Short: "Manage subnet CIDR pool reservations.",
	}
	cmd.AddCommand(newSubnetReserveCommand(state))
	cmd.AddCommand(newSubnetAllocateCommand(state, listDevices))
	cmd.AddCommand(newSubnetReleaseCommand(state))
	cmd.AddCommand(newSubnetListCommand(state))
	return cmd
}

// newSubnetReserveCommand structurally mirrors newSiteIDReserveCommand
// (siteid.go) by design: each reserves its own registry entry shape through
// the shared leaf-command plumbing.
func newSubnetReserveCommand(state *commandState) *cobra.Command {
	var metadataFlags reservationMetadataFlags
	var scope scopeFlags
	var usage string
	cmd := newSubnetLeafCommand(
		state, "reserve <cidr> <site-name>", "Reserve a subnet CIDR pool for a site.",
		[]inputSpec{cidrInput(), siteInput()}, 0, 1, &metadataFlags, &scope, &usage,
		func(ctx context.Context, client *ipamclient.Client, req subnetRequest) (*outputEnvelope, error) {
			owner, description, ticket, reservedAt := metadataFlags.asPointers()
			res, err := client.ReserveSubnetPool()(ctx, &ipam.ReserveSubnetPoolPayload{
				DryRun: ax.DryRunFromContext(ctx), Tailnet: req.tailnet, CIDR: req.args[0], Site: req.args[1],
				Tenant: tenantPointer(req.space), Space: spacePointer(req.space), Usage: optionalString(usage),
				Owner: owner, Description: description, Ticket: ticket, ReservedAt: reservedAt,
			})
			if err != nil {
				return nil, err
			}
			result, ok := res.(*ipam.ReserveSubnetPoolResult)
			if !ok {
				return nil, fmt.Errorf("unexpected reserve_subnet_pool result type %T", res)
			}
			status := changedStatus(result.Changed)
			output := newOutput(commandSubnetReserve, status, "", req.tailnet)
			output.Changed = &result.Changed
			output.CIDR = result.CIDR
			output.Site = result.Site
			output.scopeOutput = scopeFrom(result.Tenant, result.Space)
			output.Usage = stringValue(result.Usage)
			output.Mappings = mappingsFrom(result.Mappings)
			output.reservationMetadataOutput = metadataOutputFrom(
				result.Owner, result.Description, result.Ticket, result.ReservedAt,
			)
			output.messageBuilder = subnetReserveMessage
			return output, nil
		},
	)
	addMetadataFlags(cmd, &metadataFlags)
	addUsageFlag(cmd, &usage)
	return cmd
}

// newSubnetAllocateCommand composes calc next-free's pick with subnet
// reserve's write in one registry transaction. Live routes are collected
// here, before the service call, exactly as next-free collects them: they
// are not registry state, so the lock never spans the API read -- only the
// pick and the write (see registry.AllocateSubnetPoolWithLogger).
func newSubnetAllocateCommand(state *commandState, listDevices devicesListFunc) *cobra.Command {
	var metadataFlags reservationMetadataFlags
	var scope scopeFlags
	var usage string
	var size int
	cmd := newSubnetLeafCommand(
		state, "allocate <pool-cidr> <site-name>", "Reserve the next free child CIDR of a pool for a site.",
		[]inputSpec{poolInput(), siteInput()}, 0, 1, &metadataFlags, &scope, &usage,
		func(ctx context.Context, client *ipamclient.Client, req subnetRequest) (*outputEnvelope, error) {
			pool, err := registry.NormalizeAllocationPool(req.args[0], size)
			if err != nil {
				return nil, err
			}
			// The leaf helper registered the raw pool argument; the exhaustion
			// message names the unmapped, masked form, so register that too.
			outputSanitizer, err := state.outputSanitizer(req.tailnet)
			if err != nil {
				return nil, err
			}
			registerSweepValue(outputSanitizer, kindCIDR, pool.String())

			live, err := allocationLive(ctx, client, req, listDevices, state.logger)
			if err != nil {
				return nil, err
			}
			owner, description, ticket, reservedAt := metadataFlags.asPointers()
			res, err := client.AllocateSubnetPool()(ctx, &ipam.AllocateSubnetPoolPayload{
				DryRun: ax.DryRunFromContext(ctx), Tailnet: req.tailnet, Pool: pool.String(), Size: size,
				Site: req.args[1], Tenant: tenantPointer(req.space), Space: spacePointer(req.space),
				Usage: optionalString(usage), LiveTaken: live.routes, LiveRead: live.read,
				Owner: owner, Description: description, Ticket: ticket, ReservedAt: reservedAt,
			})
			if err != nil {
				return nil, err
			}
			result, ok := res.(*ipam.AllocateSubnetPoolResult)
			if !ok {
				return nil, fmt.Errorf("unexpected allocate_subnet_pool result type %T", res)
			}
			output := newOutput(commandSubnetAllocate, changedStatus(result.Changed), "", req.tailnet)
			output.Changed = &result.Changed
			output.CIDR = result.CIDR
			output.Site = result.Site
			output.scopeOutput = scopeFrom(result.Tenant, result.Space)
			output.Usage = stringValue(result.Usage)
			output.Mappings = mappingsFrom(result.Mappings)
			output.reservationMetadataOutput = metadataOutputFrom(
				result.Owner, result.Description, result.Ticket, result.ReservedAt,
			)
			output.messageBuilder = subnetAllocateMessage
			return output, nil
		},
	)
	cmd.Flags().IntVar(&size, "size", 0, "prefix length of the child subnet to allocate")
	_ = cmd.MarkFlagRequired("size")
	addMetadataFlags(cmd, &metadataFlags)
	addUsageFlag(cmd, &usage)
	return cmd
}

// allocationRoutes is the LiveTaken and LiveRead pair an allocation sends.
type allocationRoutes struct {
	routes []string
	read   bool
}

// allocationLive reads devices only when the space needs a live read, and then
// sends every advertised route: the service keeps the ones a mapped space
// counts, so the command never filters them itself.
func allocationLive(
	ctx context.Context,
	client *ipamclient.Client,
	req subnetRequest,
	listDevices devicesListFunc,
	logger diagnostics.Logger,
) (allocationRoutes, error) {
	scope, err := liveScopeOf(ctx, client, req.tailnet, req.space)
	if err != nil || !scope.read {
		return allocationRoutes{}, err
	}
	devices, err := readLiveDevices(ctx, listDevices, logger)
	if err != nil {
		return allocationRoutes{}, err
	}
	return allocationRoutes{routes: liveTakenRoutes(devices), read: true}, nil
}

// liveTakenRoutes renders each advertised route for the string-typed allocate
// payload.
func liveTakenRoutes(devices []deviceRecord) []string {
	taken := deviceRoutes(devices)
	routes := make([]string, len(taken))
	for index, prefix := range taken {
		routes[index] = prefix.String()
	}
	return routes
}

func newSubnetReleaseCommand(state *commandState) *cobra.Command {
	var scope scopeFlags
	return newSubnetLeafCommand(
		state,
		"release <cidr>",
		"Release a reserved subnet CIDR pool.",
		[]inputSpec{cidrInput()},
		0,
		-1,
		nil,
		&scope,
		nil,
		func(ctx context.Context, client *ipamclient.Client, req subnetRequest) (*outputEnvelope, error) {
			res, err := client.ReleaseSubnetPool()(ctx, &ipam.ReleaseSubnetPoolPayload{
				DryRun: ax.DryRunFromContext(ctx), Tailnet: req.tailnet, CIDR: req.args[0],
				Tenant: tenantPointer(req.space), Space: spacePointer(req.space),
			})
			if err != nil {
				return nil, err
			}
			result, ok := res.(*ipam.ReleaseSubnetPoolResult)
			if !ok {
				return nil, fmt.Errorf("unexpected release_subnet_pool result type %T", res)
			}
			status := changedStatus(result.Changed)
			output := newOutput(commandSubnetRelease, status, "", req.tailnet)
			output.Changed = &result.Changed
			output.CIDR = result.CIDR
			output.scopeOutput = scopeFrom(result.Tenant, result.Space)
			output.messageBuilder = subnetReleaseMessage
			return output, nil
		},
	)
}

// newSubnetListCommand structurally mirrors newServiceListCommand (service.go)
// by design: each lists its own registry entry shape through the shared
// leaf-command plumbing, and unifying them would need a generic beyond this
// file's scope.
func newSubnetListCommand(state *commandState) *cobra.Command {
	var scope scopeFlags
	return newSubnetLeafCommand(
		state, commandList, "List reserved subnet CIDR pools.", nil, -1, -1, nil, &scope, nil,
		func(ctx context.Context, client *ipamclient.Client, req subnetRequest) (*outputEnvelope, error) {
			res, err := client.ListSubnetPools()(ctx, &ipam.ListSubnetPoolsPayload{
				Tailnet: req.tailnet, Tenant: tenantPointer(req.space), Space: spacePointer(req.space),
			})
			if err != nil {
				return nil, err
			}
			entries, ok := res.([]*ipam.SubnetPoolReservation)
			if !ok {
				return nil, fmt.Errorf("unexpected list_subnet_pools result type %T", res)
			}
			outputEntries := make([]subnetPoolOutput, len(entries))
			for index, entry := range entries {
				outputEntries[index] = subnetPoolOutput{
					scopeOutput: scopeFrom(entry.Tenant, entry.Space),
					CIDR:        entry.CIDR, Site: entry.Site,
					Usage:    stringValue(entry.Usage),
					Mappings: mappingsFrom(entry.Mappings),
					reservationMetadataOutput: metadataOutputFrom(
						entry.Owner, entry.Description, entry.Ticket, entry.ReservedAt,
					),
				}
			}
			output := newOutput(commandSubnetList, statusOK, "", req.tailnet)
			output.scopeOutput = scopeOf(req.space)
			output.SubnetPools = &outputEntries
			output.messageBuilder = func(o *outputEnvelope) string {
				return fmt.Sprintf("listed %d subnet-pool reservation(s)", len(entries)) + o.phrase()
			}
			return output, nil
		},
	)
}

// scopeOf names the space a request selected, for results that do not echo it.
func scopeOf(space registry.SpaceRef) scopeOutput {
	return scopeFrom(tenantPointer(space), spacePointer(space))
}

// registerCanonicalCIDRSuggestion registers, under kindCIDR, the canonical
// spelling registry.NormalizeSubnetCIDR would suggest for a non-canonical
// (but otherwise parseable) CIDR. NormalizeSubnetCIDR's own success path
// never returns this value: a non-canonical prefix is always an error whose
// text embeds the suggestion via %q ("subnet CIDR %q is not canonical; use
// %q"), so registerSweepValueWithCanonical's err == nil branch can never
// reach it -- the suggestion has to be computed independently, with the same
// TrimSpace + [netip.ParsePrefix] + Masked steps NormalizeSubnetCIDR performs
// internally. A value that fails to parse at all has no suggestion to
// register, matching NormalizeSubnetCIDR's own "not a valid prefix" branch.
func registerCanonicalCIDRSuggestion(sanitizer *sanitize.Sanitizer, value string) {
	prefix, err := netip.ParsePrefix(strings.TrimSpace(value))
	if err != nil {
		return
	}
	registerSweepValue(sanitizer, kindCIDR, prefix.Masked().String())
}

// subnetRequest is what a subnet leaf command's service call receives once its
// arguments and space are validated.
type subnetRequest struct {
	args    []string
	tailnet string
	space   registry.SpaceRef
}

type subnetLeafCall func(context.Context, *ipamclient.Client, subnetRequest) (*outputEnvelope, error)

func newSubnetLeafCommand(
	state *commandState,
	use, short string,
	specs []inputSpec,
	cidrArgIndex, siteArgIndex int,
	metadataFlags *reservationMetadataFlags,
	scope *scopeFlags,
	usage *string,
	call subnetLeafCall,
) *cobra.Command {
	var tailnetFlag string
	var bound inputs
	checked := subnetArgs{cidrIndex: cidrArgIndex, siteIndex: siteArgIndex, metadata: metadataFlags, usage: usage}
	cmd := &cobra.Command{
		Use:           use,
		Short:         short,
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
			space, err := scope.resolve(outputSanitizer)
			if err != nil {
				return err
			}
			if err = checked.check(outputSanitizer, args); err != nil {
				return err
			}
			if err = state.approve(cmd, args, registry.NormalizeSubnetCIDR); err != nil {
				return err
			}
			req := subnetRequest{args: args, tailnet: tailnet, space: space}
			return state.runRegistryCall(cmd, outputSanitizer,
				func(ctx context.Context, client *ipamclient.Client) (*outputEnvelope, error) {
					return call(ctx, client, req)
				})
		},
	}
	bound = bindInputs(cmd, specs...)
	addRegistryFlags(cmd, &tailnetFlag)
	addScopeFlags(cmd, scope)
	return cmd
}

// subnetArgs says which of a subnet leaf's inputs are identities to register
// for the error sweep and which to check before any read.
type subnetArgs struct {
	cidrIndex, siteIndex int
	metadata             *reservationMetadataFlags
	usage                *string
}

func (a subnetArgs) check(sanitizer *sanitize.Sanitizer, args []string) error {
	if a.cidrIndex >= 0 && a.cidrIndex < len(args) {
		registerSweepValueWithCanonical(sanitizer, kindCIDR, args[a.cidrIndex], registry.NormalizeSubnetCIDR)
		registerCanonicalCIDRSuggestion(sanitizer, args[a.cidrIndex])
	}
	if a.siteIndex >= 0 && a.siteIndex < len(args) {
		if err := registerAndValidate(sanitizer, kindSite, args[a.siteIndex], registry.NormalizeSiteName); err != nil {
			return err
		}
	}
	if a.metadata != nil && a.metadata.owner != "" {
		registerSweepValue(sanitizer, kindOwner, a.metadata.owner)
	}
	return checkUsage(sanitizer, a.usage)
}

// checkUsage refuses an unknown --usage before any read. Only a refused value is
// registered for the sweep: the known usages stay visible in every output.
func checkUsage(sanitizer *sanitize.Sanitizer, usage *string) error {
	if usage == nil {
		return nil
	}
	if _, err := registry.NormalizeUsage(*usage); err != nil {
		registerSweepValue(sanitizer, kindUsage, *usage)
		return err
	}
	return nil
}
