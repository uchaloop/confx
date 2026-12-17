package confx

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/fx"
)

// AvailabilitySource reports completed checks serially until ctx is canceled
// or the source closes. Report nil on success and the original error on failure.
// Each call is independent. Bound external operations, honor cancellation and
// never retain observe after returning.
type AvailabilitySource interface {
	WatchAvailability(ctx context.Context, observe func(error))
}

// ShutdownModule collects all [ShutdownOnUnavailable] rules at the application
// root. Register it once after infrastructure and before consumer modules.
// It decorates fx.Shutdowner to serialize calls, including direct calls
// by other consumers of the decorated shutdowner.
//
// Sources run concurrently. One successful shutdown request cancels all
// observations for this run. OnStop cancels the watchers and waits for them.
// If its context expires, OnStop returns the context error together with
// the causes recorded so far, without waiting for an in-flight request.
var ShutdownModule = fx.Options(
	fx.Decorate(
		func(base fx.Shutdowner) fx.Shutdowner { return &serializedShutdowner{base: base} },
	),

	fx.Module(
		"confx.shutdown",

		fx.Invoke(
			registerShutdown,
		),
	),
)

type serializedShutdowner struct {
	mu   sync.Mutex
	base fx.Shutdowner
}

type shutdownParams struct {
	fx.In

	Lifecycle  fx.Lifecycle
	Shutdowner fx.Shutdowner
	Rules      []shutdownRule `group:"confx.shutdown"`
}

type shutdownRule struct {
	source    AvailabilitySource
	threshold time.Duration
	label     string
}

type shutdownRun struct {
	ctx            context.Context
	cancel         context.CancelCauseFunc
	done           chan struct{}
	mu             sync.Mutex
	sd             fx.Shutdowner
	failedRequests map[*shutdownRule]error
	result         atomic.Pointer[error]
}

func makeShutdownRun(sd fx.Shutdowner) *shutdownRun {
	ctx, cancel := context.WithCancelCause(context.Background())

	return &shutdownRun{ctx: ctx, cancel: cancel, done: make(chan struct{}), sd: sd}
}

func (s *serializedShutdowner) Shutdown(opts ...fx.ShutdownOption) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.base.Shutdown(opts...)
}

// ShutdownOnUnavailable registers a rule for the named source (empty for
// untagged). The rule stays dormant without [ShutdownModule].
// A nonpositive failureAfter fails application construction even without that module.
//
// The first failed observation starts the interval. Success resets it.
// Only a subsequent failed observation can trigger shutdown. The rule
// neither probes the dependency nor schedules its own timer.
// When a check confirms continuous unavailability for at least failureAfter,
// the rule requests shutdown through Fx with exit code 1. Install [ShutdownModule] at the root.
// OnStop returns the outage cause to Fx. A failed delivery is retried on the
// next qualifying check. Recovery or successful delivery clears only that
// rule's pending failure. OnStop preserves pending failures from other rules.
func ShutdownOnUnavailable[T AvailabilitySource](name string, failureAfter time.Duration) fx.Option {
	if failureAfter <= 0 {
		return fx.Error(errors.New("failureAfter must be positive"))
	}

	label := reflect.TypeFor[T]().String()
	tag := ""
	if len(name) != 0 {
		tag = fmt.Sprintf("name:%q", name)
		label += fmt.Sprintf(" %q", name)
	}

	return fx.Provide(
		fx.Annotate(
			func(source T) shutdownRule {
				return shutdownRule{source: source, threshold: failureAfter, label: label}
			},
			fx.ParamTags(tag),
			fx.ResultTags(`group:"confx.shutdown"`),
		),
	)
}

func registerShutdown(p shutdownParams) {
	if len(p.Rules) == 0 {
		return
	}

	var run *shutdownRun

	p.Lifecycle.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			if run != nil {
				if err := run.wait(ctx); err != nil {
					return err
				}
			}
			if err := ctx.Err(); err != nil {
				return err
			}

			run = makeShutdownRun(p.Shutdowner)
			run.start(p.Rules)

			return nil
		},
		OnStop: func(ctx context.Context) error { return run.stop(ctx) },
	})
}

func (r *shutdownRun) start(rules []shutdownRule) {
	var wg sync.WaitGroup

	for _, rule := range rules {
		wg.Go(func() { r.watch(rule) })
	}

	go func() {
		wg.Wait()
		close(r.done)
	}()
}

func (r *shutdownRun) watch(rule shutdownRule) {
	var unavailableAt time.Time

	rule.source.WatchAvailability(r.ctx, func(err error) {
		if err == nil {
			if !unavailableAt.IsZero() {
				r.mu.Lock()
				if _, ok := r.failedRequests[&rule]; ok && r.ctx.Err() == nil {
					delete(r.failedRequests, &rule)
					r.publish(nil)
				}
				r.mu.Unlock()
				unavailableAt = time.Time{}
			}

			return
		}
		now := time.Now()
		if unavailableAt.IsZero() {
			unavailableAt = now

			return
		}
		if now.Sub(unavailableAt) < rule.threshold {
			return
		}

		cause := fmt.Errorf("%s unavailable for %s: %w", rule.label, now.Sub(unavailableAt), err)
		r.request(&rule, cause)
	})
}

func (r *shutdownRun) request(rule *shutdownRule, cause error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.ctx.Err() != nil {
		return
	}
	r.publish(cause)
	if err := r.sd.Shutdown(fx.ExitCode(1)); err != nil {
		if r.failedRequests == nil {
			r.failedRequests = make(map[*shutdownRule]error)
		}
		r.failedRequests[rule] = errors.Join(cause, err)
		r.publish(nil)

		return
	}
	delete(r.failedRequests, rule)
	r.publish(cause)
	r.cancel(cause)
}

func (r *shutdownRun) publish(current error) {
	for _, err := range r.failedRequests {
		current = errors.Join(current, err)
	}
	r.result.Store(&current)
}

func (r *shutdownRun) stop(ctx context.Context) error {
	err := r.wait(ctx)
	if result := r.result.Load(); result != nil {
		return errors.Join(*result, err)
	}

	return err
}

func (r *shutdownRun) wait(ctx context.Context) error {
	r.cancel(nil)

	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
