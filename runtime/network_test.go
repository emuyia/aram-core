package runtime

import (
	"bytes"
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestModeledSocketRequiresExplicitResponse(t *testing.T) {
	services, err := NewServices(Config{})
	check(t, err)
	socket, err := services.Network.OpenSocket(2, 2, 1)
	check(t, err)
	check(t, services.Network.ConnectSocket(2, socket, "localhost", 1234))
	if _, err := services.Network.SocketWrite(2, socket, []byte("early")); err == nil {
		t.Fatal("SocketWrite succeeded before provider completion")
	}
	check(t, services.Network.CompleteSocketConnect(
		2,
		socket,
		true,
		int64(time.Millisecond),
		services.Events,
	))
	if _, err := services.Network.SocketWrite(2, socket, []byte("request")); err != nil {
		t.Fatal(err)
	}
	check(t, services.Network.InjectSocketRead(
		2,
		socket,
		[]byte("response"),
		int64(2*time.Millisecond),
		services.Events,
	))
	got, err := services.Network.SocketRead(2, socket, 4)
	if err != nil || string(got) != "resp" {
		t.Fatalf("SocketRead = %q, %v", got, err)
	}
	state := services.Snapshot()
	clone, err := NewServices(state.Config)
	check(t, err)
	check(t, clone.Restore(state))
	if !reflect.DeepEqual(clone.Network.Snapshot(), services.Network.Snapshot()) {
		t.Fatal("network state did not round-trip")
	}
}

func TestConsumeSocketWrittenRequiresExactPrefix(t *testing.T) {
	services, err := NewServices(Config{})
	check(t, err)
	socket, err := services.Network.OpenSocket(2, 2, 1)
	check(t, err)
	check(t, services.Network.ConnectSocket(2, socket, "localhost", 1234))
	check(t, services.Network.CompleteSocketConnect(2, socket, true, 0, services.Events))
	_, err = services.Network.SocketWrite(2, socket, []byte("firstsecond"))
	check(t, err)

	if err := services.Network.ConsumeSocketWritten(2, socket, []byte("wrong")); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("mismatched acknowledgement error = %v", err)
	}
	if err := services.Network.ConsumeSocketWritten(2, socket, []byte("first")); err != nil {
		t.Fatal(err)
	}
	got, err := services.Network.SocketWritten(2, socket)
	if err != nil || string(got) != "second" {
		t.Fatalf("remaining write = %q, %v", got, err)
	}
}

func TestHTTPCompletionRollsBackWhenEventQueueIsFull(t *testing.T) {
	registry := NewRegistry(16)
	network, err := NewNetwork(registry, NetworkLimits{})
	check(t, err)
	bus := NewEventBus(1, 16)
	if _, err := bus.Enqueue(Event{Kind: EventApplication}); err != nil {
		t.Fatal(err)
	}
	request, err := network.OpenHTTP(1, "https://example.invalid/resource")
	check(t, err)
	check(t, network.SetHTTPRequest(
		1,
		request,
		"POST",
		[]HTTPProperty{{Name: "content-type", Value: "application/octet-stream"}},
		[]byte("request"),
	))
	check(t, network.BeginHTTP(1, request))
	before := network.Snapshot()
	if err := network.CompleteHTTP(
		1,
		request,
		200,
		nil,
		[]byte("response"),
		0,
		bus,
	); err == nil {
		t.Fatal("CompleteHTTP succeeded with a full event queue")
	}
	if after := network.Snapshot(); !reflect.DeepEqual(after, before) {
		t.Fatal("failed HTTP completion changed request state")
	}
	if data, err := network.HTTPRead(1, request, 100); err == nil ||
		!bytes.Equal(data, nil) {
		t.Fatalf("HTTPRead before completion = %v, %v", data, err)
	}
}

func TestNetworkRestoreRejectsNonCanonicalStateAtomically(t *testing.T) {
	services, err := NewServices(Config{})
	check(t, err)
	socket, err := services.Network.OpenSocket(3, 2, 1)
	check(t, err)
	check(t, services.Network.ConnectSocket(
		3,
		socket,
		"localhost",
		8080,
	))
	check(t, services.Network.CompleteSocketConnect(
		3,
		socket,
		true,
		0,
		services.Events,
	))
	request, err := services.Network.OpenHTTP(
		3,
		"https://example.invalid/resource",
	)
	check(t, err)
	check(t, services.Network.SetHTTPRequest(
		3,
		request,
		"post",
		[]HTTPProperty{
			{Name: "x-second", Value: "2"},
			{Name: "X-First", Value: "1"},
		},
		[]byte("request"),
	))
	check(t, services.Network.BeginHTTP(3, request))
	check(t, services.Network.CompleteHTTP(
		3,
		request,
		200,
		[]HTTPProperty{{Name: "content-type", Value: "text/plain"}},
		[]byte("response"),
		0,
		services.Events,
	))

	cases := []struct {
		name   string
		mutate func(*NetworkState)
	}{
		{
			name: "socket host",
			mutate: func(state *NetworkState) {
				state.Sockets[0].Host = "LOCALHOST"
			},
		},
		{
			name: "socket address",
			mutate: func(state *NetworkState) {
				state.Sockets[0].Address ^= 1
			},
		},
		{
			name: "HTTP URL",
			mutate: func(state *NetworkState) {
				state.HTTP[0].URL = "https://example.invalid/%zz"
			},
		},
		{
			name: "HTTP method",
			mutate: func(state *NetworkState) {
				state.HTTP[0].Method = "post"
			},
		},
		{
			name: "HTTP header order",
			mutate: func(state *NetworkState) {
				state.HTTP[0].RequestHeaders[0],
					state.HTTP[0].RequestHeaders[1] =
					state.HTTP[0].RequestHeaders[1],
					state.HTTP[0].RequestHeaders[0]
			},
		},
		{
			name: "HTTP response lifecycle",
			mutate: func(state *NetworkState) {
				state.HTTP[0].State = ConnectionConnecting
			},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			before := services.Network.Snapshot()
			invalid := services.Network.Snapshot()
			test.mutate(&invalid)
			if err := services.Network.Restore(invalid); !errors.Is(err, ErrInvalidState) {
				t.Fatalf("Restore invalid network error = %v", err)
			}
			if after := services.Network.Snapshot(); !reflect.DeepEqual(after, before) {
				t.Fatal("rejected network restore mutated live state")
			}
		})
	}
}

func TestNetworkRejectsEmbeddedNULAndNonCanonicalReplayHeaders(t *testing.T) {
	services, err := NewServices(Config{})
	check(t, err)
	socket, err := services.Network.OpenSocket(1, 2, 1)
	check(t, err)
	if err := services.Network.ConnectSocket(
		1,
		socket,
		"localhost\x00suffix",
		80,
	); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("ConnectSocket embedded NUL error = %v", err)
	}
	if _, err := services.Network.OpenHTTP(
		1,
		"https://example.invalid/\x00suffix",
	); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("OpenHTTP embedded NUL error = %v", err)
	}
	request, err := services.Network.OpenHTTP(
		1,
		"https://example.invalid/",
	)
	check(t, err)
	if err := services.Network.SetHTTPRequest(
		1,
		request,
		"GE\x00T",
		nil,
		nil,
	); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("SetHTTPRequest embedded NUL error = %v", err)
	}

	encoded := encodeHTTPReplayResponse(
		[]HTTPProperty{{Name: "Content-Type", Value: "text/plain"}},
		nil,
	)
	if _, _, err := decodeHTTPReplayResponse(
		encoded,
		services.Network.limits,
	); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("decodeHTTPReplayResponse non-canonical header error = %v", err)
	}
}

func TestNetworkReleasesLargeDrainedBuffers(t *testing.T) {
	s, err := NewServices(Config{})
	check(t, err)
	n := s.Network
	id := localSocket(t, s, "localhost", 1234)
	port, err := n.OpenSerial(1, 0)
	check(t, err)
	data := bytes.Repeat([]byte{0x55}, 256<<10)
	check(t, n.InjectSocketRead(1, id, data, 0, s.Events))
	check(t, n.InjectSerialRead(1, port, data, 0, s.Events))
	_, err = n.SocketWrite(1, id, data)
	check(t, err)
	check(t, n.ConsumeSocketWritten(1, id, data))
	got, err := n.SocketRead(1, id, uint64(len(data)))
	check(t, err)
	if !bytes.Equal(got, data) {
		t.Fatal("socket payload changed")
	}
	got, err = n.SerialRead(1, port, uint64(len(data)-1))
	check(t, err)
	if !bytes.Equal(got, data[:len(data)-1]) || !bytes.Equal(n.serial[port].readData, data[len(data)-1:]) {
		t.Fatal("serial payload changed")
	}
	if cap(n.sockets[id].readData) != 0 || cap(n.sockets[id].writeData) != 0 || cap(n.serial[port].readData) > 64<<10 {
		t.Fatal("drained buffers retained burst allocations")
	}
}

func TestRollingWritesCheckTotalQuotaBeforeDroppingBytes(t *testing.T) {
	limits := DefaultNetworkLimits()
	limits.MaxBufferBytes, limits.MaxTotalBytes = 8, 10
	n, err := NewNetwork(NewRegistry(16), limits)
	check(t, err)
	a, err := n.OpenSerial(1, 0)
	check(t, err)
	b, err := n.OpenSerial(1, 1)
	check(t, err)
	_, err = n.SerialWrite(1, a, []byte("abcdef"))
	check(t, err)
	_, err = n.SerialWrite(1, b, []byte("1234"))
	check(t, err)
	before := n.Snapshot()
	count, err := n.SerialWrite(1, a, []byte("xyz"))
	if count != 0 || !errors.Is(err, ErrLimitExceeded) || !reflect.DeepEqual(before, n.Snapshot()) {
		t.Fatalf("failed serial write changed state: count=%d err=%v", count, err)
	}
}

func TestRollingWritesPreserveOrderAcrossWrapAndAcknowledge(t *testing.T) {
	config := DefaultConfig()
	config.Limits.Network.MaxBufferBytes = 8
	s, err := NewServices(config)
	check(t, err)
	id := localSocket(t, s, "localhost", 1234)
	serial, err := s.Network.OpenSerial(1, 0)
	check(t, err)
	want := ""
	for _, payload := range []string{"abcdef", "ghijk", "lmnop", "qrstuvwx", "yz"} {
		_, err = s.WriteSocketRequest(1, id, []byte(payload))
		check(t, err)
		_, err = s.Network.SerialWrite(1, serial, []byte(payload))
		check(t, err)
		want += payload
		want = want[max(0, len(want)-8):]
		state := s.Network.Snapshot()
		if string(state.Sockets[0].WriteData) != want || string(state.Serial[0].WriteData) != want {
			t.Fatalf("want %q, got socket %q serial %q", want, state.Sockets[0].WriteData, state.Serial[0].WriteData)
		}
	}
	if !errors.Is(s.Network.ConsumeSocketWritten(1, id, []byte("bad")), ErrInvalidState) {
		t.Fatal("accepted a mismatched prefix")
	}
	check(t, s.Network.ConsumeSocketWritten(1, id, []byte(want[:7])))
	_, err = s.WriteSocketRequest(1, id, []byte("!"))
	check(t, err)
	got, err := s.Network.SocketWritten(1, id)
	check(t, err)
	if string(got) != want[7:]+"!" {
		t.Fatalf("after acknowledgement: %q", got)
	}
	one := []byte("x")
	if allocs := testing.AllocsPerRun(100, func() {
		if _, err := s.Network.SerialWrite(1, serial, one); err != nil {
			t.Fatal(err)
		}
	}); allocs != 0 {
		t.Fatalf("full serial log allocated %f times per write", allocs)
	}
}
