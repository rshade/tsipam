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
)

func tenantReserveMessage(o *outputEnvelope) string {
	return outcomeMessage(o, "reserved", "reserve",
		fmt.Sprintf("tenant %q", o.Tenant), fmt.Sprintf("tenant %q already reserved", o.Tenant))
}

func tenantReleaseMessage(o *outputEnvelope) string {
	return outcomeMessage(o, "released", "release",
		fmt.Sprintf("tenant %q", o.Tenant), fmt.Sprintf("tenant %q was not reserved", o.Tenant))
}

// newTenantCommand groups the tenant commands. Every registry has the default
// tenant, which holds the tailnet space and is never reserved or released.
func newTenantCommand(state *commandState) *cobra.Command {
	cmd := &cobra.Command{
		Use:   commandTenant,
		Short: "Manage the tenants that own address spaces.",
	}
	cmd.AddCommand(newTenantListCommand(state))
	cmd.AddCommand(newTenantReserveCommand(state))
	cmd.AddCommand(newTenantReleaseCommand(state))
	return cmd
}

func newTenantListCommand(state *commandState) *cobra.Command {
	return newScopeLeafCommand(state, scopeLeaf{
		use:   commandList,
		short: "List the tenants, the default tenant first.",
		call: func(ctx context.Context, client *ipamclient.Client, _ []string, tailnet string) (*outputEnvelope, error) {
			res, err := client.ListTenants()(ctx, &ipam.ListTenantsPayload{Tailnet: tailnet})
			if err != nil {
				return nil, err
			}
			entries, ok := res.([]*ipam.TenantRecord)
			if !ok {
				return nil, fmt.Errorf("unexpected list_tenants result type %T", res)
			}
			outputEntries := make([]tenantOutput, len(entries))
			for index, entry := range entries {
				outputEntries[index] = tenantOutput{
					Name: entry.Name, SpaceCount: entry.SpaceCount,
					reservationMetadataOutput: metadataOutputFrom(
						entry.Owner, entry.Description, entry.Ticket, entry.ReservedAt,
					),
				}
			}
			output := newOutput(
				commandTenantList, statusOK, fmt.Sprintf("listed %d tenant(s)", len(entries)), tailnet,
			)
			output.Tenants = &outputEntries
			return output, nil
		},
	})
}

func newTenantReserveCommand(state *commandState) *cobra.Command {
	var metadataFlags reservationMetadataFlags
	cmd := newScopeLeafCommand(state, scopeLeaf{
		use:      "reserve <name>",
		short:    "Reserve a tenant that owns address spaces.",
		specs:    []inputSpec{tenantInput()},
		metadata: &metadataFlags,
		validate: tenantNameArgValidator(),
		call: func(ctx context.Context, client *ipamclient.Client, args []string, tailnet string) (*outputEnvelope, error) {
			owner, description, ticket, reservedAt := metadataFlags.asPointers()
			res, err := client.ReserveTenant()(ctx, &ipam.ReserveTenantPayload{
				DryRun: ax.DryRunFromContext(ctx), Tailnet: tailnet, Name: args[0],
				Owner: owner, Description: description, Ticket: ticket, ReservedAt: reservedAt,
			})
			if err != nil {
				return nil, err
			}
			result, ok := res.(*ipam.ReserveTenantResult)
			if !ok {
				return nil, fmt.Errorf("unexpected reserve_tenant result type %T", res)
			}
			output := newOutput(commandTenantReserve, changedStatus(result.Changed), "", tailnet)
			output.Changed = &result.Changed
			output.scopeOutput = scopeOutput{Tenant: result.Name}
			output.reservationMetadataOutput = metadataOutputFrom(
				result.Owner, result.Description, result.Ticket, result.ReservedAt,
			)
			output.messageBuilder = tenantReserveMessage
			return output, nil
		},
	})
	addMetadataFlags(cmd, &metadataFlags)
	return cmd
}

func newTenantReleaseCommand(state *commandState) *cobra.Command {
	return newScopeLeafCommand(state, scopeLeaf{
		use:       "release <name>",
		short:     "Release a tenant that has no space.",
		specs:     []inputSpec{tenantInput()},
		validate:  tenantNameArgValidator(),
		normalize: registry.NormalizeTenantName,
		call: func(ctx context.Context, client *ipamclient.Client, args []string, tailnet string) (*outputEnvelope, error) {
			res, err := client.ReleaseTenant()(ctx, &ipam.ReleaseTenantPayload{
				DryRun: ax.DryRunFromContext(ctx), Tailnet: tailnet, Name: args[0],
			})
			if err != nil {
				return nil, err
			}
			result, ok := res.(*ipam.ReleaseTenantResult)
			if !ok {
				return nil, fmt.Errorf("unexpected release_tenant result type %T", res)
			}
			output := newOutput(commandTenantRelease, changedStatus(result.Changed), "", tailnet)
			output.Changed = &result.Changed
			output.scopeOutput = scopeOutput{Tenant: result.Name}
			output.messageBuilder = tenantReleaseMessage
			return output, nil
		},
	})
}

// tenantNameArgValidator registers the tenant name argument for the error sweep
// and checks it against the tenant-name grammar.
func tenantNameArgValidator() func(*sanitize.Sanitizer, []string) error {
	return func(sanitizer *sanitize.Sanitizer, args []string) error {
		return registerAndValidate(sanitizer, kindTenant, args[0], registry.NormalizeTenantName)
	}
}
