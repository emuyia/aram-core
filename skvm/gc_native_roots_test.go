package skvm

import (
	"context"
	"testing"
)

// A native method's receiver and arguments are off the Java stack while it
// runs. A collection inside it must not free them (issue #672).
func TestSKVMCollectionInsideANativeKeepsItsArguments(t *testing.T) {
	vm, err := New(map[string][]byte{"Game": syntheticClass(t)})
	check(t, err)
	receiver := vm.NewObject("java/lang/Object", nil)
	argument := vm.NewString("argument")
	native := func(_ context.Context, vm *VM, receiver uint32, args []Value) (Value, bool, error) {
		if err := vm.collectGarbage(); err != nil {
			return Value{}, false, err
		}
		if _, live := vm.Object(receiver); !live {
			t.Error("the collection freed the native's receiver")
		}
		reference, _ := args[0].Reference()
		if _, live := vm.Object(reference); !live {
			t.Error("the collection freed the native's argument")
		}
		return Value{}, false, nil
	}
	if _, _, err := vm.callNative(context.Background(), native, receiver, []Value{ReferenceValue(argument)}); err != nil {
		t.Fatal(err)
	}
	if len(vm.nativeRoots) != 0 {
		t.Fatal("native roots were left held after the call")
	}
	check(t, vm.collectGarbage())
	if _, live := vm.Object(argument); live {
		t.Fatal("the argument outlived the native that held it")
	}
}

func TestSKVMCollectionInClassInitializerKeepsStaticOperands(t *testing.T) {
	const stringType = "Ljava/lang/String;"
	const operand = "operand on caller stack"
	for _, test := range []struct {
		name      string
		reference Reference
		code      []byte
	}{
		{
			name:      "invokestatic",
			reference: Reference{Kind: ReferenceMethod, Class: "Target", Name: "pass", Descriptor: "(" + stringType + ")" + stringType},
			code:      []byte{0x12, 1, 0xb8, 0, 3, 0xb0}, // ldc; invokestatic; areturn
		},
		{
			name:      "putstatic",
			reference: Reference{Kind: ReferenceField, Class: "Target", Name: "saved", Descriptor: stringType},
			code:      []byte{0x12, 1, 0xb3, 0, 3, 0xb2, 0, 3, 0xb0}, // ldc; putstatic; getstatic; areturn
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			vm, err := New(nil)
			check(t, err)
			caller := &Class{
				Name:             "Caller",
				pool:             []constantPoolEntry{{}, {tag: constantString, a: 2}, {tag: constantUTF8, text: operand}},
				referenceIndices: []uint16{0, 0, 0, 1},
				references:       []Reference{test.reference},
				Methods: []Method{
					{Name: "run", Descriptor: "()" + stringType, AccessFlags: AccessStatic, MaxStack: 1, Code: test.code},
				},
			}
			target := &Class{
				Name:             "Target",
				Fields:           []Field{{Name: "saved", Descriptor: stringType, AccessFlags: AccessStatic}},
				referenceIndices: []uint16{0, 1},
				references:       []Reference{{Kind: ReferenceMethod, Class: "java/lang/System", Name: "gc", Descriptor: "()V"}},
				Methods: []Method{
					{Name: "<clinit>", Descriptor: "()V", AccessFlags: AccessStatic, Code: []byte{0xb8, 0, 1, 0xb1}},
					{Name: "pass", Descriptor: "(" + stringType + ")" + stringType, AccessFlags: AccessStatic, MaxLocals: 1, MaxStack: 1, Code: []byte{0x2a, 0xb0}},
				},
			}
			vm.classes[caller.Name] = &runtimeClass{class: caller}
			vm.classes[target.Name] = &runtimeClass{class: target, static: make(map[string]Value)}
			unreachable := vm.NewString("unreachable")
			value, hasValue, err := vm.InvokeStatic(t.Context(), caller.Name, "run", "()"+stringType)
			check(t, err)
			if !hasValue {
				t.Fatal("caller returned no value")
			}
			if _, live := vm.Object(unreachable); live {
				t.Fatal("class initializer did not collect the unreachable object")
			}
			got, err := vm.String(mustReference(t, value))
			check(t, err)
			if got != operand {
				t.Fatalf("returned string = %q, want %q", got, operand)
			}
		})
	}
}

func TestSKVMInvokeStaticKeepsHostArgumentsDuringCollection(t *testing.T) {
	const className = "Target"
	const descriptor = "(Ljava/lang/String;)Ljava/lang/String;"
	for _, name := range []string{"initializer", "native"} {
		t.Run(name, func(t *testing.T) {
			vm, err := New(nil)
			check(t, err)
			if name == "initializer" {
				target := &Class{
					Name:             className,
					referenceIndices: []uint16{0, 1},
					references:       []Reference{{Kind: ReferenceMethod, Class: "java/lang/System", Name: "gc", Descriptor: "()V"}},
					Methods: []Method{
						{Name: "<clinit>", Descriptor: "()V", AccessFlags: AccessStatic, Code: []byte{0xb8, 0, 1, 0xb1}},
						{Name: "pass", Descriptor: descriptor, AccessFlags: AccessStatic, MaxLocals: 1, MaxStack: 1, Code: []byte{0x2a, 0xb0}},
					},
				}
				vm.classes[target.Name] = &runtimeClass{class: target}
			} else {
				vm.RegisterNative(className, "pass", descriptor, func(_ context.Context, vm *VM, _ uint32, args []Value) (Value, bool, error) {
					if err := vm.collectGarbage(); err != nil {
						return Value{}, false, err
					}
					return args[0], true, nil
				})
			}
			argument := vm.NewString("host argument")
			unreachable := vm.NewString("unreachable")
			value, hasValue, err := vm.InvokeStatic(t.Context(), className, "pass", descriptor, ReferenceValue(argument))
			check(t, err)
			if !hasValue || value != ReferenceValue(argument) {
				t.Fatalf("InvokeStatic returned (%v, %t), want reference %d", value, hasValue, argument)
			}
			if _, live := vm.Object(argument); !live {
				t.Fatal("collection freed the host argument before InvokeStatic returned")
			}
			if _, live := vm.Object(unreachable); live {
				t.Fatal("InvokeStatic did not collect the unreachable object")
			}
			check(t, vm.collectGarbage())
			if _, live := vm.Object(argument); live {
				t.Fatal("InvokeStatic kept the argument rooted after returning")
			}
		})
	}
}
