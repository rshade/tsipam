// Package descriptor is the aws-vpc plugin's Descriptor, as data. It is a
// package of its own so that validating a declaration never links the AWS SDK.
package descriptor

import "github.com/rshade/tsipam/internal/sources"

// Type is the aws-vpc source type.
const Type = "aws-vpc"

// Resource values.
const (
	ResourceVPC    = "vpc"
	ResourceSubnet = "subnet"
)

// Descriptor returns the aws-vpc Descriptor.
func Descriptor() sources.Descriptor {
	return sources.Descriptor{
		Type:    Type,
		Summary: "IPv4 and IPv6 blocks of the VPCs, or their subnets, in one AWS region",
		Settings: []sources.SettingSpec{
			{Name: "region", Kind: sources.KindPattern, Required: true, Pattern: `[a-z]{2}(-[a-z]+)+-[0-9]+`},
			{Name: "vpc", Kind: sources.KindPattern, Pattern: `vpc-[0-9a-f]{8}([0-9a-f]{9})?`},
			{
				Name: "resource", Kind: sources.KindEnum, Allowed: []string{ResourceVPC, ResourceSubnet},
				Default: ResourceVPC,
			},
			{Name: "profile", Kind: sources.KindPattern, Pattern: `[A-Za-z0-9][A-Za-z0-9._@+-]{0,127}`},
		},
		Evidence: []string{ResourceVPC, ResourceSubnet},
	}
}
