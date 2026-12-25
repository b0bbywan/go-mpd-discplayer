package mpdplayer

import (
	"context"
	"errors"
	"net"
	"syscall"
	"testing"
	"time"

	"github.com/fhs/gompd/v2/mpd"
)

func TestExecuteMarksMPDErrors(t *testing.T) {
	f := newFakeMPD()
	client := f.start(t)

	// MPD answers ACK to a command it does not know
	err := client.execute(func(c *mpd.Client) error { return c.Command("nosuchcommand").OK() })
	if !errors.Is(err, ErrMPD) {
		t.Errorf("command failed by MPD: error = %v, want ErrMPD", err)
	}
	if !isRefused(err) {
		t.Errorf("isRefused(%v) = false for a command failed by MPD", err)
	}

	// An error of ours, reading the drive for instance, is not MPD's
	err = client.execute(func(*mpd.Client) error { return errors.New("no drive") })
	if err == nil || errors.Is(err, ErrMPD) {
		t.Errorf("error outside MPD: error = %v, want an error other than ErrMPD", err)
	}
}

func TestExecuteRetriesOnConnectionReset(t *testing.T) {
	f := newFakeMPD()
	client := f.start(t)

	// MPD crashed: the socket is reset, not closed with an EOF
	calls := 0
	err := client.execute(func(c *mpd.Client) error {
		calls++
		if calls == 1 {
			return &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}
		}
		return c.Stop()
	})
	if err != nil || calls != 2 {
		t.Errorf("error = %v after %d calls, want the command retried once after reconnecting", err, calls)
	}
}

func TestExecuteRetriesOnlyOnce(t *testing.T) {
	f := newFakeMPD()
	client := f.start(t)

	// A network error that is not MPD's comes back after reconnecting
	calls := 0
	err := client.execute(func(*mpd.Client) error {
		calls++
		return &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	})
	if err == nil || calls != 2 {
		t.Errorf("error = %v after %d calls, want an error after 2 calls", err, calls)
	}
}

func TestExecuteMarksUnreachableMPD(t *testing.T) {
	// A port nobody listens on
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	conn, err := NewMPDConnection("tcp", addr, 100*time.Millisecond, ".disc-cuer")
	if err != nil {
		t.Fatal(err)
	}
	client := NewReconnectingMPDClient(context.Background(), conn)
	t.Cleanup(client.Disconnect)

	if err := client.Stop(); !errors.Is(err, ErrMPD) || isRefused(err) {
		t.Errorf("MPD unreachable: error = %v, want ErrMPD, not refused", err)
	}
}

func TestConnectReportsDialError(t *testing.T) {
	// A port nobody listens on
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	conn, err := NewMPDConnection("tcp", addr, 100*time.Millisecond, ".disc-cuer")
	if err != nil {
		t.Fatal(err)
	}
	client := NewReconnectingMPDClient(context.Background(), conn)
	t.Cleanup(client.Disconnect)

	// The error says why the connection failed, not %!w(<nil>)
	var opErr *net.OpError
	if err := client.connectWithoutLock(); !errors.As(err, &opErr) {
		t.Errorf("error = %v, want it to wrap the dial error", err)
	}
}
