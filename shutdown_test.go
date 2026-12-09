package confx

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
)

type healthSample struct{ since, at time.Time }
type sampleSource chan healthSample

func (s sampleSource) WatchAvailability(ctx context.Context, observe func(time.Time, time.Time)) {
	for {
		select {
		case <-ctx.Done():
			return
		case sample, ok := <-s:
			if !ok {
				return
			}
			observe(sample.since, sample.at)
		}
	}
}

func TestStopOnUnavailable(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	primary := make(sampleSource)
	replica := make(sampleSource, 1)
	started := make(chan struct{}, 2)
	processed := make(chan struct{}, 1)
	source := availabilityFunc(func(ctx context.Context, observe func(time.Time, time.Time)) {
		started <- struct{}{}
		primary.WatchAvailability(ctx, func(since, at time.Time) {
			observe(since, at)
			processed <- struct{}{}
		})
	})
	rule := StopOnUnavailable[availabilityFunc]("primary", time.Minute)
	module := ShutdownModule()
	manifest, err := Manifest([]fx.Option{module, rule})
	require.NoError(t, err)
	require.Empty(t, manifest.Configs)

	app := fx.New(fx.NopLogger, module,
		fx.Supply(fx.Annotate(source, fx.ResultTags(`name:"primary"`)), fx.Annotate(availabilityFunc(replica.WatchAvailability), fx.ResultTags(`name:"replica"`))), rule)
	require.NoError(t, app.Err())
	require.Empty(t, started)
	signals := app.Wait()
	require.NoError(t, app.Start(ctx))
	defer func() {
		require.NoError(t, app.Stop(ctx))
		require.Empty(t, started, "unexpected extra subscription")
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	at := time.Now()
	replica <- healthSample{at, at.Add(time.Minute)}
	for _, sample := range []healthSample{{at, at.Add(time.Minute - time.Nanosecond)}, {time.Time{}, at.Add(time.Minute)}, {at.Add(2 * time.Minute), at.Add(2 * time.Minute)}} {
		select {
		case primary <- sample:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		select {
		case <-processed:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		select {
		case signal := <-signals:
			t.Fatalf("early shutdown: %v", signal)
		default:
		}
	}
	select {
	case primary <- healthSample{at.Add(2 * time.Minute), at.Add(3 * time.Minute)}:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case signal := <-signals:
		require.Equal(t, 1, signal.ExitCode)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

type countingShutdowner struct{ calls int }

func (c *countingShutdowner) Shutdown(...fx.ShutdownOption) error { c.calls++; return nil }

func TestShutdownGate(t *testing.T) {
	base := new(countingShutdowner)
	gate := new(shutdownGate)
	ctx := t.Context()
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() { _ = gate.stopOnFailure(ctx, 0, base) })
	}
	wg.Wait()
	if base.calls != 1 {
		t.Fatalf("requests: %d", base.calls)
	}
}

func TestInvalidShutdownRule(t *testing.T) {
	source := fx.Supply(make(sampleSource))
	for _, tc := range []struct {
		name         string
		dependencies fx.Option
		instance     string
		threshold    time.Duration
		want         string
	}{
		{"missing source", ShutdownModule(), "", time.Second, "confx.sampleSource"},
		{"missing primary", fx.Options(ShutdownModule(), fx.Supply(fx.Annotate(make(sampleSource), fx.ResultTags(`name:"replica"`)))), "primary", time.Second, `name="primary"`},
		{"missing coordinator", source, "", time.Second, "confx.shutdownGate"},
		{"zero threshold", fx.Options(source, ShutdownModule()), "", 0, "failureAfter must be positive"},
		{"negative threshold", fx.Options(source, ShutdownModule()), "", -time.Second, "failureAfter must be positive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := fx.New(fx.NopLogger, tc.dependencies, StopOnUnavailable[sampleSource](tc.instance, tc.threshold))
			require.ErrorContains(t, app.Err(), tc.want)
		})
	}
}

type failingSource struct{ observed chan struct{} }

func (s *failingSource) WatchAvailability(_ context.Context, observe func(time.Time, time.Time)) {
	at := time.Now()
	observe(at, at.Add(time.Second))
	close(s.observed)
}

func TestTwoRulesShareOneGate(t *testing.T) {
	primary, replica := &failingSource{make(chan struct{})}, &failingSource{make(chan struct{})}
	app := fx.New(fx.NopLogger, ShutdownModule(),
		fx.Supply(fx.Annotate(primary, fx.ResultTags(`name:"primary"`)), fx.Annotate(replica, fx.ResultTags(`name:"replica"`))),
		StopOnUnavailable[*failingSource]("primary", time.Second),
		StopOnUnavailable[*failingSource]("replica", time.Second),
	)

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	signal := app.Wait()
	if err := app.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := app.Stop(ctx); err != nil {
			t.Error(err)
		}
	}()

	for _, s := range []*failingSource{primary, replica} {
		select {
		case <-s.observed:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}

	select {
	case sig := <-signal:
		if sig.ExitCode != 1 {
			t.Fatal(sig)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	select {
	case sig := <-signal:
		t.Fatalf("duplicate shutdown: %v", sig)
	default:
	}
}

type availabilityFunc func(context.Context, func(time.Time, time.Time))

func (f availabilityFunc) WatchAvailability(ctx context.Context, observe func(time.Time, time.Time)) {
	f(ctx, observe)
}

func TestShutdownAcrossStarts(t *testing.T) {
	for range 2 {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		observed := make(chan struct{}, 2)
		base := new(countingShutdowner)
		source := availabilityFunc(func(_ context.Context, observe func(time.Time, time.Time)) {
			at := time.Now()
			observe(at, at.Add(time.Second))
			observed <- struct{}{}
		})
		app := fx.New(fx.NopLogger, ShutdownModule(), fx.Supply(source), fx.Module("policy",
			fx.Decorate(func(fx.Shutdowner) fx.Shutdowner { return base }),
			StopOnUnavailable[availabilityFunc]("", time.Second), StopOnUnavailable[availabilityFunc]("", time.Second)))
		for cycle := 1; cycle <= 2; cycle++ {
			if err := app.Start(ctx); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				select {
				case <-observed:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			if err := app.Stop(ctx); err != nil {
				t.Fatal(err)
			}
			if base.calls != cycle {
				t.Fatalf("cycle %d: %d shutdown requests", cycle, base.calls)
			}
		}
	}
}

func TestStaleShutdownRequest(t *testing.T) {
	gate := new(shutdownGate)
	base := new(countingShutdowner)
	old := gate.currentCycle()
	gate.start(t.Context())
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	gate.stopOnFailure(t.Context(), old, base)
	gate.stopOnFailure(canceled, gate.currentCycle(), base)
	require.Zero(t, base.calls)
	require.NoError(t, gate.stopOnFailure(t.Context(), gate.currentCycle(), base))
	require.Equal(t, 1, base.calls)
}

func TestRestartAfterSkippedRuleStop(t *testing.T) {
	for _, tc := range []struct {
		name    string
		delayed bool
	}{{"recovers", false}, {"deadline", true}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				stopCtx, interrupt := context.WithCancel(t.Context())
				defer interrupt()
				release := make(chan struct{})
				defer close(release)
				var runs int
				var active atomic.Bool
				var first context.Context
				shutdown := new(countingShutdowner)
				source := availabilityFunc(func(ctx context.Context, observe func(time.Time, time.Time)) {
					if active.Swap(true) {
						t.Error("overlapping watchers")
					}
					defer active.Store(false)
					runs++
					if runs == 1 {
						first = ctx
						select {
						case <-ctx.Done():
						case <-release:
							return
						}
						if tc.delayed {
							<-release
						}
						return
					}
					at := time.Now()
					observe(at, at.Add(time.Second))
				})
				app := fx.New(fx.NopLogger, ShutdownModule(), fx.Supply(source), fx.Module("policy",
					fx.Decorate(func(fx.Shutdowner) fx.Shutdowner { return shutdown }),
					StopOnUnavailable[availabilityFunc]("", time.Second),
					fx.Invoke(func(lc fx.Lifecycle) { lc.Append(fx.StopHook(interrupt)) })))
				if err := app.Start(t.Context()); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				if err := app.Stop(stopCtx); !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
				synctest.Wait()
				if first.Err() != nil {
					t.Fatal("watcher was canceled before restart")
				}
				startCtx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				err := app.Start(startCtx)
				synctest.Wait()
				if tc.delayed {
					if !errors.Is(err, context.DeadlineExceeded) || runs != 1 || first.Err() == nil {
						t.Fatalf("restart: %v, runs: %d, watcher: %v", err, runs, first.Err())
					}
					return
				}
				if err != nil || runs != 2 || shutdown.calls != 1 {
					t.Fatalf("restart: %v, runs: %d, requests: %d", err, runs, shutdown.calls)
				}
				if err := app.Stop(t.Context()); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

func TestStopWaitsForAvailabilityWatcher(t *testing.T) {
	for _, outcome := range []string{"released", "deadline"} {
		t.Run(outcome, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				release := make(chan struct{})
				canceled := false
				source := availabilityFunc(func(ctx context.Context, _ func(time.Time, time.Time)) {
					<-ctx.Done()
					canceled = true
					<-release
				})
				app := fx.New(fx.NopLogger, ShutdownModule(), fx.Supply(source), StopOnUnavailable[availabilityFunc]("", time.Minute))
				require.NoError(t, app.Start(t.Context()))
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				result := make(chan error, 1)
				go func() { result <- app.Stop(ctx) }()
				synctest.Wait()
				require.True(t, canceled)
				require.Empty(t, result)

				if outcome == "deadline" {
					defer close(release)
					time.Sleep(time.Second)
					require.ErrorIs(t, <-result, context.DeadlineExceeded)
				} else {
					close(release)
					require.NoError(t, <-result)
				}
			})
		})
	}
}

func TestShutdownModuleSerializesDirectCalls(t *testing.T) {
	firstOption, secondOption := fx.ExitCode(7), fx.ExitCode(9)
	failure := errors.New("second shutdown failed")
	entered := make(chan []fx.ShutdownOption, 2)
	release := make(chan struct{})
	var unblock sync.Once
	defer unblock.Do(func() { close(release) })
	base := shutdownFunc(func(opts ...fx.ShutdownOption) error {
		entered <- opts
		if len(opts) == 1 && opts[0] == firstOption {
			<-release
			return nil
		}
		return failure
	})

	var client fx.Shutdowner
	app := fx.New(fx.NopLogger, fx.Decorate(func(fx.Shutdowner) fx.Shutdowner { return base }),
		fx.Module("clients", ShutdownModule(), fx.Populate(&client)))
	require.NoError(t, app.Err())
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { first <- client.Shutdown(firstOption) }()
	require.Equal(t, []fx.ShutdownOption{firstOption}, <-entered)
	started := make(chan struct{})
	go func() { close(started); second <- client.Shutdown(secondOption) }()
	<-started
	select {
	case opts := <-entered:
		t.Fatalf("overlapping shutdown: %v", opts)
	case <-time.After(25 * time.Millisecond):
	}

	unblock.Do(func() { close(release) })
	require.NoError(t, <-first)
	require.ErrorIs(t, <-second, failure)
	require.Equal(t, []fx.ShutdownOption{secondOption}, <-entered)
}

type shutdownFunc func(...fx.ShutdownOption) error

func (f shutdownFunc) Shutdown(opts ...fx.ShutdownOption) error { return f(opts...) }

func TestShutdownGateRetriesAfterFailure(t *testing.T) {
	var gate shutdownGate
	errAttempt := errors.New("shutdown failed")
	calls := 0
	stop := shutdownFunc(func(...fx.ShutdownOption) error {
		calls++
		if calls == 1 {
			return errAttempt
		}
		return nil
	})

	if err := gate.stopOnFailure(t.Context(), 0, stop); !errors.Is(err, errAttempt) {
		t.Fatalf("first attempt = %v, want %v", err, errAttempt)
	}
	for range 2 {
		if err := gate.stopOnFailure(t.Context(), 0, stop); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Fatalf("shutdown calls = %d, want 2", calls)
	}
}

type retryFixture struct {
	primary, replica sampleSource
	calls            int
}

func makeRetryFixture(t *testing.T, failures []error, opts ...ShutdownOption) *retryFixture {
	t.Helper()
	f := &retryFixture{primary: make(sampleSource), replica: make(sampleSource)}
	stop := shutdownFunc(func(...fx.ShutdownOption) error {
		f.calls++
		if f.calls <= len(failures) {
			return failures[f.calls-1]
		}
		return nil
	})
	app := fx.New(
		fx.NopLogger,
		ShutdownModule(),
		fx.Supply(
			fx.Annotate(f.primary, fx.ResultTags(`name:"primary"`)),
			fx.Annotate(f.replica, fx.ResultTags(`name:"replica"`)),
		),
		fx.Module(
			"policy",
			fx.Decorate(func(fx.Shutdowner) fx.Shutdowner { return stop }),
			StopOnUnavailable[sampleSource]("primary", time.Minute, opts...),
			StopOnUnavailable[sampleSource]("replica", time.Minute),
		),
	)
	require.NoError(t, app.Start(t.Context()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		require.NoError(t, app.Stop(ctx))
	})
	return f
}

func (s sampleSource) report(since, at time.Time) {
	s <- healthSample{since, at}
	synctest.Wait()
}

// Scenario: Without an error handler, a retry requires a new observation
// Given primary has a one-minute unavailability threshold and no error handler
// And Shutdown returned an error after one minute of continuous unavailability
// When another minute passes without observations
// Then the shutdown request count remains at one
// When a new check confirms the same ongoing outage
// Then the rule makes a second shutdown request
func TestStopOnUnavailableRetryNeedsObservation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := makeRetryFixture(t, []error{errors.New("first attempt")})
		start := time.Now()
		f.primary.report(start, start.Add(time.Minute))
		time.Sleep(time.Minute)
		synctest.Wait()
		require.Equal(t, 1, f.calls)

		f.primary.report(start, start.Add(2*time.Minute))
		require.Equal(t, 2, f.calls)
	})
}

// Scenario: The handler receives the original error from each failed attempt
// Given the rule for primary uses WithShutdownErrorHandler
// When three successive checks confirm unavailability beyond the threshold
// And Shutdown returns error A, then error B, then succeeds
// Then the handler receives the original errors A and B once each in order
// And the successful attempt does not invoke the handler
func TestStopOnUnavailableRetryReportsEachError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first, second := errors.New("first"), errors.New("second")
		var reported []error
		f := makeRetryFixture(t, []error{first, second}, WithShutdownErrorHandler(func(err error) { reported = append(reported, err) }))
		start := time.Now()
		for i := 1; i <= 3; i++ {
			f.primary.report(start, start.Add(time.Minute+time.Duration(i)*time.Second))
		}

		require.Equal(t, 3, f.calls)
		require.Len(t, reported, 2)
		require.Same(t, first, reported[0])
		require.Same(t, second, reported[1])
	})
}

// Scenario: Recovery resets the time counted toward the threshold
// Given the threshold is one minute and the first shutdown attempt returned an error
// When a check confirms that primary has recovered
// And subsequent checks confirm a new outage lasting up to and including 59 seconds
// Then the shutdown request count remains at one
// When a check confirms the new outage has lasted exactly one minute
// Then the rule makes a second shutdown request
func TestStopOnUnavailableRetryResetsAfterRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := makeRetryFixture(t, []error{errors.New("first attempt")})
		start := time.Now()
		f.primary.report(start, start.Add(time.Minute))
		f.primary.report(time.Time{}, start.Add(2*time.Minute))
		start = start.Add(3 * time.Minute)
		f.primary.report(start, start)
		f.primary.report(start, start.Add(59*time.Second))
		require.Equal(t, 1, f.calls)

		f.primary.report(start, start.Add(time.Minute))
		require.Equal(t, 2, f.calls)
	})
}

// Scenario: Another rule can request shutdown successfully while the handler is busy
// Given Shutdown returned an error for primary and its error handler is still running
// When replica confirms an outage at its threshold
// Then the rule for replica successfully requests shutdown before the handler for primary returns
func TestStopOnUnavailableRetryWhileHandlerBlocked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		entered := make(chan struct{})
		f := makeRetryFixture(t, []error{errors.New("first attempt")}, WithShutdownErrorHandler(func(error) { close(entered); <-release }))
		defer close(release)
		start := time.Now()
		f.primary.report(start, start.Add(time.Minute))
		select {
		case <-entered:
		default:
			t.Fatal("handler did not start")
		}
		require.Equal(t, 1, f.calls)

		f.replica.report(start, start.Add(time.Minute))
		require.Equal(t, 2, f.calls)
	})
}

// Scenario: A successful retry ends shutdown attempts by all rules for the current run
// Given the first request during a primary outage returned an error and the retry succeeded
// When primary and replica each confirm unavailability again at their respective thresholds
// Then the total shutdown request count for this run remains at two
func TestStopOnUnavailableRetryStopsAllRulesAfterSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := makeRetryFixture(t, []error{errors.New("first attempt")})
		start := time.Now()
		f.primary.report(start, start.Add(time.Minute))
		f.primary.report(start, start.Add(2*time.Minute))
		require.Equal(t, 2, f.calls)

		f.primary.report(start, start.Add(3*time.Minute))
		f.replica.report(start, start.Add(3*time.Minute))
		require.Equal(t, 2, f.calls)
	})
}
