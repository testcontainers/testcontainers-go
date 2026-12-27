package wait

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"time"
)

// Implement interface
var (
	_ Strategy        = (*AnyMultiStrategy)(nil)
	_ StrategyTimeout = (*AnyMultiStrategy)(nil)
)

type AnyMultiStrategy struct {
	// all Strategies should have a startupTimeout to avoid waiting infinitely
	timeout  *time.Duration
	deadline *time.Duration

	// additional properties
	Strategies []Strategy
}

// WithStartupTimeoutDefault sets the default timeout for all inner wait strategies.
func (ms *AnyMultiStrategy) WithStartupTimeoutDefault(timeout time.Duration) *AnyMultiStrategy {
	ms.timeout = &timeout
	return ms
}

// WithDeadline sets a time.Duration which limits all wait strategies.
func (ms *AnyMultiStrategy) WithDeadline(deadline time.Duration) *AnyMultiStrategy {
	ms.deadline = &deadline
	return ms
}

// ForAny returns a WaitStrategy that waits for any of the supplied conditions
// to become true (after which it cancels the remaining ones).
//
// Failures are not permitted: any strategy which fails will have its error
// immediately returned.
func ForAny(strategies ...Strategy) *AnyMultiStrategy {
	return &AnyMultiStrategy{
		Strategies: strategies,
	}
}

func (ms *AnyMultiStrategy) Timeout() *time.Duration {
	return ms.timeout
}

// String returns a human-readable description of the wait strategy.
func (ms *AnyMultiStrategy) String() string {
	if len(ms.Strategies) == 0 {
		return "any of: (none)"
	}

	var strategies []string
	for _, strategy := range ms.Strategies {
		if isNilStrategy(strategy) {
			continue
		}
		if s, ok := strategy.(fmt.Stringer); ok {
			strategies = append(strategies, s.String())
		} else {
			strategies = append(strategies, fmt.Sprintf("%T", strategy))
		}
	}

	// Always include "any of:" prefix to make it clear this is a AnyMultiStrategy
	// even when there's only one strategy after filtering out nils.
	return "any of: [" + strings.Join(strategies, ", ") + "]"
}

func (ms *AnyMultiStrategy) WaitUntilReady(ctx context.Context, target StrategyTarget) error {
	if len(ms.Strategies) == 0 {
		return errors.New("no wait strategy supplied")
	}

	ctx, cancelAll := context.WithCancel(ctx)
	defer cancelAll() // All remaining strategies will stop when this fires.

	if ms.deadline != nil {
		var cancelDeadline context.CancelFunc
		ctx, cancelDeadline = context.WithTimeout(ctx, *ms.deadline)
		defer cancelDeadline()
	}

	resCh := make(chan error, len(ms.Strategies))
	var valid int
	var wg sync.WaitGroup

	for _, strategy := range ms.Strategies {
		if isNilStrategy(strategy) {
			// A module could be appending strategies after part of the container initialization,
			// and use wait.ForAny on a not initialized strategy.
			// In this case, we just skip the nil strategy.
			continue
		}
		valid++

		strategyCtx := ctx
		// Set default Timeout when strategy implements StrategyTimeout
		if st, ok := strategy.(StrategyTimeout); ok {
			if ms.Timeout() != nil && st.Timeout() == nil {
				var cancelStrategy context.CancelFunc
				strategyCtx, cancelStrategy = context.WithTimeout(ctx, *ms.Timeout())
				defer cancelStrategy()
			}
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			resCh <- strategy.WaitUntilReady(strategyCtx, target)
		}()
	}

	if valid == 0 {
		return nil
	}

	var err error
	select {
	case err = <-resCh:
	case <-ctx.Done():
		err = fmt.Errorf("timed out waiting for strategies: %w", ctx.Err())
	}

	// Stop the remaining strategies and wait for them to exit, so that none of
	// them touches the target or the caller's state after this method returns.
	cancelAll()
	wg.Wait()

	return err
}

// isNilStrategy reports whether the strategy is nil, or a typed nil of a
// nil-capable kind. Non-pointer implementations (e.g. structs) are never nil.
func isNilStrategy(strategy Strategy) bool {
	if strategy == nil {
		return true
	}

	switch v := reflect.ValueOf(strategy); v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice, reflect.UnsafePointer:
		return v.IsNil()
	default:
		return false
	}
}
