package pgfxintegration_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/uchaloop/confx"
	"github.com/uchaloop/pgfx"
	"go.uber.org/fx"
)

func TestPrimaryPingRequestsShutdown(t *testing.T) {
	cfg := pgfx.Config{
		Host:     "127.0.0.1:5432",
		Database: "app",
		TLS:      pgfx.TLSConfig{Mode: "disable"},
	}
	var attempted atomic.Bool
	failConnect := pgfx.WithBeforeConnect(func(context.Context, *pgx.ConnConfig) error {
		attempted.Store(true)
		return errors.New("primary unavailable")
	})

	app := fx.New(
		fx.NopLogger,
		fx.Supply(fx.Annotate(cfg, fx.ResultTags(`name:"primary"`))),
		pgfx.MakeModuleFor("primary", failConnect),
		pgfx.PingModuleFor("primary", pgfx.WithPingInterval(10*time.Millisecond), pgfx.WithPingTimeout(5*time.Millisecond)),
		confx.ShutdownModule(),
		confx.StopOnUnavailable[*pgfx.Ping]("primary", 20*time.Millisecond),
	)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	signals := app.Wait()
	if err := app.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if err := app.Stop(stopCtx); err != nil {
			t.Error(err)
		}
	}()

	select {
	case signal := <-signals:
		if !attempted.Load() {
			t.Fatal("received Fx shutdown before primary BeforeConnect ran")
		}
		if signal.ExitCode != 1 {
			t.Fatalf("shutdown exit code = %d, want 1", signal.ExitCode)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for primary ping to trigger shutdown")
	}
}
