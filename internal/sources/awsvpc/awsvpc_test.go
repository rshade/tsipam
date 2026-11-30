package awsvpc_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/rshade/tsipam/internal/sources"
	"github.com/rshade/tsipam/internal/sources/awsvpc"
)

// fakeEC2 answers from fixed pages, chained by NextToken, and records the
// filters it was asked for.
type fakeEC2 struct {
	vpcPages    []*ec2.DescribeVpcsOutput
	subnetPages []*ec2.DescribeSubnetsOutput
	failPage    int // 1-based page that fails; 0 is none
	vpcIDs      []string
	filters     []types.Filter
}

func (f *fakeEC2) DescribeVpcs(
	_ context.Context, input *ec2.DescribeVpcsInput, _ ...func(*ec2.Options),
) (*ec2.DescribeVpcsOutput, error) {
	f.vpcIDs = input.VpcIds
	index := pageIndex(input.NextToken)
	if index+1 == f.failPage {
		return nil, errors.New("page failed")
	}
	if index >= len(f.vpcPages) {
		return &ec2.DescribeVpcsOutput{}, nil
	}
	return f.vpcPages[index], nil
}

func (f *fakeEC2) DescribeSubnets(
	_ context.Context, input *ec2.DescribeSubnetsInput, _ ...func(*ec2.Options),
) (*ec2.DescribeSubnetsOutput, error) {
	f.filters = input.Filters
	index := pageIndex(input.NextToken)
	if index+1 == f.failPage {
		return nil, errors.New("page failed")
	}
	if index >= len(f.subnetPages) {
		return &ec2.DescribeSubnetsOutput{}, nil
	}
	return f.subnetPages[index], nil
}

func pageIndex(token *string) int {
	return len(aws.ToString(token))
}

// nextToken links a page to the next one; pageIndex reads it back.
func nextToken(index int) *string {
	return aws.String(strings.Repeat("p", index+1))
}

func vpc(id string, v4 map[string]types.VpcCidrBlockStateCode, v6 map[string]types.VpcCidrBlockStateCode) types.Vpc {
	out := types.Vpc{VpcId: aws.String(id)}
	for _, block := range slices.Sorted(maps.Keys(v4)) {
		out.CidrBlockAssociationSet = append(out.CidrBlockAssociationSet, types.VpcCidrBlockAssociation{
			CidrBlock: aws.String(block), CidrBlockState: &types.VpcCidrBlockState{State: v4[block]},
		})
	}
	for _, block := range slices.Sorted(maps.Keys(v6)) {
		out.Ipv6CidrBlockAssociationSet = append(out.Ipv6CidrBlockAssociationSet, types.VpcIpv6CidrBlockAssociation{
			Ipv6CidrBlock: aws.String(block), Ipv6CidrBlockState: &types.VpcCidrBlockState{State: v6[block]},
		})
	}
	return out
}

func collect(t *testing.T, client *fakeEC2, settings sources.Settings) ([]string, error) {
	t.Helper()
	plugin := awsvpc.Plugin{NewClient: func(context.Context, sources.Settings) (awsvpc.Client, error) {
		return client, nil
	}}
	observations, err := plugin.Collect(t.Context(), settings)
	out := make([]string, len(observations))
	for i, observation := range observations {
		out[i] = observation.Resource + " " + observation.Prefix.String()
	}
	return out, err
}

func TestEveryAssociationStateButFailedAndEndedCounts(t *testing.T) {
	t.Parallel()
	v4 := map[string]types.VpcCidrBlockStateCode{
		"10.0.0.0/16": types.VpcCidrBlockStateCodeAssociated, "10.1.0.0/16": types.VpcCidrBlockStateCodeAssociating,
		"10.2.0.0/16": types.VpcCidrBlockStateCodeDisassociating, "10.3.0.0/16": types.VpcCidrBlockStateCodeFailing,
		"10.4.0.0/16": types.VpcCidrBlockStateCodeFailed, "10.5.0.0/16": types.VpcCidrBlockStateCodeDisassociated,
	}
	v6 := map[string]types.VpcCidrBlockStateCode{
		"2001:db8::/56":       types.VpcCidrBlockStateCodeAssociated,
		"2001:db8:0:100::/56": types.VpcCidrBlockStateCodeFailed,
	}
	got, err := collect(t, &fakeEC2{vpcPages: []*ec2.DescribeVpcsOutput{{Vpcs: []types.Vpc{vpc("vpc-0a", v4, v6)}}}},
		sources.Settings{"region": "us-east-1"})
	want := []string{
		"vpc-0a 10.0.0.0/16", "vpc-0a 10.1.0.0/16", "vpc-0a 10.2.0.0/16", "vpc-0a 10.3.0.0/16", "vpc-0a 2001:db8::/56",
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("observations = %v, %v; want %v", got, err, want)
	}
}

func TestEveryPageIsRead(t *testing.T) {
	t.Parallel()
	associated := types.VpcCidrBlockStateCodeAssociated
	client := &fakeEC2{vpcPages: []*ec2.DescribeVpcsOutput{
		{Vpcs: []types.Vpc{vpc("vpc-0a", map[string]types.VpcCidrBlockStateCode{"10.0.0.0/16": associated}, nil)},
			NextToken: nextToken(0)},
		{Vpcs: []types.Vpc{vpc("vpc-0b", map[string]types.VpcCidrBlockStateCode{"10.20.0.0/16": associated}, nil)}},
	}}
	got, err := collect(t, client, sources.Settings{"region": "us-east-1"})
	if want := []string{"vpc-0a 10.0.0.0/16", "vpc-0b 10.20.0.0/16"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("observations = %v, %v; want %v", got, err, want)
	}
	client.failPage = 2
	if got, err = collect(t, client, sources.Settings{"region": "us-east-1"}); err == nil || len(got) != 0 {
		t.Errorf("a failed second page gave %v, %v; want an error and nothing from the first page", got, err)
	}
}

func TestSubnetsAndTheVPCFilter(t *testing.T) {
	t.Parallel()
	associated := types.VpcCidrBlockStateCodeAssociated
	client := &fakeEC2{
		vpcPages: []*ec2.DescribeVpcsOutput{{Vpcs: []types.Vpc{
			vpc("vpc-0a1b2c3d", map[string]types.VpcCidrBlockStateCode{"10.20.0.0/16": associated}, nil),
		}}},
		subnetPages: []*ec2.DescribeSubnetsOutput{{Subnets: []types.Subnet{{
			SubnetId: aws.String("subnet-0a"), CidrBlock: aws.String("10.20.0.0/24"),
			Ipv6CidrBlockAssociationSet: []types.SubnetIpv6CidrBlockAssociation{
				{Ipv6CidrBlock: aws.String("2001:db8::/64"), Ipv6CidrBlockState: &types.SubnetCidrBlockState{
					State: types.SubnetCidrBlockStateCodeAssociated,
				}},
				{Ipv6CidrBlock: aws.String("2001:db8:0:1::/64"), Ipv6CidrBlockState: &types.SubnetCidrBlockState{
					State: types.SubnetCidrBlockStateCodeDisassociated,
				}},
			},
		}}}},
	}
	got, err := collect(t, client, sources.Settings{"region": "us-east-1", "resource": "subnet", "vpc": "vpc-0a1b2c3d"})
	if want := []string{"subnet-0a 10.20.0.0/24", "subnet-0a 2001:db8::/64"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("observations = %v, %v; want %v", got, err, want)
	}
	if !slices.Equal(client.vpcIDs, []string{"vpc-0a1b2c3d"}) || len(client.filters) != 1 ||
		!slices.Equal(client.filters[0].Values, []string{"vpc-0a1b2c3d"}) {
		t.Errorf("asked for VPCs %v and subnets %+v, want only vpc-0a1b2c3d", client.vpcIDs, client.filters)
	}
}

func TestAMissingVPCFails(t *testing.T) {
	t.Parallel()
	for _, resource := range []string{"vpc", "subnet"} {
		_, err := collect(
			t,
			&fakeEC2{},
			sources.Settings{"region": "us-east-1", "resource": resource, "vpc": "vpc-0a1b2c3d"},
		)
		if err == nil {
			t.Errorf("resource=%s: a VPC that does not exist read as an empty network", resource)
		}
	}
}
