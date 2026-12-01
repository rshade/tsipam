package sources_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/rshade/tsipam/internal/sources"
)

func descriptor() sources.Descriptor {
	return sources.Descriptor{
		Type: "fake",
		Settings: []sources.SettingSpec{
			{Name: "region", Kind: sources.KindPattern, Required: true, Pattern: `[a-z]+-[0-9]`},
			{Name: "label", Kind: sources.KindString},
			{Name: "resource", Kind: sources.KindEnum, Allowed: []string{"vpc", "subnet"}},
			{Name: "deep", Kind: sources.KindBool},
		},
	}
}

func TestValidate(t *testing.T) {
	t.Parallel()
	const secret = "secret-value-1"
	cases := []struct {
		name     string
		settings sources.Settings
		want     string
	}{
		{"every kind", sources.Settings{"region": "us-1", "label": "x", "resource": "subnet", "deep": "true"}, ""},
		{"only the required", sources.Settings{"region": "us-1"}, ""},
		{"missing required", sources.Settings{"label": "x"}, `requires setting "region"`},
		{"unknown", sources.Settings{"region": "us-1", "token": secret}, `has no setting "token"`},
		{"pattern miss", sources.Settings{"region": secret}, `setting "region" has a value it does not accept`},
		{"pattern is anchored", sources.Settings{"region": "xus-1x"}, `setting "region"`},
		{"empty string", sources.Settings{"region": "us-1", "label": ""}, `setting "label" is empty`},
		{"enum miss", sources.Settings{"region": "us-1", "resource": secret}, `setting "resource"`},
		{"bool miss", sources.Settings{"region": "us-1", "deep": "yes"}, `setting "deep"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := descriptor().Validate(tc.settings)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("Validate = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) || !errors.Is(err, sources.ErrInvalidSettings) {
				t.Fatalf("Validate = %v, want an ErrInvalidSettings saying %q", err, tc.want)
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error %q contains a setting value", err)
			}
		})
	}
}

func TestParseSettings(t *testing.T) {
	t.Parallel()
	got, err := sources.ParseSettings([]string{"region=us-east-1", "vpc=vpc-1=2"})
	if err != nil || got["region"] != "us-east-1" || got["vpc"] != "vpc-1=2" {
		t.Fatalf("ParseSettings = %v, %v", got, err)
	}
	for _, pairs := range [][]string{{"region"}, {"=x"}, {"region=a", "region=b"}} {
		if _, parseErr := sources.ParseSettings(pairs); !errors.Is(parseErr, sources.ErrInvalidSettings) {
			t.Errorf("ParseSettings(%q) = %v, want ErrInvalidSettings", pairs, parseErr)
		} else if strings.Contains(parseErr.Error(), "=b") || strings.Contains(parseErr.Error(), "=a") {
			t.Errorf("ParseSettings(%q) error %q contains a value", pairs, parseErr)
		}
	}
}

func TestCollectionErrorKeepsItsCauseOutOfTheMessage(t *testing.T) {
	t.Parallel()
	cause := errors.New("arn:aws:iam::123456789012:user/alice is not authorized")
	err := sources.NewCollectionError(sources.ReasonDenied, "DescribeVpcs", cause)
	if got := err.Error(); got != "DescribeVpcs: source read denied" {
		t.Errorf("Error() = %q", got)
	}
	if !errors.Is(err, cause) {
		t.Error("the cause is not reachable through Unwrap")
	}
}
