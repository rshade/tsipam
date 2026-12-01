package main

import (
	"context"
	"errors"
	"fmt"
	"net/netip"

	"github.com/spf13/cobra"

	"github.com/rshade/tsacl/pkg/ipcalc"

	ipamclient "github.com/rshade/tsipam/gen/http/ipam/client"
	ipam "github.com/rshade/tsipam/gen/ipam"
	"github.com/rshade/tsipam/internal/addrplan"
	"github.com/rshade/tsipam/internal/diagnostics"
	"github.com/rshade/tsipam/internal/registry"
)

// wrapSplitError wraps a split error with context about 4-in-6 normalization if applicable.
func wrapSplitError(cidrArg string, prefix netip.Prefix, normalizedFrom4In6 bool, err error) error {
	if !normalizedFrom4In6 {
		return err
	}
	return fmt.Errorf("%s is an IPv4-mapped prefix, split as %s: %w", cidrArg, prefix, err)
}

func newCalcCommand(state *commandState, listDevices devicesListFunc) *cobra.Command {
	cmd := &cobra.Command{
		Use:   commandCalc,
		Short: "Subnet and IP arithmetic and allocation planning.",
	}
	cmd.AddCommand(newCalcSplitCommand(state))
	cmd.AddCommand(newCalcInfoCommand(state))
	cmd.AddCommand(newCalcAggregateCommand(state))
	cmd.AddCommand(newCalcNextFreeCommand(state, listDevices))
	return cmd
}

// nextFreeFlags is calc next-free's parsed command line.
type nextFreeFlags struct {
	tailnet      string
	size, count  int
	all          bool
	countChanged bool
	scope        scopeFlags
}

// nextFreeSearch is the request calc next-free answers: the pool and the
// shape of the blocks it wants from it.
type nextFreeSearch struct {
	pool        netip.Prefix
	size, count int
	all         bool
}

func newCalcNextFreeCommand(state *commandState, listDevices devicesListFunc) *cobra.Command {
	var flags nextFreeFlags
	var bound inputs

	cmd := &cobra.Command{
		Use:           "next-free <pool-cidr>",
		Short:         "Suggest available IPv4 or IPv6 child CIDRs from a subnet pool.",
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := bound.resolve(cmd, args)
			if err != nil {
				return err
			}
			flags.countChanged = cmd.Flags().Changed("count")
			return executeCalcNextFree(cmd, state, listDevices, args[0], flags)
		},
	}

	bound = bindInputs(cmd, poolInput())
	cmd.Flags().IntVar(&flags.size, "size", 0, "target prefix length (number of bits in each suggested child subnet)")
	cmd.Flags().IntVarP(&flags.count, "count", "n", 1, "number of suggestions to return")
	cmd.Flags().BoolVar(&flags.all, "all", false, "return every available child subnet")
	addRegistryFlags(cmd, &flags.tailnet)
	addScopeFlags(cmd, &flags.scope)
	_ = cmd.MarkFlagRequired("size")

	return cmd
}

func executeCalcNextFree(
	cmd *cobra.Command,
	state *commandState,
	listDevices devicesListFunc,
	poolArg string,
	flags nextFreeFlags,
) error {
	pool, err := nextFreePool(poolArg)
	if err != nil {
		return err
	}
	search := nextFreeSearch{pool: pool, size: flags.size, count: flags.count, all: flags.all}
	if validationErr := validateNextFreeOptions(search, flags.countChanged); validationErr != nil {
		return validationErr
	}

	tailnet := resolveTailnetWithEnv(flags.tailnet, state.getenv)
	outputSanitizer, err := state.outputSanitizer(tailnet)
	if err != nil {
		return err
	}
	space, err := flags.scope.resolve(outputSanitizer)
	if err != nil {
		return err
	}
	// Exhaustion includes pool in its message but has no output block to
	// register, so register the canonical pool before rendering either form.
	registerSweepValue(outputSanitizer, kindCIDR, pool.String())

	target, err := state.registryTarget(cmd)
	if err != nil {
		return err
	}
	var result *outputEnvelope
	err = target.run(cmd.Context(),
		func(ctx context.Context, client *ipamclient.Client) error {
			output, outputErr := nextFreeOutput(
				ctx, client, tailnet, space, search, listDevices, state.logger,
			)
			if outputErr != nil {
				return outputErr
			}
			result = output
			return nil
		})
	if err != nil {
		return err
	}
	// Mirrors calc split's ipcalc.ErrTooManyChildren precedent: a refusal
	// returns before anything reaches stdout, so the message lands on
	// stderr alone and downstream pipe consumers see empty input.
	if result.Status == statusExhausted {
		return &exhaustedError{message: result.Message}
	}
	return emitOutput(cmd, result, outputSanitizer)
}

func nextFreePool(arg string) (netip.Prefix, error) {
	pool, err := netip.ParsePrefix(arg)
	if err != nil {
		return netip.Prefix{}, invalidInput(fmt.Errorf("invalid pool CIDR %q: %w", arg, err))
	}
	if normalized, ok := ipcalc.Unmap4In6(pool); ok {
		pool = normalized
	}
	return pool.Masked(), nil
}

func validateNextFreeOptions(search nextFreeSearch, countChanged bool) error {
	if search.size < search.pool.Bits() || search.size > search.pool.Addr().BitLen() {
		return invalidInput(fmt.Errorf(
			"target prefix length /%d must be between pool /%d and address length /%d",
			search.size, search.pool.Bits(), search.pool.Addr().BitLen()))
	}
	if search.count < 1 {
		return invalidInput(fmt.Errorf("count must be positive, got %d", search.count))
	}
	if search.all && countChanged {
		return invalidInput(errors.New("--all and --count cannot be used together"))
	}
	return nil
}

// errNoDeviceCollector is the refusal shared by calc next-free and subnet
// allocate: neither may pick a block without a live read, because an offline
// pick could hand out space a router already advertises.
var errNoDeviceCollector = errors.New("device collector is not configured")

// liveScope says how a space reads live routes. The default space reads every
// advertised route, so its sites are nil. A named space reads only the routes
// its mapped site IDs carry, and reads devices only when it maps one.
type liveScope struct {
	read  bool
	sites map[string]string
}

// liveScopeOf resolves space's live scope. A named space is looked up in its
// tenant's list first, so an unknown tenant or space is refused before any
// device is read.
func liveScopeOf(
	ctx context.Context,
	client *ipamclient.Client,
	tailnet string,
	space registry.SpaceRef,
) (liveScope, error) {
	if space.IsDefault() {
		return liveScope{read: true}, nil
	}
	res, err := client.ListSpaces()(ctx, &ipam.ListSpacesPayload{Tailnet: tailnet, Tenant: tenantPointer(space)})
	if err != nil {
		return liveScope{}, err
	}
	spaces, ok := res.([]*ipam.SpaceRecord)
	if !ok {
		return liveScope{}, fmt.Errorf("unexpected list_spaces result type %T", res)
	}
	for _, listed := range spaces {
		if listed.Name != space.Name {
			continue
		}
		sites := make(map[string]string, len(listed.Mappings))
		for _, mapping := range listed.Mappings {
			sites[mapping.SiteID] = mapping.Site
		}
		return liveScope{read: len(sites) > 0, sites: sites}, nil
	}
	return liveScope{}, invalidInput(fmt.Errorf("space %q does not exist in tenant %q", space.Name, space.Tenant))
}

// taken returns the advertised prefixes that block a space's allocations.
func (s liveScope) taken(devices []deviceRecord) []netip.Prefix {
	routes := deviceRoutes(devices)
	if s.sites == nil {
		return routes
	}
	return addrplan.Taken(s.sites, routes)
}

// readLiveDevices collects devices, refusing when no collector is configured.
func readLiveDevices(
	ctx context.Context,
	listDevices devicesListFunc,
	logger diagnostics.Logger,
) ([]deviceRecord, error) {
	if listDevices == nil {
		return nil, errNoDeviceCollector
	}
	return listDevices(ctx, logger)
}

func nextFreeOutput(
	ctx context.Context,
	client *ipamclient.Client,
	tailnet string,
	space registry.SpaceRef,
	search nextFreeSearch,
	listDevices devicesListFunc,
	logger diagnostics.Logger,
) (*outputEnvelope, error) {
	live, err := liveScopeOf(ctx, client, tailnet, space)
	if err != nil {
		return nil, err
	}
	reservations, err := listSubnetPoolReservations(ctx, client, tailnet, space)
	if err != nil {
		return nil, err
	}
	var liveTaken []netip.Prefix
	if live.read {
		devices, readErr := readLiveDevices(ctx, listDevices, logger)
		if readErr != nil {
			return nil, readErr
		}
		liveTaken = live.taken(devices)
	}
	observed, err := listSourceTaken(ctx, client, tailnet, space)
	if err != nil {
		return nil, err
	}
	liveTaken = append(liveTaken, observed...)
	blocks := nextFreeBlocks(
		search.pool, search.size, nextFreeTaken(reservations, liveTaken), search.count, search.all,
	)
	scope := scopeOf(space)
	message := fmt.Sprintf("suggested %d free block(s)", len(blocks))
	status := statusOK
	if len(blocks) == 0 {
		message = fmt.Sprintf("no free /%d block in %s", search.size, search.pool)
		status = statusExhausted
	}
	result := newOutput(commandCalcNextFree, status, message+scope.phrase(), tailnet)
	result.scopeOutput = scope
	result.FreeBlocks = &blocks
	return result, nil
}

func listSubnetPoolReservations(
	ctx context.Context,
	client *ipamclient.Client,
	tailnet string,
	space registry.SpaceRef,
) ([]*ipam.SubnetPoolReservation, error) {
	result, err := client.ListSubnetPools()(ctx, &ipam.ListSubnetPoolsPayload{
		Tailnet: tailnet, Tenant: tenantPointer(space), Space: spacePointer(space),
	})
	if err != nil {
		return nil, err
	}
	reservations, ok := result.([]*ipam.SubnetPoolReservation)
	if !ok {
		return nil, fmt.Errorf("unexpected list_subnet_pools result type %T", result)
	}
	return reservations, nil
}

// listSourceTaken returns the prefixes a named space's sources report, as the
// server reads them for subnet allocate. The default space declares none.
func listSourceTaken(
	ctx context.Context, client *ipamclient.Client, tailnet string, space registry.SpaceRef,
) ([]netip.Prefix, error) {
	if space.IsDefault() {
		return nil, nil
	}
	result, err := client.ListSpaceObservations()(ctx, &ipam.ListSpaceObservationsPayload{
		Tailnet: tailnet, Tenant: tenantPointer(space), Space: space.Name,
	})
	if err != nil {
		return nil, err
	}
	observations, ok := result.([]*ipam.SpaceObservation)
	if !ok {
		return nil, fmt.Errorf("unexpected list_space_observations result type %T", result)
	}
	taken := make([]netip.Prefix, 0, len(observations))
	for _, observation := range observations {
		prefix, parseErr := netip.ParsePrefix(observation.Prefix)
		if parseErr != nil {
			return nil, fmt.Errorf("source observation %q: %w", observation.Prefix, parseErr)
		}
		taken = append(taken, prefix)
	}
	return taken, nil
}

// deviceRoutes parses every advertised route, dropping any that do not parse.
func deviceRoutes(devices []deviceRecord) []netip.Prefix {
	var routes []netip.Prefix
	for _, device := range devices {
		for _, route := range device.AdvertisedRoutes {
			prefix, err := netip.ParsePrefix(route)
			if err == nil {
				routes = append(routes, prefix)
			}
		}
	}
	return routes
}

func nextFreeTaken(reservations []*ipam.SubnetPoolReservation, live []netip.Prefix) []netip.Prefix {
	taken := make([]netip.Prefix, 0, len(reservations)+len(live))
	for _, reservation := range reservations {
		prefix, err := netip.ParsePrefix(reservation.CIDR)
		if err == nil {
			taken = registry.AppendTaken(taken, prefix)
		}
	}
	for _, prefix := range live {
		taken = registry.AppendTaken(taken, prefix)
	}
	return taken
}

func nextFreeBlocks(
	pool netip.Prefix,
	size int,
	taken []netip.Prefix,
	count int,
	all bool,
) []string {
	blocks := []string{}
	for all || len(blocks) < count {
		block, ok := ipcalc.NextFree(pool, size, taken)
		if !ok {
			return blocks
		}
		blocks = append(blocks, block.String())
		taken = append(taken, block)
	}
	return blocks
}

func newCalcInfoCommand(state *commandState) *cobra.Command {
	var bound inputs
	cmd := &cobra.Command{
		Use:           "info <cidr>",
		Short:         "Report network, usable range, and host count for a CIDR.",
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := bound.resolve(cmd, args)
			if err != nil {
				return err
			}
			cidrArg := args[0]

			outputSanitizer, err := state.outputSanitizer("")
			if err != nil {
				return err
			}

			prefix, err := netip.ParsePrefix(cidrArg)
			if err != nil {
				return invalidInput(fmt.Errorf("invalid CIDR %q: %w", cidrArg, err))
			}

			if normalized, ok := ipcalc.Unmap4In6(prefix); ok {
				prefix = normalized
			}

			masked := prefix.Masked()

			info, err := ipcalc.Info(prefix)
			if err != nil {
				return invalidInput(err)
			}

			blockInfo := &blockInfoOutput{
				Prefix:      masked.String(),
				Network:     info.Network.String(),
				FirstUsable: info.FirstUsable.String(),
				LastUsable:  info.LastUsable.String(),
				UsableHosts: info.UsableHosts.String(),
			}
			if info.Broadcast.IsValid() {
				blockInfo.Broadcast = info.Broadcast.String()
			}

			message := fmt.Sprintf("block facts for %s", masked)
			output := newOutput(commandCalcInfo, statusOK, message, "")
			output.BlockInfo = blockInfo

			return emitOutput(cmd, output, outputSanitizer)
		},
	}
	bound = bindInputs(cmd, cidrInput())
	return cmd
}

func newCalcSplitCommand(state *commandState) *cobra.Command {
	var prefixFlag int
	var bound inputs

	cmd := &cobra.Command{
		Use:           "split <cidr>",
		Short:         "Split a CIDR into equal-sized child prefixes.",
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := bound.resolve(cmd, args)
			if err != nil {
				return err
			}
			cidrArg := args[0]

			outputSanitizer, err := state.outputSanitizer("")
			if err != nil {
				return err
			}

			prefix, err := netip.ParsePrefix(cidrArg)
			if err != nil {
				return invalidInput(fmt.Errorf("invalid CIDR %q: %w", cidrArg, err))
			}

			var normalizedFrom4In6 bool
			if prefix.Addr().Is4In6() {
				normalized, ok := ipcalc.Unmap4In6(prefix)
				if ok {
					normalizedFrom4In6 = true
					prefix = normalized
				}
			}

			children, count, err := ipcalc.Split(prefix, prefixFlag)

			if errors.Is(err, ipcalc.ErrTooManyChildren) {
				err = fmt.Errorf(
					"splitting %s into /%d blocks would produce %s subnets; too many to list (max %d); "+
						"use a shorter target or narrower parent: %w",
					cidrArg, prefixFlag, count.String(), ipcalc.MaxMaterializedChildren, err,
				)
			}

			if err != nil {
				return invalidInput(wrapSplitError(cidrArg, prefix, normalizedFrom4In6, err))
			}

			subnets := make([]string, len(children))
			for i, child := range children {
				subnets[i] = child.String()
			}

			message := fmt.Sprintf("split %s into %d /%d subnets", cidrArg, len(children), prefixFlag)
			output := newOutput(commandCalcSplit, statusOK, message, "")
			output.Subnets = &subnets

			return emitOutput(cmd, output, outputSanitizer)
		},
	}

	bound = bindInputs(cmd, cidrInput())
	cmd.Flags().IntVar(&prefixFlag, "prefix", 0,
		"target prefix length (number of bits in each child subnet)")
	_ = cmd.MarkFlagRequired("prefix")

	return cmd
}
