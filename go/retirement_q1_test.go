package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// Same real lifecycle path as review's TestR4SelfRetirementErrorLifetime.
// Every generation rejects external dialing, even if a delayed worker runs.
func q1Start(t *testing.T, cfg string) {
	t.Helper()
	deps := startupDependencies{newRuntime: func(id uint64) *serviceRuntime {
		rt := newServiceRuntime(id)
		rt.transport.CloseIdleConnections()
		rt.transport = &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("test rejects external network")
		}}
		return rt
	}}
	if err := startService(cfg, 0, deps); err != nil {
		t.Fatal(err)
	}
}
func TestQ1SelfRetirementCapturedBeforeSuccessor(t *testing.T) {
	for _, closeFault := range []bool{false, true} {
		t.Run(map[bool]string{false: "runtime-only", true: "runtime-and-close"}[closeFault], func(t *testing.T) {
			Stop()
			cfg := lifecycleConfig(t)
			q1Start(t, cfg)
			defer Stop()
			rt := runtimeFromContext(serviceContext())
			id := CurrentGeneration()
			if id == 0 || id != rt.id {
				t.Fatal("running identity mismatch")
			}
			original := atomicRename
			defer func() { atomicRename = original; dayFlush() }()
			if closeFault {
				atomicRename = func(from, to string) error {
					if to == filepath.Join(rt.dir, "stats_day.json") {
						return errors.New("synthetic close failure")
					}
					return original(from, to)
				}
				dayAddTokens(7)
			}
			rt.fail(errors.New("synthetic runtime failure"))
			awaitState(t, stateStopped)
			if CurrentGeneration() != id {
				t.Fatal("retirement changed identity")
			}
			captured := LastErrorText()
			if !strings.Contains(captured, "synthetic runtime failure") || closeFault && !strings.Contains(captured, "synthetic close failure") {
				t.Fatalf("missing retirement error: %s", captured)
			}
			atomicRename = original
			q1Start(t, cfg)
			if CurrentGeneration() <= id || LastErrorText() != "" {
				t.Fatal("successor identity/error contract changed")
			}
			if !strings.Contains(captured, "synthetic runtime failure") || closeFault && !strings.Contains(captured, "synthetic close failure") {
				t.Fatal("owned capture lost after restart")
			}
			// Late old-generation fail cannot contaminate the new running generation.
			rt.fail(errors.New("stale runtime failure"))
			if LastErrorText() != "" || State() != stateRunning {
				t.Fatal("old runtime contaminated successor")
			}
		})
	}
}
func TestQ1NormalStopHasNoRetirementError(t *testing.T) {
	Stop()
	cfg := lifecycleConfig(t)
	q1Start(t, cfg)
	id := CurrentGeneration()
	Stop()
	if State() != stateStopped || CurrentGeneration() != id || LastErrorText() != "" {
		t.Fatal("normal stop fabricated error")
	}
	q1Start(t, cfg)
	defer Stop()
	if CurrentGeneration() <= id {
		t.Fatal("successor reused old identity")
	}
}

func TestQ1ObserveStoppingThenFinalRetirementError(t *testing.T) {
	Stop()
	cfg := lifecycleConfig(t)
	q1Start(t, cfg)
	defer Stop()
	rt := runtimeFromContext(serviceContext())
	id := CurrentGeneration()
	entered, release := make(chan struct{}), make(chan struct{})
	if !startTask(rt.ctx, func(context.Context) { close(entered); <-release }) {
		t.Fatal("worker admission")
	}
	<-entered
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	original := atomicRename
	defer func() { atomicRename = original; dayFlush() }()
	atomicRename = func(from, to string) error {
		if to == filepath.Join(rt.dir, "stats_day.json") {
			return errors.New("synthetic final close error")
		}
		return original(from, to)
	}
	dayAddTokens(1)
	rt.fail(errors.New("synthetic runtime error"))
	if State() != stateStopping || CurrentGeneration() != id {
		t.Fatal("join barrier or identity violated")
	}
	if strings.Contains(LastErrorText(), "synthetic final close error") {
		t.Fatal("close completed before worker joined")
	}
	close(release)
	released = true
	awaitState(t, stateStopped)
	captured := LastErrorText()
	if CurrentGeneration() != id || !strings.Contains(captured, "synthetic final close error") {
		t.Fatal("final close error missing")
	}
	atomicRename = original
	q1Start(t, cfg)
	if LastErrorText() != "" || CurrentGeneration() <= id || !strings.Contains(captured, "synthetic runtime error") {
		t.Fatal("capture or successor contract violated")
	}
}
