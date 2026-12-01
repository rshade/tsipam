// Package awsvpc is the aws-vpc source plugin: the IPv4 and IPv6 blocks of the
// VPCs, or of their subnets, in one AWS region. It only describes VPCs and
// subnets, and takes credentials from the standard AWS environment.
package awsvpc

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/smithy-go"

	"github.com/rshade/tsipam/internal/sources"
	"github.com/rshade/tsipam/internal/sources/awsvpc/descriptor"
)

const (
	// Operations are named by their IAM action, so a denial names the
	// permission that is missing.
	operationDescribeVpcs    = "ec2:DescribeVpcs"
	operationDescribeSubnets = "ec2:DescribeSubnets"
	// requestTimeout bounds each request, credential resolution included.
	requestTimeout = 30 * time.Second
)

// Client is the two read operations the plugin may call. Holding nothing else
// makes the read-only rule a compile-time fact.
type Client interface {
	DescribeVpcs(
		context.Context, *ec2.DescribeVpcsInput, ...func(*ec2.Options),
	) (*ec2.DescribeVpcsOutput, error)
	DescribeSubnets(
		context.Context, *ec2.DescribeSubnetsInput, ...func(*ec2.Options),
	) (*ec2.DescribeSubnetsOutput, error)
}

// Plugin reads one region's VPCs. NewClient builds its client from validated
// settings; tests replace it.
type Plugin struct {
	NewClient func(ctx context.Context, settings sources.Settings) (Client, error)
}

// New returns the plugin with a client built from the standard AWS
// configuration: environment, shared files, SSO, and instance metadata.
func New() Plugin {
	return Plugin{NewClient: newClient}
}

func newClient(ctx context.Context, settings sources.Settings) (Client, error) {
	options := []func(*config.LoadOptions) error{config.WithRegion(settings["region"])}
	if profile := settings["profile"]; profile != "" {
		options = append(options, config.WithSharedConfigProfile(profile))
	}
	cfg, err := config.LoadDefaultConfig(ctx, options...)
	if err != nil {
		return nil, sources.NewCollectionError(sources.ReasonCredentials, "", fmt.Errorf("aws configuration: %w", err))
	}
	return clientFromConfig(cfg), nil
}

// clientFromConfig builds the EC2 client, marking every credential failure so
// that classify can tell it apart by type: the SDK wraps it only as text.
func clientFromConfig(cfg aws.Config, optFns ...func(*ec2.Options)) Client {
	if cfg.Credentials != nil {
		cfg.Credentials = markedCredentials{provider: cfg.Credentials}
	}
	client := ec2.NewFromConfig(cfg, optFns...)
	return describeCalls{vpcs: client.DescribeVpcs, subnets: client.DescribeSubnets}
}

// describeCalls holds the two operations as method values. The *ec2.Client
// itself is never stored in an interface: the binary links reflection that
// looks methods up by name, so the linker would then keep every one of the
// client's hundreds of operations.
type describeCalls struct {
	vpcs    func(context.Context, *ec2.DescribeVpcsInput, ...func(*ec2.Options)) (*ec2.DescribeVpcsOutput, error)
	subnets func(
		context.Context, *ec2.DescribeSubnetsInput, ...func(*ec2.Options),
	) (*ec2.DescribeSubnetsOutput, error)
}

func (c describeCalls) DescribeVpcs(
	ctx context.Context, input *ec2.DescribeVpcsInput, optFns ...func(*ec2.Options),
) (*ec2.DescribeVpcsOutput, error) {
	return c.vpcs(ctx, input, optFns...)
}

func (c describeCalls) DescribeSubnets(
	ctx context.Context, input *ec2.DescribeSubnetsInput, optFns ...func(*ec2.Options),
) (*ec2.DescribeSubnetsOutput, error) {
	return c.subnets(ctx, input, optFns...)
}

type markedCredentials struct {
	provider aws.CredentialsProvider
}

func (m markedCredentials) Retrieve(ctx context.Context) (aws.Credentials, error) {
	credentials, err := m.provider.Retrieve(ctx)
	if err != nil {
		return credentials, &credentialsError{err: err}
	}
	return credentials, nil
}

// credentialsError marks a failure to find or refresh credentials.
type credentialsError struct{ err error }

func (e *credentialsError) Error() string { return "aws credentials: " + e.err.Error() }

func (e *credentialsError) Unwrap() error { return e.err }

// Descriptor implements sources.Plugin.
func (Plugin) Descriptor() sources.Descriptor { return descriptor.Descriptor() }

// Collect implements sources.Plugin. It reads every page before it reports
// anything, so a failed later page leaves nothing half-read.
func (p Plugin) Collect(ctx context.Context, settings sources.Settings) ([]sources.Observation, error) {
	client, err := p.NewClient(ctx, settings)
	if err != nil {
		return nil, err
	}
	vpcID := settings["vpc"]
	if settings["resource"] != descriptor.ResourceSubnet {
		vpcs, vpcErr := describeVpcs(ctx, client, vpcID)
		if vpcErr != nil {
			return nil, vpcErr
		}
		return vpcObservations(vpcs)
	}
	// A subnet filter on a VPC that does not exist matches nothing, so the VPC
	// is looked up first to fail instead of reporting an empty network.
	if vpcID != "" {
		if _, err = describeVpcs(ctx, client, vpcID); err != nil {
			return nil, err
		}
	}
	subnets, err := describeSubnets(ctx, client, vpcID)
	if err != nil {
		return nil, err
	}
	return subnetObservations(subnets)
}

var errVPCNotFound = errors.New("the vpc setting names no VPC in the region")

func describeVpcs(ctx context.Context, client Client, vpcID string) ([]types.Vpc, error) {
	input := &ec2.DescribeVpcsInput{}
	if vpcID != "" {
		input.VpcIds = []string{vpcID}
	}
	pages := ec2.NewDescribeVpcsPaginator(client, input)
	var vpcs []types.Vpc
	for pages.HasMorePages() {
		page, err := nextPage(ctx, operationDescribeVpcs, func(ctx context.Context) (*ec2.DescribeVpcsOutput, error) {
			return pages.NextPage(ctx)
		})
		if err != nil {
			return nil, err
		}
		vpcs = append(vpcs, page.Vpcs...)
	}
	if vpcID != "" && len(vpcs) == 0 {
		return nil, sources.NewCollectionError(sources.ReasonFailed, operationDescribeVpcs, errVPCNotFound)
	}
	return vpcs, nil
}

func describeSubnets(ctx context.Context, client Client, vpcID string) ([]types.Subnet, error) {
	input := &ec2.DescribeSubnetsInput{}
	if vpcID != "" {
		input.Filters = []types.Filter{{Name: aws.String("vpc-id"), Values: []string{vpcID}}}
	}
	pages := ec2.NewDescribeSubnetsPaginator(client, input)
	var subnets []types.Subnet
	for pages.HasMorePages() {
		page, err := nextPage(
			ctx,
			operationDescribeSubnets,
			func(ctx context.Context) (*ec2.DescribeSubnetsOutput, error) {
				return pages.NextPage(ctx)
			},
		)
		if err != nil {
			return nil, err
		}
		subnets = append(subnets, page.Subnets...)
	}
	return subnets, nil
}

// nextPage runs one request under requestTimeout.
func nextPage[T any](ctx context.Context, operation string, read func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	page, err := read(ctx)
	if err != nil {
		var zero T
		return zero, classify(operation, err)
	}
	return page, nil
}

// associated reports whether a block's association still holds: one that has
// failed or ended is excluded, and every other state counts.
func associated(state string) bool {
	return state != string(types.VpcCidrBlockStateCodeFailed) &&
		state != string(types.VpcCidrBlockStateCodeDisassociated)
}

func vpcObservations(vpcs []types.Vpc) ([]sources.Observation, error) {
	var out []sources.Observation
	for _, vpc := range vpcs {
		vpcID := aws.ToString(vpc.VpcId)
		for _, block := range vpc.CidrBlockAssociationSet {
			if block.CidrBlockState != nil && !associated(string(block.CidrBlockState.State)) {
				continue
			}
			observation, err := observe(aws.ToString(block.CidrBlock), vpcID)
			if err != nil {
				return nil, err
			}
			out = append(out, observation)
		}
		for _, block := range vpc.Ipv6CidrBlockAssociationSet {
			if block.Ipv6CidrBlockState != nil && !associated(string(block.Ipv6CidrBlockState.State)) {
				continue
			}
			observation, err := observe(aws.ToString(block.Ipv6CidrBlock), vpcID)
			if err != nil {
				return nil, err
			}
			out = append(out, observation)
		}
	}
	return out, nil
}

func subnetObservations(subnets []types.Subnet) ([]sources.Observation, error) {
	var out []sources.Observation
	for _, subnet := range subnets {
		subnetID := aws.ToString(subnet.SubnetId)
		if block := aws.ToString(subnet.CidrBlock); block != "" {
			observation, err := observe(block, subnetID)
			if err != nil {
				return nil, err
			}
			out = append(out, observation)
		}
		for _, block := range subnet.Ipv6CidrBlockAssociationSet {
			if block.Ipv6CidrBlockState != nil && !associated(string(block.Ipv6CidrBlockState.State)) {
				continue
			}
			observation, err := observe(aws.ToString(block.Ipv6CidrBlock), subnetID)
			if err != nil {
				return nil, err
			}
			out = append(out, observation)
		}
	}
	return out, nil
}

var errMalformedBlock = errors.New("the provider reported a block that is not a CIDR prefix")

func observe(block, resource string) (sources.Observation, error) {
	prefix, err := netip.ParsePrefix(block)
	if err != nil || prefix.Masked() != prefix {
		return sources.Observation{}, sources.NewCollectionError(sources.ReasonFailed, "", errMalformedBlock)
	}
	return sources.Observation{Prefix: prefix, Resource: resource}, nil
}

// classify turns an SDK failure into a CollectionError by type, never by text.
// Its message names only the reason and operation; the SDK error, which can
// hold an account ID or ARN, is kept as the cause.
func classify(operation string, err error) error {
	return sources.NewCollectionError(reason(err), operation, fmt.Errorf("aws: %w", err))
}

// Error codes that EC2 and STS answer for credentials that are missing, wrong,
// or expired, and for a caller the account does not allow.
//
//nolint:gochecknoglobals // immutable lookup tables of provider error codes
var (
	credentialCodes = map[string]bool{
		"AuthFailure": true, "InvalidClientTokenId": true, "UnrecognizedClientException": true,
		"ExpiredToken": true, "ExpiredTokenException": true, "RequestExpired": true,
	}
	deniedCodes = map[string]bool{
		"UnauthorizedOperation": true, "AccessDenied": true, "AccessDeniedException": true, "OptInRequired": true,
	}
)

func reason(err error) sources.Reason {
	if _, ok := errors.AsType[*credentialsError](err); ok {
		return sources.ReasonCredentials
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return sources.ReasonTimeout
	}
	if timeout, ok := errors.AsType[interface {
		error
		Timeout() bool
	}](err); ok && timeout.Timeout() {
		return sources.ReasonTimeout
	}
	if api, ok := errors.AsType[smithy.APIError](err); ok {
		code := api.ErrorCode()
		switch {
		case credentialCodes[code]:
			return sources.ReasonCredentials
		case deniedCodes[code]:
			return sources.ReasonDenied
		}
		if _, throttle := retry.DefaultThrottleErrorCodes[code]; throttle {
			return sources.ReasonThrottled
		}
	}
	if response, ok := errors.AsType[*awshttp.ResponseError](err); ok {
		switch response.HTTPStatusCode() {
		case http.StatusUnauthorized:
			return sources.ReasonCredentials
		case http.StatusForbidden:
			return sources.ReasonDenied
		case http.StatusTooManyRequests:
			return sources.ReasonThrottled
		}
	}
	return sources.ReasonFailed
}
