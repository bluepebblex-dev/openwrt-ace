package main

import (
	"context"
	"os"
	"testing"
	"time"
)

// A supervised -hold process must not leave a second ace-engine guard process
// behind: holdSession runs the guard in-process, so the claim belongs to this
// pid and no detached guard is spawned.
func waitForEmbeddedOwner(t *testing.T, wantAlive bool) {
	t.Helper()
	me := os.Getpid()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		pid, alive := currentHealthOwner()
		if alive == wantAlive && (!wantAlive || pid == me) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	pid, alive := currentHealthOwner()
	t.Fatalf("health owner = (%d, %v), want alive=%v pid=%d", pid, alive, wantAlive, me)
}

func TestEmitStatusAndGuardHoldDoesNotSpawnDetachedGuard(t *testing.T) {
	t.Setenv("WARP_CLIENT_HOME", t.TempDir())
	st := clientState{MixedPort: 7890, APIPort: 9090, Connected: true}
	emitStatusAndGuard(st, options{hold: true, mixedPort: 7890, apiPort: 9090}, false, false)
	if pid, alive := currentHealthOwner(); alive {
		t.Fatalf("-hold 不应 spawn detached guard，发现 owner pid=%d", pid)
	}
}

func TestStartEmbeddedHealthGuardClaimsAndReleasesOwner(t *testing.T) {
	t.Setenv("WARP_CLIENT_HOME", t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	startEmbeddedHealthGuard(ctx, options{mixedPort: 7890, apiPort: 9090})
	waitForEmbeddedOwner(t, true)
	cancel()
	waitForEmbeddedOwner(t, false)
}
