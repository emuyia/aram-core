package main

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHelpAndUnknownCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"help"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("help exit code = %d", code)
	}
	if !strings.Contains(stdout.String(), "aram-debug <lua|serve>") {
		t.Fatalf("help output = %q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"unknown"}, strings.NewReader(""), &stdout, &stderr); code != 2 {
		t.Fatalf("unknown exit code = %d", code)
	}
	if !strings.Contains(stderr.String(), `unknown subcommand "unknown"`) {
		t.Fatalf("unknown stderr = %q", stderr.String())
	}
}

func TestServeTimeoutWhileWaitingForInput(t *testing.T) {
	const headerOffset = 0x80
	const headerSize = 0x30
	application := make([]byte, headerOffset+headerSize+4)
	header := application[headerOffset:]
	copy(header, "EADS")
	for index, value := range []uint32{1, 1, 0x02000000, 4, 0x03000000, 0x1000} {
		binary.LittleEndian.PutUint32(header[4+4*index:], value)
	}
	copy(header[0x20:], "SyntheticEADS")
	copy(header[headerSize:], []byte{0x00, 0xb5, 0x00, 0xbe})
	path := filepath.Join(t.TempDir(), "synthetic.dat")
	if err := os.WriteFile(path, application, 0o600); err != nil {
		t.Fatal(err)
	}

	stdin, writer := io.Pipe()
	defer stdin.Close()
	defer writer.Close()
	// Leave the pipe open after a valid command so the next scan blocks.
	input := processInput{reader: io.MultiReader(strings.NewReader("{\"command\":\"status\"}\n"), stdin)}
	var stdout, stderr bytes.Buffer
	finished := make(chan int, 1)
	go func() {
		finished <- run([]string{"serve", "-timeout", "500ms", path}, input, &stdout, &stderr)
	}()
	select {
	case code := <-finished:
		if code != 1 || !strings.Contains(stderr.String(), "context deadline exceeded") {
			t.Fatalf("serve exit code = %d, stderr = %q", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), `"ok":true`) {
			t.Fatalf("serve did not handle the command before waiting, stdout = %q", stdout.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve stayed blocked on input after its deadline")
	}
}
