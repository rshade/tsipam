package descriptor_test

import (
	"strings"
	"testing"

	"github.com/rshade/tsipam/internal/sources"
	"github.com/rshade/tsipam/internal/sources/awsvpc/descriptor"
)

func TestSettings(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		settings sources.Settings
		want     string
	}{
		{"region only", sources.Settings{"region": "us-east-1"}, ""},
		{"every setting", sources.Settings{
			"region": "eu-central-1", "vpc": "vpc-0a1b2c3d4e5f60718", "resource": "subnet", "profile": "prod-ro",
		}, ""},
		{"short VPC ID", sources.Settings{"region": "us-gov-west-1", "vpc": "vpc-0a1b2c3d"}, ""},
		{"a missing region names it", sources.Settings{"vpc": "vpc-0a1b2c3d"}, `"region"`},
		{"an unknown resource", sources.Settings{"region": "us-east-1", "resource": "eni"}, `"resource"`},
		{
			"a credential is not a setting",
			sources.Settings{"region": "us-east-1", "secret_access_key": "x"},
			"no setting",
		},
		{"a malformed VPC ID", sources.Settings{"region": "us-east-1", "vpc": "vpc-xyz"}, `"vpc"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := descriptor.Descriptor().Validate(tc.settings)
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("Validate = %v, want nil", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Fatalf("Validate = %v, want an error naming %s", err, tc.want)
			}
		})
	}
}
