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

var errDown = errors.New("unavailable")

type sampleSource chan error

type shutdownCounter struct{ calls int }

type availabilityFunc func(context.Context, func(error))

type shutdownFunc func(...fx.ShutdownOption) error

type retryFixture struct {
	primary, replica sampleSource
	calls            int
}

func makeRetryFixture(t *testing.T, failures []error) *retryFixture {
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

		fx.Decorate(
			func(fx.Shutdowner) fx.Shutdowner { return stop },
		),

		fx.Supply(
			fx.Annotate(
				f.primary,
				fx.ResultTags(`name:"primary"`),
			),

			fx.Annotate(
				f.replica,
				fx.ResultTags(`name:"replica"`),
			),
		),

		fx.Module(
			"policy",

			ShutdownModule,
			ShutdownOnUnavailable[sampleSource]("primary", time.Minute),
			ShutdownOnUnavailable[sampleSource]("replica", time.Minute),
		),
	)
	require.NoError(t, app.Start(t.Context()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		require.ErrorIs(t, app.Stop(ctx), errDown)
	})

	return f
}

func (s sampleSource) WatchAvailability(ctx context.Context, observe func(error)) {
	for {
		select {
		case <-ctx.Done():
			return
		case sample, ok := <-s:
			if !ok {
				return
			}
			observe(sample)
		}
	}
}

func (s sampleSource) report(err error) {
	s <- err
	synctest.Wait()
}

func (s sampleSource) outage() {
	s.report(errDown)
	time.Sleep(time.Minute)
	s.report(errDown)
}

func (c *shutdownCounter) Shutdown(...fx.ShutdownOption) error {
	c.calls++

	return nil
}

func (f availabilityFunc) WatchAvailability(ctx context.Context, observe func(error)) {
	f(ctx, observe)
}

func (f shutdownFunc) Shutdown(opts ...fx.ShutdownOption) error { return f(opts...) }

func TestShutdownOnUnavailable(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var starts atomic.Int32

	source := availabilityFunc(func(ctx context.Context, observe func(error)) {
		starts.Add(1)
		observe(errDown)
		time.Sleep(time.Millisecond)
		observe(errDown)
		<-ctx.Done()
	})
	rule := ShutdownOnUnavailable[availabilityFunc]("primary", time.Millisecond)
	manifest, err := Declare(
		ShutdownModule,
		rule,
	).Manifest()
	require.NoError(t, err)
	require.Empty(t, manifest.Configs)

	app := fx.New(
		fx.NopLogger,
		ShutdownModule,

		fx.Supply(
			fx.Annotate(
				source,
				fx.ResultTags(`name:"primary"`),
			),

			fx.Annotate(
				availabilityFunc(func(context.Context, func(error)) { t.Error("unexpected replica") }),
				fx.ResultTags(`name:"replica"`),
			),
		),
		rule,
	)
	require.NoError(t, app.Err())
	require.Zero(t, starts.Load())
	signals := app.Wait()
	require.NoError(t, app.Start(ctx))
	defer func() {
		err := app.Stop(ctx)
		require.ErrorIs(t, err, errDown)
		require.ErrorContains(t, err, `"primary" unavailable`)
	}()
	select {
	case signal := <-signals:
		require.Equal(t, 1, signal.ExitCode)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	require.EqualValues(t, 1, starts.Load())
}

func TestDormantShutdownRule(t *testing.T) {
	app := fx.New(
		fx.NopLogger,

		fx.Provide(
			func() sampleSource { panic("unexpected source resolution") },
		),
		ShutdownOnUnavailable[sampleSource]("", time.Minute),
	)
	require.NoError(t, app.Start(t.Context()))
	require.NoError(t, app.Stop(t.Context()))
}

func TestShutdownRunRequest(t *testing.T) {
	base := new(shutdownCounter)
	run := makeShutdownRun(base)
	var wg sync.WaitGroup

	for range 10 {
		wg.Go(func() { run.request(nil, errDown) })
	}
	wg.Wait()
	if base.calls != 1 {
		t.Fatalf("requests: %d", base.calls)
	}
}

func TestInvalidShutdownRule(t *testing.T) {
	source := fx.Options(
		ShutdownModule,

		fx.Supply(
			make(sampleSource),
		),
	)
	replica := fx.Options(
		ShutdownModule,

		fx.Supply(
			fx.Annotate(
				make(sampleSource),
				fx.ResultTags(`name:"replica"`),
			),
		),
	)

	tests := []struct {
		name         string
		dependencies fx.Option
		instance     string
		threshold    time.Duration
		want         string
	}{
		{name: "missing source", dependencies: ShutdownModule, threshold: time.Second, want: "confx.sampleSource"},
		{
			name:         "missing primary",
			dependencies: replica,
			instance:     "primary",
			threshold:    time.Second,
			want:         `name="primary"`,
		},
		{name: "zero threshold", dependencies: source, want: "failureAfter must be positive"},
		{
			name:         "negative threshold",
			dependencies: source,
			threshold:    -time.Second,
			want:         "failureAfter must be positive",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := fx.New(
				fx.NopLogger,
				tt.dependencies,
				ShutdownOnUnavailable[sampleSource](tt.instance, tt.threshold),
			)
			require.ErrorContains(t, app.Err(), tt.want)
		})
	}
}

func TestShutdownAcrossStarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		base := new(shutdownCounter)
		stopped := make(chan error, 2)
		source := availabilityFunc(func(ctx context.Context, observe func(error)) {
			observe(errDown)
			time.Sleep(time.Minute)
			observe(errDown)
			<-ctx.Done()
			stopped <- context.Cause(ctx)
		})
		app := fx.New(
			fx.NopLogger,

			fx.Decorate(
				func(fx.Shutdowner) fx.Shutdowner { return base },
			),

			fx.Module(
				"policy",

				ShutdownModule,

				fx.Supply(
					source,
				),
				ShutdownOnUnavailable[availabilityFunc]("", time.Minute),
				ShutdownOnUnavailable[availabilityFunc]("", time.Minute),
			),
		)
		for cycle := 1; cycle <= 2; cycle++ {
			require.NoError(t, app.Start(t.Context()))
			synctest.Wait()
			time.Sleep(time.Minute)
			synctest.Wait()
			require.Len(t, stopped, 2)
			for range 2 {
				require.ErrorIs(t, <-stopped, errDown)
			}
			require.ErrorIs(t, app.Stop(t.Context()), errDown)
			require.Equal(t, cycle, base.calls)
		}
	})
}

func TestStaleShutdownRequest(t *testing.T) {
	base := new(shutdownCounter)
	old := makeShutdownRun(base)
	old.cancel(nil)
	old.request(nil, errDown)
	require.Zero(t, base.calls)
	makeShutdownRun(base).request(nil, errDown)
	require.Equal(t, 1, base.calls)
}

func TestRestartAfterSkippedRuleStop(t *testing.T) {
	tests := []struct {
		name      string
		isDelayed bool
	}{
		{name: "recovers"},
		{name: "deadline", isDelayed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				stopCtx, interrupt := context.WithCancel(t.Context())
				defer interrupt()
				release := make(chan struct{})
				defer close(release)
				var (
					runs   int
					active atomic.Bool
					first  context.Context
				)

				shutdown := new(shutdownCounter)
				source := availabilityFunc(func(ctx context.Context, observe func(error)) {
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
						if tt.isDelayed {
							<-release
						}

						return
					}
					observe(errDown)
					time.Sleep(time.Millisecond)
					observe(errDown)
				})
				app := fx.New(
					fx.NopLogger,

					fx.Decorate(
						func(fx.Shutdowner) fx.Shutdowner { return shutdown },
					),

					fx.Module(
						"policy",

						ShutdownModule,

						fx.Supply(
							source,
						),
						ShutdownOnUnavailable[availabilityFunc]("", time.Millisecond),

						fx.Invoke(
							func(lc fx.Lifecycle) { lc.Append(fx.StopHook(interrupt)) },
						),
					),
				)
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
				if tt.isDelayed {
					if !errors.Is(err, context.DeadlineExceeded) || runs != 1 || first.Err() == nil {
						t.Fatalf("restart: %v, runs: %d, watcher: %v", err, runs, first.Err())
					}

					return
				}
				time.Sleep(time.Millisecond)
				synctest.Wait()
				if err != nil || runs != 2 || shutdown.calls != 1 {
					t.Fatalf("restart: %v, runs: %d, requests: %d", err, runs, shutdown.calls)
				}
				require.ErrorIs(t, app.Stop(t.Context()), errDown)
			})
		})
	}
}

func TestStopWaitsForAvailabilityWatcher(t *testing.T) {
	tests := []struct {
		name               string
		isDeadlineExceeded bool
	}{
		{name: "released"},
		{name: "deadline", isDeadlineExceeded: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				release := make(chan struct{})
				isCanceled := false
				source := availabilityFunc(func(ctx context.Context, _ func(error)) {
					<-ctx.Done()
					isCanceled = true
					<-release
				})
				app := fx.New(
					fx.NopLogger,
					ShutdownModule,

					fx.Supply(
						source,
					),
					ShutdownOnUnavailable[availabilityFunc]("", time.Minute),
				)
				require.NoError(t, app.Start(t.Context()))
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				result := make(chan error, 1)
				go func() { result <- app.Stop(ctx) }()
				synctest.Wait()
				require.True(t, isCanceled)
				require.Empty(t, result)

				if tt.isDeadlineExceeded {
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

func TestSerializedShutdowner(t *testing.T) {
	errShutdown := errors.New("shutdown failed")
	tests := []struct {
		name   string
		option fx.ShutdownOption
		err    error
	}{
		{name: "success", option: fx.ExitCode(7)},
		{name: "failure", option: fx.ExitCode(9), err: errShutdown},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var client serializedShutdowner

			calls := 0
			client.base = shutdownFunc(func(opts ...fx.ShutdownOption) error {
				calls++
				if client.mu.TryLock() {
					client.mu.Unlock()
					t.Fatal("shutdown mutex is unlocked during delivery")
				}
				require.Equal(t, []fx.ShutdownOption{tt.option}, opts)

				return tt.err
			})
			err := client.Shutdown(tt.option)
			require.True(t, client.mu.TryLock(), "shutdown mutex was not released")
			client.mu.Unlock()
			require.Equal(t, 1, calls)
			require.ErrorIs(t, err, tt.err)
		})
	}
}

func TestShutdownModuleSerializesDirectCalls(t *testing.T) {
	firstOption, secondOption := fx.ExitCode(7), fx.ExitCode(9)
	errShutdown := errors.New("second shutdown failed")

	var (
		active atomic.Int32
		calls  sync.WaitGroup
		client fx.Shutdowner
	)

	delivered := make(chan []fx.ShutdownOption, 2)
	base := shutdownFunc(func(opts ...fx.ShutdownOption) error {
		if active.Add(1) != 1 {
			t.Error("overlapping shutdown calls")
		}
		defer active.Add(-1)

		select {
		case delivered <- opts:
		default:
			t.Error("unexpected extra delivery")
		}
		if len(opts) == 1 && opts[0] == firstOption {
			return nil
		}

		return errShutdown
	})

	app := fx.New(
		fx.NopLogger,

		fx.Decorate(
			func(fx.Shutdowner) fx.Shutdowner { return base },
		),

		fx.Module(
			"clients",

			ShutdownModule,

			fx.Populate(
				&client,
			),
		),
	)
	require.NoError(t, app.Err())
	require.IsType(t, &serializedShutdowner{}, client)

	var first, second error

	start := make(chan struct{})
	calls.Go(func() {
		<-start
		first = client.Shutdown(firstOption)
	})
	calls.Go(func() {
		<-start
		second = client.Shutdown(secondOption)
	})
	close(start)
	calls.Wait()
	require.NoError(t, first)
	require.ErrorIs(t, second, errShutdown)
	require.Len(t, delivered, 2)
	require.ElementsMatch(
		t,
		[][]fx.ShutdownOption{{firstOption}, {secondOption}},
		[][]fx.ShutdownOption{<-delivered, <-delivered},
	)
}

func TestShutdownRunRetry(t *testing.T) {
	errAttempt := errors.New("shutdown failed")
	calls := 0
	stop := shutdownFunc(func(...fx.ShutdownOption) error {
		calls++
		if calls == 1 {
			return errAttempt
		}

		return nil
	})

	run := makeShutdownRun(stop)
	rule := new(shutdownRule)
	run.request(rule, errDown)
	require.ErrorIs(t, run.failedRequests[rule], errAttempt)
	for range 2 {
		run.request(rule, errDown)
	}
	result := run.result.Load()
	require.NotNil(t, result)
	require.ErrorIs(t, *result, errDown)
	require.NotErrorIs(t, *result, errAttempt)
	if calls != 2 {
		t.Fatalf("shutdown calls = %d, want 2", calls)
	}
}

func TestShutdownOnUnavailableRetryNeedsObservation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := makeRetryFixture(t, []error{errors.New("first attempt")})
		f.primary.outage()
		time.Sleep(time.Minute)
		synctest.Wait()
		require.Equal(t, 1, f.calls)

		f.primary.report(errDown)
		require.Equal(t, 2, f.calls)
	})
}

func TestShutdownOnUnavailableRetryResetsAfterRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := makeRetryFixture(t, []error{errors.New("first attempt")})
		f.primary.outage()
		f.primary.report(nil)
		f.primary.report(errDown)
		time.Sleep(59 * time.Second)
		f.primary.report(errDown)
		require.Equal(t, 1, f.calls)

		time.Sleep(time.Second)
		f.primary.report(errDown)
		require.Equal(t, 2, f.calls)
	})
}

func TestShutdownOnUnavailableRetryStopsAllRulesAfterSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := makeRetryFixture(t, []error{errors.New("first attempt")})
		f.primary.outage()
		f.primary.report(errDown)
		require.Equal(t, 2, f.calls)

		for _, source := range []sampleSource{f.primary, f.replica} {
			select {
			case source <- errDown:
				t.Fatal("watcher still active")
			default:
			}
		}
	})
}

func TestShutdownOrder(t *testing.T) {
	var events []string

	hook := func(name string) fx.Option {
		return fx.Module(
			name,

			fx.Invoke(
				func(lc fx.Lifecycle) {
					lc.Append(fx.StopHook(func() { events = append(events, name) }))
				},
			),
		)
	}
	source := availabilityFunc(func(ctx context.Context, _ func(error)) {
		<-ctx.Done()
		events = append(events, "watcher")
	})
	app := fx.New(
		fx.NopLogger,
		hook("pool"),

		fx.Supply(
			source,
		),
		ShutdownModule,
		ShutdownOnUnavailable[availabilityFunc]("", time.Minute),
		hook("consumer"),
	)
	require.NoError(t, app.Start(t.Context()))
	require.NoError(t, app.Stop(t.Context()))
	require.Equal(t, []string{"consumer", "watcher", "pool"}, events)
}

func TestShutdownPartialDelivery(t *testing.T) {
	tests := []struct {
		name        string
		isRecovered bool
	}{
		{name: "pending"},
		{name: "recovered", isRecovered: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				errDelivery := errors.New("signal channel full")
				source := make(sampleSource)
				run := makeShutdownRun(shutdownFunc(func(...fx.ShutdownOption) error { return errDelivery }))
				run.start([]shutdownRule{{source: source, threshold: time.Minute}})
				source.outage()
				if tt.isRecovered {
					source.report(nil)
				}
				err := run.stop(t.Context())
				if tt.isRecovered {
					require.NoError(t, err)

					return
				}
				require.ErrorIs(t, err, errDelivery)
				require.ErrorIs(t, err, errDown)
			})
		})
	}
}

func TestStopDuringShutdownRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := make(sampleSource)
		release := make(chan struct{})
		run := makeShutdownRun(shutdownFunc(func(...fx.ShutdownOption) error {
			<-release

			return nil
		}))
		run.start([]shutdownRule{{source: source, threshold: time.Minute}})
		source.outage()
		result := make(chan error, 1)
		go func() { result <- run.stop(t.Context()) }()
		synctest.Wait()
		require.Empty(t, result)
		close(release)
		require.ErrorIs(t, <-result, errDown)
	})
}

func TestShutdownDeadlinePreservesErrors(t *testing.T) {
	tests := []struct {
		name      string
		isBlocked bool
	}{
		{name: "partial delivery"},
		{name: "request in progress", isBlocked: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				errDelivery := errors.New("signal channel full")
				release := make(chan struct{})
				defer close(release)
				run := makeShutdownRun(shutdownFunc(func(...fx.ShutdownOption) error {
					if tt.isBlocked {
						<-release

						return nil
					}

					return errDelivery
				}))
				source := availabilityFunc(func(ctx context.Context, report func(error)) {
					report(errDown)
					time.Sleep(time.Second)
					report(errDown)
					<-ctx.Done()
					<-release
				})
				run.start([]shutdownRule{{source: source, threshold: time.Second}})
				synctest.Wait()
				time.Sleep(time.Second)
				synctest.Wait()

				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				err := run.stop(ctx)
				require.ErrorIs(t, err, context.DeadlineExceeded)
				require.ErrorIs(t, err, errDown)
				if !tt.isBlocked {
					require.ErrorIs(t, err, errDelivery)
				}
			})
		})
	}
}

func TestShutdownConcurrentFailures(t *testing.T) {
	checkShutdownFailures(t, func(run *shutdownRun, rules []shutdownRule, causes []error) {
		start := make(chan struct{})

		var wg sync.WaitGroup

		for i, cause := range causes {
			wg.Go(func() {
				<-start
				run.request(&rules[i], cause)
			})
		}
		close(start)
		wg.Wait()
	})
}

func TestShutdownFailureOrder(t *testing.T) {
	tests := []struct {
		name  string
		order [3]int
	}{
		{name: "primary replica cache", order: [3]int{0, 1, 2}},
		{name: "primary cache replica", order: [3]int{0, 2, 1}},
		{name: "replica primary cache", order: [3]int{1, 0, 2}},
		{name: "replica cache primary", order: [3]int{1, 2, 0}},
		{name: "cache primary replica", order: [3]int{2, 0, 1}},
		{name: "cache replica primary", order: [3]int{2, 1, 0}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkShutdownFailures(t, func(run *shutdownRun, rules []shutdownRule, causes []error) {
				for _, i := range tt.order {
					run.request(&rules[i], causes[i])
				}
			})
		})
	}
}

func checkShutdownFailures(t *testing.T, request func(*shutdownRun, []shutdownRule, []error)) {
	t.Helper()

	causes := []error{errors.New("primary"), errors.New("replica"), errors.New("cache")}
	failures := []error{errors.New("first delivery"), errors.New("second delivery")}
	calls := 0
	run := makeShutdownRun(shutdownFunc(func(...fx.ShutdownOption) error {
		calls++
		if calls <= len(failures) {
			return failures[calls-1]
		}

		return nil
	}))
	request(run, make([]shutdownRule, len(causes)), causes)
	require.Equal(t, len(causes), calls)
	result := run.result.Load()
	require.NotNil(t, result)
	err := *result
	for _, cause := range causes {
		require.ErrorIs(t, err, cause)
	}
	for _, failure := range failures {
		require.ErrorIs(t, err, failure)
	}
}

func TestShutdownNativePartialDelivery(t *testing.T) {
	var sd fx.Shutdowner

	app := fx.New(
		fx.NopLogger,

		fx.Populate(
			&sd,
		),
	)
	require.NoError(t, app.Start(t.Context()))
	t.Cleanup(func() { require.NoError(t, app.Stop(context.Background())) })

	first, second := app.Wait(), app.Wait()
	require.NoError(t, sd.Shutdown(fx.ExitCode(9)))
	require.Len(t, first, 1)
	require.Equal(t, 9, (<-first).ExitCode)

	run := makeShutdownRun(sd)
	primary, replica := new(shutdownRule), new(shutdownRule)
	errPrimary, errReplica := errors.New("primary"), errors.New("replica")
	run.request(primary, errPrimary)
	require.Len(t, first, 1)
	require.Equal(t, 1, (<-first).ExitCode)
	require.Len(t, second, 1)
	require.Equal(t, 9, (<-second).ExitCode)
	pending := run.failedRequests[primary]
	require.ErrorIs(t, pending, errPrimary)

	run.request(replica, errReplica)
	require.Len(t, first, 1)
	require.Equal(t, 1, (<-first).ExitCode)
	require.Len(t, second, 1)
	require.Equal(t, 1, (<-second).ExitCode)
	result := run.result.Load()
	require.NotNil(t, result)
	require.ErrorIs(t, *result, pending)
	require.ErrorIs(t, *result, errReplica)
}

func TestShutdownPendingDuringRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		errPrimary, errReplica := errors.New("primary"), errors.New("replica")
		errDelivery := errors.New("delivery failed")
		release := make(chan struct{})
		calls := 0
		run := makeShutdownRun(shutdownFunc(func(...fx.ShutdownOption) error {
			calls++
			if calls == 1 {
				return errDelivery
			}
			<-release

			return nil
		}))
		primary, replica := make(sampleSource), make(sampleSource)
		run.start([]shutdownRule{
			{source: primary, threshold: time.Minute},
			{source: replica, threshold: time.Minute},
		})
		primary.report(errPrimary)
		replica.report(errReplica)
		time.Sleep(time.Minute)
		primary.report(errPrimary)
		replica.report(errReplica)

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()

		err := run.stop(ctx)
		close(release)
		<-run.done
		require.ErrorIs(t, err, context.DeadlineExceeded)
		result := run.result.Load()
		require.NotNil(t, result)
		for _, cause := range []error{errPrimary, errReplica, errDelivery} {
			require.ErrorIs(t, err, cause)
			require.ErrorIs(t, *result, cause)
		}
	})
}

func TestShutdownOtherRuleAfterRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		errPrimary, errReplica := errors.New("primary"), errors.New("replica")
		errDelivery := errors.New("delivery failed")
		calls := 0
		run := makeShutdownRun(shutdownFunc(func(...fx.ShutdownOption) error {
			calls++
			if calls == 1 {
				return errDelivery
			}

			return nil
		}))
		primary, replica := make(sampleSource), make(sampleSource)
		run.start([]shutdownRule{
			{source: primary, threshold: time.Minute},
			{source: replica, threshold: time.Minute},
		})
		primary.report(errPrimary)
		replica.report(errReplica)
		time.Sleep(time.Minute)
		primary.report(errPrimary)
		primary.report(nil)
		replica.report(errReplica)

		err := run.stop(t.Context())
		require.Equal(t, 2, calls)
		require.ErrorIs(t, err, errReplica)
		require.NotErrorIs(t, err, errPrimary)
		require.NotErrorIs(t, err, errDelivery)
	})
}
