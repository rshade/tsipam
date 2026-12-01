//go:build smoke

package smoke_test

import (
	"fmt"
	"os"
	"testing"
)

const (
	envLiveAWS       = "TSIPAM_LIVE_AWS"
	envLiveAWSRegion = "TSIPAM_LIVE_AWS_REGION"
)

// TestLiveAWSVPCSource reads one real region through the aws-vpc source. It
// only describes VPCs, writes nothing but its own temporary registry, and runs
// only when TSIPAM_LIVE_AWS=1 and TSIPAM_LIVE_AWS_REGION name a region whose
// credentials the standard AWS environment holds. CI compiles it and never
// sets those variables.
func TestLiveAWSVPCSource(t *testing.T) {
	t.Parallel()
	if os.Getenv(envLiveAWS) != "1" {
		t.Skipf("set %s=1 and %s, with AWS credentials, to read a real region", envLiveAWS, envLiveAWSRegion)
	}
	region := os.Getenv(envLiveAWSRegion)
	if region == "" {
		t.Skipf("%s is set but %s is not", envLiveAWS, envLiveAWSRegion)
	}
	reg := newRegistry(t)
	reg.write(t, fmt.Sprintf(`{"tenants": {"smoke": {"addressSpaces": {"aws": {
		"sources": {"live": {"type": "aws-vpc", "settings": {"region": %q}}},
	}}}}}`, region))

	res := run(t, map[string]string{}, reg.args("plan", "--only", "smoke/aws", flagFormat, formatJSON)...)
	expect(t, res, exitOK)
	var cmp struct {
		Excluded []string `json:"excluded"`
		Entries  []struct {
			State  string `json:"state"`
			Origin string `json:"origin"`
		} `json:"entries"`
	}
	decodeEnvelope(t, res.stdout).field(t, "comparison", &cmp)
	for _, entry := range cmp.Entries {
		// The space holds no pool, so every VPC block the region reports is unplanned.
		if entry.Origin != "sources" || entry.State != "unreserved_but_live" {
			t.Errorf("entry %+v, want an unreserved_but_live row from the source", entry)
		}
	}
	t.Logf("VPC blocks reported: %d", len(cmp.Entries))
}
