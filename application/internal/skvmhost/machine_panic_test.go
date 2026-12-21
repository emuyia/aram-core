package skvmhost

import (
	"context"
	"errors"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/mirusu400/aram-core/application/internal/guest"
	"github.com/mirusu400/aram-core/application/internal/guestgeom"
	machinecore "github.com/mirusu400/aram-core/core"
	shared "github.com/mirusu400/aram-core/runtime"
)

// returnsWithin fails the test if a call on the machine does not come back:
// a machine whose mutex was left locked answers nothing ever again.
func returnsWithin(t *testing.T, what string, call func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		call()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not return: the machine mutex is still locked", what)
	}
}

// enterDefective runs one entry point of a machine that has a defect in it
// and returns what the caller got back. A panic that leaves the entry point
// is the failure (issue #697), so it is reported here rather than ending
// the test binary.
func enterDefective(t *testing.T, name string, call func() error) error {
	t.Helper()
	var err error
	returnsWithin(t, name, func() {
		defer func() {
			if value := recover(); value != nil {
				t.Errorf("%s let a panic out of the machine: %v", name, value)
			}
		}()
		err = call()
	})
	return err
}

// defectiveMachine is a paused Java machine that has lost its interpreter:
// whatever an entry point asks of it dereferences nil. It is not closed by a
// cleanup, so that a test which leaves its mutex locked fails instead of
// hanging there.
func defectiveMachine(t *testing.T) *Machine {
	t.Helper()
	m, err := newJavaMachine(context.Background(), machinecore.Source{
		ProfileID: "j2me-1.0/generic/generic", SHA256: strings.Repeat("0", 64),
	}, Application{}, nil, image.Pt(240, 320), 0, 0, guestgeom.Widening{}, false, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []shared.LifecycleState{shared.LifecycleRunning, shared.LifecyclePaused} {
		if err := m.services.Coordinator.Transition(m.owner, state, 0, m.services.Events); err != nil {
			t.Fatal(err)
		}
	}
	m.state = machinecore.StatePaused
	m.vm = nil
	return m
}

func expectFaultedByPanic(t *testing.T, m *Machine, name string, err error, site string) {
	t.Helper()
	var fault *guest.PanicError
	if !errors.As(err, &fault) {
		t.Fatalf("%s on a defective machine = %v, want a *guest.PanicError", name, err)
	}
	if !strings.Contains(fault.Site, site) {
		t.Errorf("%s fault site = %q, want the panicking function %q", name, fault.Site, site)
	}
	returnsWithin(t, "State", func() {
		if state := m.State(); state != machinecore.StateFaulted {
			t.Errorf("state after a panic in %s = %s, want faulted", name, state)
		}
	})
	adapter, adapterErr := m.services.Coordinator.Adapter(m.owner)
	if adapterErr != nil {
		t.Fatal(adapterErr)
	}
	if adapter.Lifecycle != shared.LifecycleFaulted || !strings.Contains(adapter.Fault, "internal error during execution") {
		t.Errorf("service adapter after a panic in %s = %+v, want it faulted with the panic", name, adapter)
	}
	// Faulted, and not left "running": it refuses the next frame and closes.
	returnsWithin(t, "StepFrame", func() {
		if err := m.StepFrame(context.Background()); !errors.Is(err, guest.ErrInvalidState) {
			t.Errorf("StepFrame on the faulted machine = %v, want ErrInvalidState", err)
		}
	})
	returnsWithin(t, "Close", func() {
		if err := m.Close(); err != nil {
			t.Errorf("Close on the faulted machine = %v", err)
		}
	})
}

func TestJavaMachinePanicFaultsTheMachine(t *testing.T) {
	t.Run("StepFrame", func(t *testing.T) {
		m := defectiveMachine(t)
		err := enterDefective(t, "StepFrame", func() error { return m.StepFrame(context.Background()) })
		expectFaultedByPanic(t, m, "StepFrame", err, "skvmhost.(*Machine).beginExecutionLocked")
	})
	t.Run("Start", func(t *testing.T) {
		m := defectiveMachine(t)
		m.state = machinecore.StateReady
		err := enterDefective(t, "Start", func() error { return m.Start(context.Background()) })
		expectFaultedByPanic(t, m, "Start", err, "skvmhost.(*Machine).beginExecutionLocked")
	})
	t.Run("Pause", func(t *testing.T) {
		m := defectiveMachine(t)
		m.state = machinecore.StateRunning
		err := enterDefective(t, "Pause", m.Pause)
		expectFaultedByPanic(t, m, "Pause", err, "skvmhost.(*Machine).beginExecutionLocked")
	})
	t.Run("Resume", func(t *testing.T) {
		m := defectiveMachine(t)
		err := enterDefective(t, "Resume", m.Resume)
		expectFaultedByPanic(t, m, "Resume", err, "skvmhost.(*Machine).beginExecutionLocked")
	})
	t.Run("Stop", func(t *testing.T) {
		m := defectiveMachine(t)
		m.started, m.midlet = true, 1
		err := enterDefective(t, "Stop", m.Stop)
		expectFaultedByPanic(t, m, "Stop", err, "skvm.(*VM).Halted")
	})
}
