package confx

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"go.uber.org/fx"
)

// AvailabilitySource reports current observations until ctx is canceled or the
// source closes. Intermediate observations may be coalesced. A zero unavailableSince means there is no confirmed failure.
type AvailabilitySource interface {
	WatchAvailability(ctx context.Context, observe func(unavailableSince, checkedAt time.Time))
}

type serializedShutdowner struct {
	mu   sync.Mutex
	base fx.Shutdowner
}

func (s *serializedShutdowner) Shutdown(opts ...fx.ShutdownOption) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.base.Shutdown(opts...)
}

type shutdownGate struct {
	mu          sync.Mutex
	cycle       uint64
	isRequested bool
}

func (s *shutdownGate) start(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cycle++
	s.isRequested = false
	return nil
}

func (s *shutdownGate) currentCycle() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cycle
}

func (s *shutdownGate) stopOnFailure(ctx context.Context, cycle uint64, sd fx.Shutdowner) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.isRequested || s.cycle != cycle || ctx.Err() != nil {
		return nil
	}

	if err := sd.Shutdown(fx.ExitCode(1)); err != nil {
		return err
	}

	s.isRequested = true
	return nil
}

// ShutdownModule installs a shared coordinator once at the Fx root. Rules
// share one successful shutdown request per lifecycle start. Other callers of the
// decorated fx.Shutdowner retain their options and errors and are serialized.
func ShutdownModule() fx.Option {
	return Runtime(
		fx.Provide(func(lc fx.Lifecycle) *shutdownGate {
			gate := new(shutdownGate)
			lc.Append(fx.Hook{OnStart: gate.start})
			return gate
		}),
		fx.Decorate(func(base fx.Shutdowner) fx.Shutdowner { return &serializedShutdowner{base: base} }),
	)
}

// ShutdownOption configures a single availability-based shutdown rule.
type ShutdownOption func(*shutdownOptions)

type shutdownOptions struct {
	onError func(error)
}

// WithShutdownErrorHandler calls handler with the original error after each
// failed shutdown attempt. It runs synchronously and should return promptly.
// A handler shared by multiple rules may be called concurrently. The last
// handler configured for a rule wins; nil disables error reporting.
func WithShutdownErrorHandler(handler func(error)) ShutdownOption {
	return func(opts *shutdownOptions) { opts.onError = handler }
}

// StopOnUnavailable observes the named source (empty for an untagged source).
// It consumes completed checks from the source without probing the dependency.
// When a check confirms continuous unavailability for at least failureAfter,
// the rule requests shutdown through Fx with exit code 1. Install [ShutdownModule] at the root.
// Failed requests may be retried on the next qualifying observation. Errors
// are only reported to the optional handler.
func StopOnUnavailable[T AvailabilitySource](name string, failureAfter time.Duration, options ...ShutdownOption) fx.Option {
	if failureAfter <= 0 {
		return Runtime(fx.Error(errors.New("failureAfter must be positive")))
	}

	var opts shutdownOptions
	for _, option := range options {
		if option != nil {
			option(&opts)
		}
	}

	tag := ""
	if len(name) != 0 {
		tag = fmt.Sprintf("name:%q", name)
	}

	register := func(source T, lc fx.Lifecycle, gate *shutdownGate, sd fx.Shutdowner) {
		registerAvailabilityWatcher(
			lc,
			source,
			gate,
			sd,
			failureAfter,
			opts.onError,
		)
	}

	return Runtime(fx.Invoke(fx.Annotate(register, fx.ParamTags(tag, "", "", ""))))
}

func registerAvailabilityWatcher(
	lc fx.Lifecycle,
	source AvailabilitySource,
	gate *shutdownGate,
	sd fx.Shutdowner,
	failureAfter time.Duration,
	onError func(error),
) {
	var cancel context.CancelFunc
	var watcherDone <-chan struct{}

	lc.Append(fx.Hook{
		OnStart: func(startCtx context.Context) error {
			if cancel != nil {
				cancel()
				select {
				case <-watcherDone:
				case <-startCtx.Done():
					return startCtx.Err()
				}
			}

			if err := startCtx.Err(); err != nil {
				return err
			}

			ctx, stop := context.WithCancel(context.Background())
			cancel = stop
			runDone := make(chan struct{})
			watcherDone = runDone
			cycle := gate.currentCycle()

			go func() {
				defer close(runDone)
				source.WatchAvailability(ctx, func(failureStartedAt, checkedAt time.Time) {
					if failureStartedAt.IsZero() || checkedAt.Sub(failureStartedAt) < failureAfter {
						return
					}

					if err := gate.stopOnFailure(ctx, cycle, sd); err != nil && onError != nil {
						onError(err)
					}
				})
			}()

			return nil
		},
		OnStop: func(ctx context.Context) error {
			cancel()
			select {
			case <-watcherDone:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	})
}
