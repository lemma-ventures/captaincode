package captaincode

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWhenParsesAndKeepsActionInsideCondition(t *testing.T) {
	raw := "/when /tick 1000 /checks 3 /timeout 60 github branch example/repo feature/x /then /repeat 5 /frontier implement it || /claude explain the failure"
	p, ok, err := ParseProgram(raw)
	require.True(t, ok)
	require.NoError(t, err)
	require.Equal(t, ProgramWhen, p.Kind)
	assert.Equal(t, 1000, p.When.TickMS)
	assert.Equal(t, 3, p.When.Checks)
	assert.Equal(t, 60, p.When.TimeoutSeconds)
	assert.Equal(t, "feature/x", p.When.Branch)
	assert.Equal(t, ProgramAlt, p.Steps[0].Kind)
	assert.Equal(t, 6, p.MaxTurns(100))
	q, ok, err := ParseProgram(p.String())
	require.True(t, ok)
	require.NoError(t, err)
	assert.Equal(t, p, q)
	assert.True(t, StartsLoop(raw))
	assert.Empty(t, UnknownSlash(raw, nil))
}

func TestWhenRejectsMalformedOrUnboundedInput(t *testing.T) {
	for _, raw := range []string{
		"/when", "/then /frontier work", "/tick 1000",
		"/when /tick 0 github branch example/repo x /then /frontier work",
		"/when /tick 999 github branch example/repo x /then /frontier work",
		"/when /tick 3600001 github branch example/repo x /then /frontier work",
		"/when /checks 1001 github branch example/repo x /then /frontier work",
		"/when /checks -1 github branch example/repo x /then /frontier work",
		"/when /timeout 86401 github branch example/repo x /then /frontier work",
		"/when /tick 1000 /tick 2000 github branch example/repo x /then /frontier work",
		"/when github branch example/repo ../x /then /frontier work",
		"/when github branch example/repo x?y /then /frontier work",
		"/when github branch example/../repo x /then /frontier work",
		"/when github branch example/repo x /then",
		"/when github branch example/repo x\n\n/then /frontier work",
		"/when github branch example/repo x /then /when github branch example/repo y /then /frontier work",
		"/when /frontier check anything /then /frontier work",
		"/repeat 3 /when github branch example/repo x /then /frontier work",
		"/when github branch example/repo x /then /repeat status",
		"/when github branch example/repo x /then /openshell work",
	} {
		_, ok, err := ParseProgram(raw)
		assert.True(t, ok, raw)
		assert.Error(t, err, raw)
		assert.Equal(t, "error", ParseTurn(raw).Kind, raw)
	}
}

func TestWhenPollsUntilMatchOnce(t *testing.T) {
	spec := WhenSpec{TickMS: 1000, Checks: 4, TimeoutSeconds: 10}
	checks, sleeps := 0, 0
	err := waitWhen(context.Background(), spec, func(context.Context) (bool, error) {
		checks++
		return checks == 3, nil
	}, func(context.Context, time.Duration) error { sleeps++; return nil })
	require.NoError(t, err)
	assert.Equal(t, 3, checks)
	assert.Equal(t, 2, sleeps)
}

func TestWhenErrorsAndCancellationNeverMatch(t *testing.T) {
	for _, mode := range []string{"error", "exhausted", "cancelled", "cancel-at-match"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "cancelled" {
				cancel()
			}
			calls := 0
			err := waitWhen(ctx, WhenSpec{TickMS: 1000, Checks: 2, TimeoutSeconds: 10}, func(context.Context) (bool, error) {
				calls++
				if mode == "error" {
					return true, errors.New("unavailable")
				}
				if mode == "cancel-at-match" {
					cancel()
					return true, nil
				}
				return false, nil
			}, func(context.Context, time.Duration) error { return nil })
			assert.Error(t, err)
			assert.LessOrEqual(t, calls, 2)
			if mode == "cancelled" {
				assert.Zero(t, calls)
			}
		})
	}
}

func TestWhenDeadlineCancelsProbeAndSleep(t *testing.T) {
	for _, duringProbe := range []bool{true, false} {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		start := time.Now()
		calls := 0
		err := WaitWhen(ctx, WhenSpec{TickMS: 3600000, Checks: 100, TimeoutSeconds: 60}, func(ctx context.Context) (bool, error) {
			calls++
			if duringProbe {
				<-ctx.Done()
				return false, ctx.Err()
			}
			return false, nil
		})
		cancel()
		assert.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Equal(t, 1, calls)
		assert.Less(t, time.Since(start), time.Second)
	}
}
