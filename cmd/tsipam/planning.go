package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/rshade/tsacl/pkg/policycore/sanitize"

	ipamclient "github.com/rshade/tsipam/gen/http/ipam/client"
	ipam "github.com/rshade/tsipam/gen/ipam"
)

const (
	commandPlan  = "plan"
	commandCheck = "check"
	statusDrift  = "drift"
)

var errRegistryDrift = errors.New("registry differs from live allocations")

func newPlanningCommand(state *commandState, name string, collect liveSnapshotFunc) *cobra.Command {
	var (
		tailnetFlag string
		only        []string
	)
	summary := "Compare registry allocations with live state (read-only)."
	if name == commandCheck {
		summary = "Check registry allocations against live state; exit 1 on drift."
	}
	cmd := &cobra.Command{
		Use: name, Short: summary,
		Long: summary + "\n\n" +
			"Compare site IDs, subnet pools, and service IPv4 addresses with live devices and Services.\n" +
			"Requires TAILSCALE_TAILNET and API-key or OAuth credentials, including Services read access.\n" +
			"--tailnet selects the registry alias; TAILSCALE_TAILNET selects the live source.\n" +
			"A pool matches contained advertised routes. Site labels do not identify physical routers.\n" +
			"Every tenant and address space is compared. Pools with usage external are not drift.\n" +
			"UDP listen ports are excluded: the control plane does not expose their live configuration.\n" +
			"Plan exits 0 after comparison; check exits 1 on drift. Incomplete collection exits 2.\n" +
			"Comparison identities are redacted by --sanitize identity or strict.",
		Args: cobra.NoArgs, SilenceErrors: true, SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return executePlanning(cmd, state, collect, tailnetFlag, only)
		},
	}
	addRegistryFlags(cmd, &tailnetFlag)
	cmd.Flags().StringArrayVar(&only, "only", nil,
		"compare only tailnet, or a space with sources as name or tenant/space (repeatable); "+
			"what it leaves out is listed under excluded, and without tailnet no Tailscale variable is needed")
	return cmd
}

func executePlanning(
	cmd *cobra.Command, state *commandState, collect liveSnapshotFunc, tailnetFlag string, only []string,
) error {
	tailnet := resolveTailnetWithEnv(tailnetFlag, state.getenv)
	liveTailnet := state.getenv("TAILSCALE_TAILNET")
	outputSanitizer, err := state.outputSanitizer(tailnet)
	if err != nil {
		return err
	}
	registerSweepValue(outputSanitizer, kindTailnet, liveTailnet)
	registerOnlyValues(outputSanitizer, only)
	readsTailnet := len(only) == 0 || slices.Contains(only, "tailnet")
	if !readsTailnet {
		liveTailnet = ""
	}
	if readsTailnet && liveTailnet == "" {
		return &credentialsError{err: errors.New("TAILSCALE_TAILNET is required")}
	}
	if readsTailnet && collect == nil {
		// Collection runs behind the loopback, which keeps no Go types, so a
		// missing credential is reported before the call.
		if err = checkLiveCredentials(state.getenv); err != nil {
			return err
		}
		collect = liveCollector(state.getenv)
	}
	target, err := state.registryTarget(cmd)
	if err != nil {
		return err
	}
	target.collectLive = collect
	var report *ipam.ComparisonReport
	err = target.run(cmd.Context(), func(ctx context.Context, client *ipamclient.Client) error {
		result, callErr := client.Plan()(ctx, &ipam.PlanPayload{
			Tailnet: tailnet, LiveTailnet: nonEmptyStringPtr(liveTailnet), Only: only,
		})
		if callErr != nil {
			return callErr
		}
		var ok bool
		report, ok = result.(*ipam.ComparisonReport)
		if !ok || report == nil {
			return fmt.Errorf("unexpected plan result type %T", result)
		}
		return nil
	})
	if err != nil {
		return err
	}
	result := comparisonEnvelope(cmd.Name(), tailnet, report)
	if err = emitOutput(cmd, result, outputSanitizer); err != nil {
		return err
	}
	if cmd.Name() == commandCheck && report.DriftCount > 0 {
		return &driftError{sentinel: errRegistryDrift, count: report.DriftCount}
	}
	return nil
}

// registerOnlyValues registers the tenant and space each --only value names, so
// that a value naming nothing in the registry is still redacted.
func registerOnlyValues(sanitizer *sanitize.Sanitizer, only []string) {
	for _, value := range only {
		if value == "tailnet" {
			continue
		}
		if tenant, space, named := strings.Cut(value, "/"); named {
			registerSweepValue(sanitizer, kindTenant, tenant)
			registerSweepValue(sanitizer, kindSpace, space)
			continue
		}
		registerSweepValue(sanitizer, kindSpace, value)
	}
}
