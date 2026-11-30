package awsvpc_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"

	"github.com/rshade/tsipam/internal/sources"
	"github.com/rshade/tsipam/internal/sources/awsvpc"
)

const leakedIdentity = "arn:aws:iam::123456789012:user/alice"

// ec2Error answers every request with one EC2 error response.
func ec2Error(status int, code string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		fmt.Fprintf(w, `<Response><Errors><Error><Code>%s</Code><Message>%s is not allowed; body text</Message>`+
			`</Error></Errors><RequestID>req-1</RequestID></Response>`, code, leakedIdentity)
	}
}

func collectFrom(
	ctx context.Context, t *testing.T, handler http.Handler, credentials aws.CredentialsProvider,
) error {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	cfg := aws.Config{Region: "us-east-1", Credentials: credentials, BaseEndpoint: aws.String(server.URL)}
	plugin := awsvpc.Plugin{NewClient: func(context.Context, sources.Settings) (awsvpc.Client, error) {
		return awsvpc.ClientFromConfig(cfg, func(o *ec2.Options) { o.RetryMaxAttempts = 1 }), nil
	}}
	_, err := plugin.Collect(ctx, sources.Settings{"region": "us-east-1"})
	return err
}

func staticCredentials() aws.CredentialsProvider {
	return aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
		return aws.Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "secret", Source: "test"}, nil
	})
}

func TestFailuresSayWhatToFixAndLeakNothing(t *testing.T) {
	t.Parallel()
	noCredentials := aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
		return aws.Credentials{}, errors.New("no credentials in " + leakedIdentity)
	})
	slow := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(300 * time.Millisecond):
		}
	})
	for name, check := range map[string]struct {
		handler     http.Handler
		credentials aws.CredentialsProvider
		timeout     time.Duration
		want        sources.Reason
	}{
		"401":            {handler: ec2Error(http.StatusUnauthorized, "AuthFailure"), want: sources.ReasonCredentials},
		"403":            {handler: ec2Error(http.StatusForbidden, "UnauthorizedOperation"), want: sources.ReasonDenied},
		"503":            {handler: ec2Error(http.StatusServiceUnavailable, "Unavailable"), want: sources.ReasonFailed},
		"throttling":     {handler: ec2Error(http.StatusServiceUnavailable, "RequestLimitExceeded"), want: sources.ReasonThrottled},
		"timeout":        {handler: slow, timeout: 50 * time.Millisecond, want: sources.ReasonTimeout},
		"no credentials": {handler: ec2Error(http.StatusOK, "x"), credentials: noCredentials, want: sources.ReasonCredentials},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			if check.timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, check.timeout)
				defer cancel()
			}
			credentials := check.credentials
			if credentials == nil {
				credentials = staticCredentials()
			}
			assertFailure(t, collectFrom(ctx, t, check.handler, credentials), check.want)
		})
	}
}

// assertFailure checks a failure's reason, that it holds no identity or
// response text, and that a denial names the permission it lacks.
func assertFailure(t *testing.T, err error, want sources.Reason) {
	t.Helper()
	failure, ok := errors.AsType[*sources.CollectionError](err)
	if !ok || failure.Reason != want {
		t.Fatalf("error = %v, want reason %s", err, want)
	}
	for _, leak := range []string{"123456789012", "arn:", "alice", "body text", "req-1"} {
		if strings.Contains(err.Error(), leak) {
			t.Errorf("error %q leaks %q", err, leak)
		}
	}
	if want == sources.ReasonDenied && !strings.Contains(err.Error(), "ec2:DescribeVpcs") {
		t.Errorf("denial %q does not name the missing permission", err)
	}
}
