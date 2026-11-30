package collect_test

import (
	"context"
	"errors"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rshade/tsipam/internal/sources"
	"github.com/rshade/tsipam/internal/sources/collect"
)

// fake reads the behavior of each source from its "id" setting.
type fake struct {
	behave  map[string]func(context.Context) ([]sources.Observation, error)
	running atomic.Int32
	peak    atomic.Int32
}

func (*fake) Descriptor() sources.Descriptor {
	return sources.Descriptor{
		Type:     "fake",
		Settings: []sources.SettingSpec{{Name: "id", Kind: sources.KindString, Required: true}},
	}
}

func (f *fake) Collect(ctx context.Context, settings sources.Settings) ([]sources.Observation, error) {
	now := f.running.Add(1)
	defer f.running.Add(-1)
	for {
		peak := f.peak.Load()
		if now <= peak || f.peak.CompareAndSwap(peak, now) {
			break
		}
	}
	return f.behave[settings["id"]](ctx)
}

func (f *fake) collector(timeout time.Duration) collect.Collector {
	return collect.Collector{
		Lookup: func(sourceType string) (sources.Plugin, bool) {
			return f, sourceType == "fake"
		},
		Timeout: timeout,
	}
}

func declare(name string) collect.Declaration {
	return collect.Declaration{
		Tenant: "acme", Space: "prod", Name: name, Type: "fake", Settings: sources.Settings{"id": name},
	}
}

func failAfter(delay time.Duration) func(context.Context) ([]sources.Observation, error) {
	return func(context.Context) ([]sources.Observation, error) {
		time.Sleep(delay)
		return nil, sources.NewCollectionError(sources.ReasonDenied, "Describe", errors.New("denied"))
	}
}

func observe(prefix string) func(context.Context) ([]sources.Observation, error) {
	return func(context.Context) ([]sources.Observation, error) {
		return []sources.Observation{{Prefix: netip.MustParsePrefix(prefix), Resource: "vpc-1"}}, nil
	}
}

func blockUntilDone(ctx context.Context) ([]sources.Observation, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestTwoFailuresReportTheFirstInEitherOrder(t *testing.T) {
	t.Parallel()
	for name, delays := range map[string][2]time.Duration{
		"first fails first": {0, 20 * time.Millisecond},
		"first fails last":  {20 * time.Millisecond, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			plugin := &fake{behave: map[string]func(context.Context) ([]sources.Observation, error){
				"a": failAfter(delays[0]), "b": failAfter(delays[1]),
			}}
			_, err := plugin.collector(0).Collect(t.Context(), []collect.Declaration{declare("b"), declare("a")})
			failure, ok := errors.AsType[*collect.Error](err)
			if !ok || failure.Name != "a" {
				t.Fatalf("error = %v, want source a reported", err)
			}
			reason, _ := errors.AsType[*sources.CollectionError](err)
			if reason == nil || reason.Reason != sources.ReasonDenied {
				t.Errorf("error = %v, want reason denied kept", err)
			}
		})
	}
}

func TestTimeoutIsItsOwnReason(t *testing.T) {
	t.Parallel()
	plugin := &fake{behave: map[string]func(context.Context) ([]sources.Observation, error){"slow": blockUntilDone}}
	_, err := plugin.collector(10*time.Millisecond).Collect(t.Context(), []collect.Declaration{declare("slow")})
	reason, ok := errors.AsType[*sources.CollectionError](err)
	if _, named := errors.AsType[*collect.Error](err); !ok || !named || reason.Reason != sources.ReasonTimeout {
		t.Fatalf("error = %v, want a named timeout", err)
	}
}

func TestCallerCancellationIsNotASourceFailure(t *testing.T) {
	t.Parallel()
	plugin := &fake{behave: map[string]func(context.Context) ([]sources.Observation, error){"slow": blockUntilDone}}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(10*time.Millisecond, cancel)
	_, err := plugin.collector(time.Minute).Collect(ctx, []collect.Declaration{declare("slow")})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if _, named := errors.AsType[*collect.Error](err); named {
		t.Errorf("cancellation was reported as a source failure: %v", err)
	}
}

func TestEmptyAndFullResults(t *testing.T) {
	t.Parallel()
	plugin := &fake{behave: map[string]func(context.Context) ([]sources.Observation, error){
		"empty": func(context.Context) ([]sources.Observation, error) { return nil, nil },
		"full":  observe("10.20.0.0/16"),
	}}
	results, err := plugin.collector(0).Collect(t.Context(), []collect.Declaration{declare("empty"), declare("full")})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || len(results[0].Observations) != 0 || len(results[1].Observations) != 1 ||
		results[1].Name != "full" {
		t.Errorf("results = %+v, want an empty result then one observation, in declaration order", results)
	}
}

func TestReadsAreBoundedAndFailClosed(t *testing.T) {
	t.Parallel()
	pause := func(context.Context) ([]sources.Observation, error) {
		time.Sleep(5 * time.Millisecond)
		return nil, nil
	}
	plugin := &fake{behave: map[string]func(context.Context) ([]sources.Observation, error){}}
	var declarations []collect.Declaration
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		plugin.behave[name] = pause
		declarations = append(declarations, declare(name))
	}
	if _, err := plugin.collector(0).Collect(t.Context(), declarations); err != nil {
		t.Fatal(err)
	}
	if peak := plugin.peak.Load(); peak > collect.DefaultLimit {
		t.Errorf("%d sources were read at once, want at most %d", peak, collect.DefaultLimit)
	}
	for name, declaration := range map[string]collect.Declaration{
		"a host-bit prefix": declare("bad"),
		"an unknown type":   {Tenant: "acme", Space: "prod", Name: "x", Type: "other"},
		"invalid settings":  {Tenant: "acme", Space: "prod", Name: "y", Type: "fake"},
	} {
		plugin.behave["bad"] = observe("10.20.0.1/16")
		if _, err := plugin.collector(0).Collect(t.Context(), []collect.Declaration{declaration}); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
