// Package collect reads declared sources through their plugins: a few at a
// time, each under its own deadline and span, and fails closed when any of
// them fails or returns malformed data.
package collect

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/rshade/tsipam/internal/sources"
)

const (
	tracerName = "github.com/rshade/tsipam/internal/sources/collect"
	// DefaultLimit is how many sources are read at once.
	DefaultLimit = 4
	// DefaultTimeout bounds one source's read, credential resolution included.
	DefaultTimeout = 30 * time.Second
)

// Declaration is one source to read.
type Declaration struct {
	Tenant   string
	Space    string
	Name     string
	Type     string
	Settings sources.Settings
}

// Result is what one source reported.
type Result struct {
	Declaration

	Observations []sources.Observation
}

// Lookup finds the plugin of a source type.
type Lookup func(sourceType string) (sources.Plugin, bool)

// Error is the failure of one source. Its message names the source, its space,
// and its tenant, and holds the plugin's failure, which carries no setting
// value or provider text.
type Error struct {
	Tenant string
	Space  string
	Name   string
	Type   string
	Err    error
}

func (e *Error) Error() string {
	return fmt.Sprintf("source %q (%s) of space %q in tenant %q: %v", e.Name, e.Type, e.Space, e.Tenant, e.Err)
}

func (e *Error) Unwrap() error { return e.Err }

// Collector reads sources. The zero value uses DefaultLimit and DefaultTimeout.
type Collector struct {
	Lookup  Lookup
	Limit   int
	Timeout time.Duration
}

var errMalformed = errors.New("returned a malformed prefix")

// Collect reads every declaration and returns the results in declaration
// order. A failure does not cancel the others, because the one reported is
// the first by tenant, space, and name, which is known only when all have
// finished. A canceled ctx returns its own error.
func (c Collector) Collect(ctx context.Context, declarations []Declaration) ([]Result, error) {
	limit := cmp.Or(c.Limit, DefaultLimit)
	results := make([]Result, len(declarations))
	failures := make([]error, len(declarations))
	slots := make(chan struct{}, limit)
	var group sync.WaitGroup
	for index, declaration := range declarations {
		group.Go(func() {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				failures[index] = ctx.Err()
				return
			}
			defer func() { <-slots }()
			observations, err := c.read(ctx, declaration)
			results[index] = Result{Declaration: declaration, Observations: observations}
			failures[index] = err
		})
	}
	group.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := firstFailure(declarations, failures); err != nil {
		return nil, err
	}
	return results, nil
}

func (c Collector) read(ctx context.Context, declaration Declaration) ([]sources.Observation, error) {
	tracer := trace.SpanFromContext(ctx).TracerProvider().Tracer(tracerName)
	ctx, span := tracer.Start(ctx, "collect source", trace.WithSpanKind(trace.SpanKindClient))
	defer span.End()
	observations, err := c.readPlugin(ctx, declaration)
	if err != nil {
		span.SetStatus(codes.Error, "")
		return nil, &Error{
			Tenant: declaration.Tenant, Space: declaration.Space, Name: declaration.Name,
			Type: declaration.Type, Err: err,
		}
	}
	return observations, nil
}

func (c Collector) readPlugin(ctx context.Context, declaration Declaration) ([]sources.Observation, error) {
	if c.Lookup == nil {
		return nil, sources.NewCollectionError(sources.ReasonFailed, "", errors.New("no plugin catalog"))
	}
	plugin, ok := c.Lookup(declaration.Type)
	if !ok {
		return nil, sources.NewCollectionError(sources.ReasonFailed, "", errors.New("no plugin for the source type"))
	}
	if err := plugin.Descriptor().Validate(declaration.Settings); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(c.Timeout, DefaultTimeout))
	defer cancel()
	observations, err := plugin.Collect(ctx, declaration.Settings)
	switch {
	case err == nil:
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, sources.NewCollectionError(sources.ReasonTimeout, "", err)
	case errors.As(err, new(*sources.CollectionError)):
		return nil, err
	default:
		return nil, sources.NewCollectionError(sources.ReasonFailed, "", err)
	}
	for _, observation := range observations {
		if !observation.Prefix.IsValid() || observation.Prefix.Masked() != observation.Prefix {
			return nil, sources.NewCollectionError(sources.ReasonFailed, "", errMalformed)
		}
	}
	return observations, nil
}

// firstFailure returns the failure of the first declaration by tenant, space,
// and name, so that the same one is reported whatever order they failed in.
func firstFailure(declarations []Declaration, failures []error) error {
	order := make([]int, len(declarations))
	for index := range order {
		order[index] = index
	}
	slices.SortFunc(order, func(a, b int) int {
		left, right := declarations[a], declarations[b]
		return cmp.Or(
			cmp.Compare(left.Tenant, right.Tenant),
			cmp.Compare(left.Space, right.Space),
			cmp.Compare(left.Name, right.Name),
		)
	})
	for _, index := range order {
		if failures[index] != nil {
			return failures[index]
		}
	}
	return nil
}
