package skvm

import (
	"context"
	"testing"
	"time"
)

func TestMIDPRecordStoreMetadataAndEnumeration(t *testing.T) {
	vm, err := New(map[string][]byte{})
	check(t, err)
	value := invokeTestNative(t, vm, "javax/microedition/rms/RecordStore", "openRecordStore", "(Ljava/lang/String;Z)Ljavax/microedition/rms/RecordStore;", 0, ReferenceValue(vm.NewString("scores")), IntValue(1))
	store, err := value.Reference()
	check(t, err)
	data := vm.NewByteArray([]byte{9, 1, 2, 3, 8})
	for range 2 {
		invokeTestNative(t, vm, "javax/microedition/rms/RecordStore", "addRecord", "([BII)I", store, ReferenceValue(data), IntValue(1), IntValue(3))
	}
	if got := mustInt(t, invokeTestNative(t, vm, "javax/microedition/rms/RecordStore", "getVersion", "()I", store)); got != 2 {
		t.Fatalf("RecordStore version = %d", got)
	}
	if got := mustInt(t, invokeTestNative(t, vm, "javax/microedition/rms/RecordStore", "getSize", "()I", store)); got != 6 {
		t.Fatalf("RecordStore size = %d", got)
	}
	enumerationValue := invokeTestNative(t, vm, "javax/microedition/rms/RecordStore", "enumerateRecords", "(Ljavax/microedition/rms/RecordFilter;Ljavax/microedition/rms/RecordComparator;Z)Ljavax/microedition/rms/RecordEnumeration;", store, ReferenceValue(0), ReferenceValue(0), IntValue(1))
	enumeration, err := enumerationValue.Reference()
	check(t, err)
	if got := mustInt(t, invokeTestNative(t, vm, "javax/microedition/rms/RecordEnumeration", "nextRecordId", "()I", enumeration)); got != 1 {
		t.Fatalf("first record ID = %d", got)
	}
	invokeTestNative(t, vm, "javax/microedition/rms/RecordStore", "addRecord", "([BII)I", store, ReferenceValue(data), IntValue(1), IntValue(3))
	if got := mustInt(t, invokeTestNative(t, vm, "javax/microedition/rms/RecordEnumeration", "numRecords", "()I", enumeration)); got != 3 {
		t.Fatalf("updated enumeration size = %d", got)
	}
}

func TestMIDPRecordEnumerationSurvivesCollectionInCallbacks(t *testing.T) {
	const storeClass = "javax/microedition/rms/RecordStore"
	const enumerationClass = "javax/microedition/rms/RecordEnumeration"
	const filterClass = "javax/microedition/rms/RecordFilter"
	const comparatorClass = "javax/microedition/rms/RecordComparator"
	for index, name := range []string{"filter", "comparator"} {
		t.Run(name, func(t *testing.T) {
			vm, err := New(nil)
			check(t, err)
			callbacks := &Class{
				Name:             "Callbacks",
				Interfaces:       []string{filterClass, comparatorClass},
				referenceIndices: []uint16{0, 1},
				references:       []Reference{{Kind: ReferenceMethod, Class: "java/lang/System", Name: "gc", Descriptor: "()V"}},
				Methods: []Method{
					{Name: "matches", Descriptor: "([B)Z", MaxLocals: 2, MaxStack: 1, Code: []byte{0xb8, 0, 1, 0x04, 0xac}},
					{Name: "compare", Descriptor: "([B[B)I", MaxLocals: 3, MaxStack: 1, Code: []byte{0xb8, 0, 1, 0x03, 0xac}},
				},
			}
			vm.classes[callbacks.Name] = &runtimeClass{class: callbacks}
			callback := vm.NewObject(callbacks.Name, nil)
			store := mustReference(t, invokeTestNative(t, vm, storeClass, "openRecordStore",
				"(Ljava/lang/String;Z)L"+storeClass+";", 0, ReferenceValue(vm.NewString("scores")), IntValue(1)))
			for _, item := range []byte{1, 2} {
				data := vm.NewByteArray([]byte{item})
				invokeTestNative(t, vm, storeClass, "addRecord", "([BII)I", store, ReferenceValue(data), IntValue(0), IntValue(1))
			}
			args := []Value{ReferenceValue(0), ReferenceValue(0), IntValue(0)}
			args[index] = ReferenceValue(callback)
			unreachable := vm.NewString("unreachable")
			native := vm.natives[nativeKey{storeClass, "enumerateRecords", "(L" + filterClass + ";L" + comparatorClass + ";Z)L" + enumerationClass + ";"}]
			value, hasValue, err := vm.callNative(t.Context(), native, store, args)
			check(t, err)
			if !hasValue {
				t.Fatal("enumerateRecords did not return an object")
			}
			if _, live := vm.Object(unreachable); live {
				t.Fatal("callback did not collect the unreachable object")
			}
			enumeration := mustReference(t, value)
			if got := mustInt(t, invokeTestNative(t, vm, enumerationClass, "numRecords", "()I", enumeration)); got != 2 {
				t.Fatalf("enumeration count = %d, want 2", got)
			}
			check(t, vm.collectGarbage())
			if _, live := vm.Object(enumeration); live {
				t.Fatal("enumeration remained rooted after the native returned")
			}
		})
	}
}

func TestMIDPRecordStoreCloseIsEnforced(t *testing.T) {
	vm, err := New(map[string][]byte{})
	check(t, err)
	value := invokeTestNative(t, vm, "javax/microedition/rms/RecordStore", "openRecordStore", "(Ljava/lang/String;Z)Ljavax/microedition/rms/RecordStore;", 0, ReferenceValue(vm.NewString("closed")), IntValue(1))
	store, err := value.Reference()
	check(t, err)
	invokeTestNative(t, vm, "javax/microedition/rms/RecordStore", "closeRecordStore", "()V", store)
	saved, err := vm.MarshalBinary()
	check(t, err)
	check(t, vm.UnmarshalBinary(saved))
	native := vm.natives[nativeKey{"javax/microedition/rms/RecordStore", "getNumRecords", "()I"}]
	_, _, err = native(context.Background(), vm, store, nil)
	thrown, ok := err.(*thrown)
	if !ok || thrown.class != "javax/microedition/rms/RecordStoreNotOpenException" {
		t.Fatalf("closed store error = %v", err)
	}
}

func TestMIDPRecordStoreCannotBeDeletedWhileOpen(t *testing.T) {
	vm, err := New(map[string][]byte{})
	check(t, err)
	name := ReferenceValue(vm.NewString("in-use"))
	value := invokeTestNative(t, vm, "javax/microedition/rms/RecordStore", "openRecordStore", "(Ljava/lang/String;Z)Ljavax/microedition/rms/RecordStore;", 0, name, IntValue(1))
	store, err := value.Reference()
	check(t, err)
	remove := vm.natives[nativeKey{"javax/microedition/rms/RecordStore", "deleteRecordStore", "(Ljava/lang/String;)V"}]
	_, _, err = remove(context.Background(), vm, 0, []Value{name})
	if thrown, ok := err.(*thrown); !ok || thrown.class != "javax/microedition/rms/RecordStoreException" {
		t.Fatalf("delete open store error = %v", err)
	}
	invokeTestNative(t, vm, "javax/microedition/rms/RecordStore", "closeRecordStore", "()V", store)
	if _, _, err = remove(context.Background(), vm, 0, []Value{name}); err != nil {
		t.Fatalf("delete closed store: %v", err)
	}
	saved, err := vm.MarshalBinary()
	check(t, err)
	check(t, vm.UnmarshalBinary(saved))
}

func TestMIDPRecordStoreBalancedOpensAndPersistentMetadata(t *testing.T) {
	vm, err := New(nil)
	check(t, err)
	const class = "javax/microedition/rms/RecordStore"
	open := func(create int32) uint32 {
		return mustReference(t, invokeTestNative(t, vm, class, "openRecordStore",
			"(Ljava/lang/String;Z)Ljavax/microedition/rms/RecordStore;", 0, ReferenceValue(vm.NewString("scores")), IntValue(create)))
	}
	closeStore := func(h uint32) { invokeTestNative(t, vm, class, "closeRecordStore", "()V", h) }
	metadata := func(h uint32) (int32, int64) {
		v := mustInt(t, invokeTestNative(t, vm, class, "getVersion", "()I", h))
		m, err := invokeTestNative(t, vm, class, "getLastModified", "()J", h).Long()
		check(t, err)
		return v, m
	}

	h := open(1)
	check(t, vm.collectGarbage())
	if second := open(0); second != h {
		t.Fatalf("second open returned %d, want original reference %d", second, h)
	}
	check(t, vm.Advance(t.Context(), time.Second, nil))
	invokeTestNative(t, vm, class, "addRecord", "([BII)I", h, ReferenceValue(vm.NewByteArray([]byte{42})), IntValue(0), IntValue(1))
	wantVersion, wantTime := metadata(h)
	saved, err := vm.MarshalBinary()
	check(t, err)
	check(t, vm.UnmarshalBinary(saved))
	closeStore(h)
	if got := mustInt(t, invokeTestNative(t, vm, class, "getNumRecords", "()I", h)); got != 1 {
		t.Fatalf("record count after first close = %d", got)
	}
	openSave := vm.ExportPersistence()
	closeStore(h)
	check(t, vm.collectGarbage())
	closedSave := vm.ExportPersistence()
	check(t, vm.Advance(t.Context(), 2*time.Second, nil))
	checkReopened := func() {
		t.Helper()
		h := open(0)
		if v, m := metadata(h); v != wantVersion || m != wantTime {
			t.Fatalf("reopened revision (%d,%d), want (%d,%d)", v, m, wantVersion, wantTime)
		}
		closeStore(h)
	}
	checkReopened()
	// A paused title can import a backup while its Java handle is still live.
	h = open(0)
	invokeTestNative(t, vm, class, "deleteRecord", "(I)V", h, IntValue(1))
	enum := mustReference(t, invokeTestNative(t, vm, class, "enumerateRecords",
		"(Ljavax/microedition/rms/RecordFilter;Ljavax/microedition/rms/RecordComparator;Z)Ljavax/microedition/rms/RecordEnumeration;",
		h, ReferenceValue(0), ReferenceValue(0), IntValue(1)))
	// Independent backups can have the same version but different contents.
	sameVersion := PersistentStorage{Storage: openSave.Storage, RMS: append([]RecordStoreMetadata(nil), openSave.RMS...)}
	sameVersion.RMS[0].Version++
	check(t, vm.ImportPersistence(sameVersion))
	if got := mustInt(t, invokeTestNative(t, vm, "javax/microedition/rms/RecordEnumeration", "numRecords", "()I", enum)); got != 1 {
		t.Fatalf("updated enumeration after import has %d records", got)
	}
	check(t, vm.ImportPersistence(openSave))
	if got := mustInt(t, invokeTestNative(t, vm, class, "getNumRecords", "()I", h)); got != 1 {
		t.Fatalf("live handle after import sees %d records", got)
	}
	if v, m := metadata(h); v != wantVersion || m != wantTime {
		t.Fatalf("live handle after import has metadata (%d,%d)", v, m)
	}
	closeStore(h)
	for _, save := range []PersistentStorage{openSave, closedSave} {
		vm, err = New(nil)
		check(t, err)
		check(t, vm.ImportPersistence(save))
		checkReopened()
	}
	invokeTestNative(t, vm, class, "deleteRecordStore", "(Ljava/lang/String;)V", 0, ReferenceValue(vm.NewString("scores")))
	h = open(1)
	if v, _ := metadata(h); v != 0 {
		t.Fatalf("new store inherited deleted store's version %d", v)
	}
}
