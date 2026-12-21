package application

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mirusu400/aram-core/application/internal/brewrt"
	pxort "github.com/mirusu400/aram-core/application/internal/pxo"
	"github.com/mirusu400/aram-core/application/internal/skvmhost"
	machinecore "github.com/mirusu400/aram-core/core"
	"github.com/mirusu400/aram-core/cpu"
	"github.com/mirusu400/aram-core/cpu/interpreter"
	"github.com/mirusu400/aram-core/gnex32"
	shared "github.com/mirusu400/aram-core/runtime"
	skengine "github.com/mirusu400/aram-core/skvm"
)

// The WIPI machine turns a panic under an execution into a fault (issue
// #689). The machines of the other runtimes let it out of the entry point
// instead: the process ended, or, under a caller that recovered, the machine
// stayed "running" on half a frame (issue #697). Each test below gives one
// of them a defect and enters it the way a frontend does.

// panickingContext is a defect met right under an entry point: every one of
// them that takes a context asks it for its error first.
type panickingContext struct{ context.Context }

func (panickingContext) Err() error { panic("injected defect under the entry point") }

// enterDefective runs one entry point of a machine that has a defect in it
// and returns what the caller got back. A panic that leaves the entry point
// is the failure, so it is reported here rather than ending the test binary.
func enterDefective(t *testing.T, name string, call func() error) error {
	t.Helper()
	var err error
	mustReturn(t, name, func() {
		defer func() {
			if value := recover(); value != nil {
				t.Errorf("%s let a panic out of the machine: %v", name, value)
			}
		}()
		err = call()
	})
	return err
}

// expectFaultedByPanic checks what a machine owes its caller after a panic:
// the panic as an error, a faulted state, and no further frames.
func expectFaultedByPanic(t *testing.T, machine machinecore.Machine, name string, err error, site string) {
	t.Helper()
	var fault *PanicError
	if !errors.As(err, &fault) {
		t.Fatalf("%s on a defective machine = %v, want a *PanicError", name, err)
	}
	if !strings.Contains(fault.Site, site) {
		t.Errorf("%s fault site = %q, want the panicking function %q", name, fault.Site, site)
	}
	if !strings.Contains(string(fault.Stack), site) {
		t.Errorf("%s fault stack does not show %q", name, site)
	}
	mustReturn(t, "State", func() {
		if state := machine.State(); state != machinecore.StateFaulted {
			t.Errorf("state after a panic in %s = %s, want faulted", name, state)
		}
	})
	// Faulted, and not left running on whatever half of the work was done.
	mustReturn(t, "StepFrame", func() {
		if err := machine.StepFrame(context.Background()); !errors.Is(err, ErrInvalidState) {
			t.Errorf("StepFrame on the faulted machine = %v, want ErrInvalidState", err)
		}
	})
}

func TestBREWMachinePanicFaultsTheMachine(t *testing.T) {
	t.Run("Start", func(t *testing.T) {
		m := newBREWMachine(machinecore.Source{Name: "synthetic.zip"}, brewrt.Package{})
		err := enterDefective(t, "Start", func() error {
			return m.Start(panickingContext{context.Background()})
		})
		expectFaultedByPanic(t, m, "Start", err, "panickingContext.Err")
		mustReturn(t, "Close", func() { check(t, m.Close()) })
	})
	t.Run("StepFrame", func(t *testing.T) {
		m := newBREWKeyTestMachine(t)
		runtime := m.runtime
		t.Cleanup(func() { _ = runtime.Close() })
		m.runtime = nil // every use of the runtime now dereferences nil
		err := enterDefective(t, "StepFrame", func() error { return m.StepFrame(context.Background()) })
		expectFaultedByPanic(t, m, "StepFrame", err, "brewrt.(*Runtime).RunCallbacks")
		mustReturn(t, "Close", func() { check(t, m.Close()) })
	})
}

func TestGVMMachinePanicFaultsTheMachine(t *testing.T) {
	started := func(t *testing.T) *gvmMachine {
		t.Helper()
		m := newOperationalFixture(t, gvmOperationalArchive(t))
		t.Cleanup(func() { _ = m.Close() })
		check(t, m.Start(context.Background()))
		return m
	}
	expect := func(t *testing.T, m *gvmMachine, name string, err error, site string) {
		t.Helper()
		expectFaultedByPanic(t, m, name, err, site)
		mustReturn(t, "LastResult", func() {
			result := m.LastResult()
			var fault *PanicError
			if result.Reason != cpu.StopFault || !errors.As(result.Err, &fault) {
				t.Errorf("last result after a panic in %s = %+v", name, result)
			}
		})
		mustReturn(t, "Close", func() { check(t, m.Close()) })
	}
	t.Run("Start", func(t *testing.T) {
		m := newOperationalFixture(t, gvmOperationalArchive(t))
		m.vm = nil
		err := enterDefective(t, "Start", func() error { return m.Start(context.Background()) })
		expect(t, m, "Start", err, "gvm.(*VM).Step")
	})
	t.Run("Resume", func(t *testing.T) {
		m := newOperationalFixture(t, gvmOperationalArchive(t))
		// The diagnostic profile continues its script from Resume.
		m.operational, m.state, m.vm = false, machinecore.StatePaused, nil
		err := enterDefective(t, "Resume", m.Resume)
		expect(t, m, "Resume", err, "gvm.(*VM).Step")
	})
	t.Run("StepFrame", func(t *testing.T) {
		m := started(t)
		m.vm = nil
		err := enterDefective(t, "StepFrame", func() error { return m.StepFrame(context.Background()) })
		expect(t, m, "StepFrame", err, "gvm.(*VM).Halted")
	})
	t.Run("QueueInput", func(t *testing.T) {
		m := started(t)
		m.hostRequests = nil // the END key records its close request there
		err := enterDefective(t, "QueueInput", func() error {
			return m.QueueInput(machinecore.InputEvent{Control: "end", Pressed: true})
		})
		expect(t, m, "QueueInput", err, "gvmMachine).endGVMScriptLocked")
	})
}

func TestGNEX32MachinePanicFaultsTheMachine(t *testing.T) {
	// A runtime with nothing in it: whatever is asked of it dereferences nil
	// somewhere inside the gnex32 package.
	hollow := func() *gnex32.Runtime { return new(gnex32.Runtime) }
	running := func(t *testing.T) (*gnex32Machine, *gnex32.Runtime) {
		t.Helper()
		m := newGNEX32EndEventMachine(t, []byte{0xfe, 0})
		runtime := m.runtime
		// The fixture closes the machine afterwards; by then it must not
		// meet the defect again.
		t.Cleanup(func() {
			m.runtime = nil
			_ = runtime.Close()
		})
		return m, runtime
	}
	t.Run("Start", func(t *testing.T) {
		m, _ := running(t)
		m.state, m.runtime = machinecore.StateReady, nil
		err := enterDefective(t, "Start", func() error { return m.Start(context.Background()) })
		expectFaultedByPanic(t, m, "Start", err, "gnex32.(*Runtime).RunMain")
		mustReturn(t, "Close", func() { check(t, m.Close()) })
	})
	t.Run("StepFrame", func(t *testing.T) {
		m, _ := running(t)
		m.runtime = nil
		err := enterDefective(t, "StepFrame", func() error { return m.StepFrame(context.Background()) })
		expectFaultedByPanic(t, m, "StepFrame", err, "gnex32.(*Runtime).StepFrame")
		mustReturn(t, "Close", func() { check(t, m.Close()) })
	})
	t.Run("QueueInput", func(t *testing.T) {
		m, _ := running(t)
		m.runtime = hollow()
		err := enterDefective(t, "QueueInput", func() error {
			return m.QueueInput(machinecore.InputEvent{Control: "num5", Pressed: true})
		})
		expectFaultedByPanic(t, m, "QueueInput", err, "gnex32.(*")
	})
	t.Run("Stop", func(t *testing.T) {
		m, _ := running(t)
		m.runtime = hollow()
		err := enterDefective(t, "Stop", m.Stop)
		expectFaultedByPanic(t, m, "Stop", err, "gnex32.(*")
	})
	t.Run("Reset", func(t *testing.T) {
		m, _ := running(t)
		err := enterDefective(t, "Reset", func() error {
			return m.Reset(panickingContext{context.Background()})
		})
		expectFaultedByPanic(t, m, "Reset", err, "panickingContext.Err")
		mustReturn(t, "Close", func() { check(t, m.Close()) })
	})
	// Close delivers the end event too. A machine that panics there is
	// closed all the same: nothing is left that a second Close could do.
	t.Run("Close", func(t *testing.T) {
		m, _ := running(t)
		m.runtime = hollow()
		err := enterDefective(t, "Close", m.Close)
		var fault *PanicError
		if !errors.As(err, &fault) || !strings.Contains(fault.Site, "gnex32.(*") {
			t.Fatalf("Close on a defective machine = %v, want a *PanicError from the runtime", err)
		}
		mustReturn(t, "State", func() {
			if state := m.State(); state != machinecore.StateStopped {
				t.Errorf("state after a panic in Close = %s, want stopped", state)
			}
		})
		mustReturn(t, "Close", func() { check(t, m.Close()) })
		mustReturn(t, "Start", func() {
			if err := m.Start(context.Background()); err == nil {
				t.Error("Start succeeded on a machine that Close had closed")
			}
		})
	})
}

func TestPXOMachinePanicFaultsTheMachine(t *testing.T) {
	// The defect is in the CPU backend, under the guest code each entry
	// point runs.
	build := func(t *testing.T) (*pxoMachine, *panickingBackend) {
		t.Helper()
		pkg := syntheticPXOPackage()
		backend := &panickingBackend{Backend: interpreter.New()}
		host := pxort.NewHost(backend)
		host.Handlers[1] = pkg.Descriptor.Entry
		host.ActiveHandler = 1
		runtime, err := pxort.NewRuntime(backend, pkg, host)
		check(t, err)
		machine := &pxoMachine{
			state:   machinecore.StateReady,
			pkg:     pkg,
			newCPU:  func() cpu.Backend { return interpreter.New() },
			backend: backend,
			runtime: runtime,
			host:    host,
			budget:  1024,
		}
		t.Cleanup(func() { _ = machine.Close() })
		return machine, backend
	}
	expect := func(t *testing.T, machine *pxoMachine, name string, err error) {
		t.Helper()
		expectFaultedByPanic(t, machine, name, err, "panickingBackend).Run")
		var runtimeError interface{ RuntimeError() }
		if !errors.As(err, &runtimeError) {
			t.Errorf("%s error %v does not unwrap to the runtime error that was raised", name, err)
		}
		mustReturn(t, "Close", func() { check(t, machine.Close()) })
	}
	t.Run("Start", func(t *testing.T) {
		machine, backend := build(t)
		backend.onRun = true
		err := enterDefective(t, "Start", func() error { return machine.Start(context.Background()) })
		expect(t, machine, "Start", err)
	})
	t.Run("StepFrame", func(t *testing.T) {
		machine, backend := build(t)
		check(t, machine.Start(context.Background()))
		// A key due inside the next frame reaches the guest from StepFrame.
		check(t, machine.QueueInput(machinecore.InputEvent{Control: "select", Pressed: true, At: time.Millisecond}))
		backend.onRun = true
		err := enterDefective(t, "StepFrame", func() error { return machine.StepFrame(context.Background()) })
		expect(t, machine, "StepFrame", err)
	})
	t.Run("QueueInput", func(t *testing.T) {
		machine, backend := build(t)
		check(t, machine.Start(context.Background()))
		backend.onRun = true
		err := enterDefective(t, "QueueInput", func() error {
			return machine.QueueInput(machinecore.InputEvent{Control: "select", Pressed: true})
		})
		expect(t, machine, "QueueInput", err)
	})
}

func TestSKVMMachinePanicFaultsTheMachine(t *testing.T) {
	// The defect is in the interpreter: its trace hook panics at the first
	// instruction of whatever MIDlet method the entry point calls.
	build := func(t *testing.T) *skvmhost.Machine {
		t.Helper()
		data := syntheticSKVMPackage(t)
		created, err := NewFactory().Create(context.Background(), machinecore.Source{
			Name: "game.zip", ReaderAt: bytes.NewReader(data), Size: int64(len(data)),
		})
		check(t, err)
		machine := created.(*skvmhost.Machine)
		t.Cleanup(func() { _ = machine.Close() })
		return machine
	}
	breakInterpreter := func(machine *skvmhost.Machine) {
		machine.VM().SetTraceHook(func(skengine.TraceEvent) error {
			panic("injected defect in the interpreter")
		})
	}
	expect := func(t *testing.T, machine *skvmhost.Machine, name string, err error) {
		t.Helper()
		expectFaultedByPanic(t, machine, name, err, "TestSKVMMachinePanicFaultsTheMachine")
		if !strings.Contains(err.Error(), "injected defect in the interpreter") {
			t.Errorf("%s fault %q does not carry the panic value", name, err)
		}
		// The services hear of it the way they hear of every other fault.
		adapter, adapterErr := machine.Services().Coordinator.Adapter(machine.Owner())
		check(t, adapterErr)
		if adapter.Lifecycle != shared.LifecycleFaulted || !strings.Contains(adapter.Fault, "injected defect") {
			t.Errorf("service adapter after a panic in %s = %+v, want it faulted with the panic", name, adapter)
		}
		mustReturn(t, "Close", func() { check(t, machine.Close()) })
	}
	t.Run("Start", func(t *testing.T) {
		machine := build(t)
		breakInterpreter(machine)
		err := enterDefective(t, "Start", func() error { return machine.Start(context.Background()) })
		expect(t, machine, "Start", err)
	})
	t.Run("Resume", func(t *testing.T) {
		machine := build(t)
		check(t, machine.Start(context.Background()))
		breakInterpreter(machine)
		err := enterDefective(t, "Resume", machine.Resume)
		expect(t, machine, "Resume", err)
	})
	t.Run("Stop", func(t *testing.T) {
		machine := build(t)
		check(t, machine.Start(context.Background()))
		breakInterpreter(machine)
		err := enterDefective(t, "Stop", machine.Stop)
		expect(t, machine, "Stop", err)
	})
}
