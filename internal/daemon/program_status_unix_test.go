//go:build !windows

package daemon

import (
	"bytes"
	"net"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/mark3labs/kit/internal/osc7501"
)

// ptySessionHost is a session host on a real PTY with no child process. The
// test writes to tty what the child would write. daemon and host are the two
// ends of a connection: the test gives host to serve and reads from daemon.
func ptySessionHost(t *testing.T) (h *sessionHost, tty *os.File, daemon, host net.Conn) {
	t.Helper()
	ptmx, slave, err := pty.Open()
	if err != nil {
		t.Skipf("no pty available: %v", err)
	}
	h = &sessionHost{
		started: time.Now(),
		ptmx:    ptmx,
		modes:   newTermModes(),
		scroll:  newScrollback(scrollbackLimit),
		status:  osc7501.NewTracker(),
		done:    make(chan struct{}),
	}
	client, server := net.Pipe()
	t.Cleanup(func() {
		// The connection first: the pump says goodbye on it when the PTY
		// ends, and a pipe that nobody reads would hold it.
		_ = client.Close()
		_ = server.Close()
		_ = slave.Close()
		select {
		case <-h.done:
		case <-time.After(5 * time.Second):
			t.Error("the pump did not stop")
		}
		_ = ptmx.Close()
	})
	go h.pump()
	return h, slave, client, server
}

// awaitScrollback waits until the scrollback of the host contains want.
func awaitScrollback(t *testing.T, h *sessionHost, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !bytes.Contains(h.scroll.Bytes(), []byte(want)) {
		if time.Now().After(deadline) {
			t.Fatalf("the scrollback is %q, want it to contain %q", h.scroll.Bytes(), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A report says what the child does now. The scrollback is replayed to each
// client that attaches, possibly an hour later: a report in it would tell the
// terminal about a question that was answered long ago. The reports go to
// the record set, and a daemon that connects gets the records.
func TestSessionHostKeepsReportsOutOfTheScrollback(t *testing.T) {
	h, tty, daemon, server := ptySessionHost(t)

	if _, err := tty.Write([]byte("before " + osc7501.Encode(statusWorking) + "middle " + osc7501.Encode(statusBlocked) + "after")); err != nil {
		t.Fatalf("write child output: %v", err)
	}
	awaitScrollback(t, h, "after")
	if got := string(h.scroll.Bytes()); got != "before middle after" {
		t.Fatalf("scrollback = %q, want the text with no reports", got)
	}
	root, ok := h.status.Root()
	if !ok || root.Report != statusBlocked {
		t.Fatalf("the host has %+v, want the last report", root)
	}

	// A daemon connects. It did not see the reports.
	go h.serve(t.Context(), server)
	if frame, err := ReadFrame(daemon); err != nil || frame.Type != FrameHello {
		t.Fatalf("first frame = %#x (%v), want the hello", frame.Type, err)
	}
	frame, err := ReadFrame(daemon)
	if err != nil || frame.Type != FrameData {
		t.Fatalf("second frame = %#x (%v), want the records", frame.Type, err)
	}
	learned := osc7501.NewTracker()
	learned.Feed(frame.Payload)
	if got, want := learned.Records(), h.status.Records(); !slices.Equal(got, want) {
		t.Fatalf("the daemon learned %+v, the host has %+v", got, want)
	}

	// A report that comes now goes to the daemon as the child sent it: the
	// terminal of each client must get it.
	done := osc7501.Encode(osc7501.Report{State: osc7501.StateDone, App: "kit"})
	if _, err := tty.Write([]byte("more " + done + "end")); err != nil {
		t.Fatalf("write child output: %v", err)
	}
	var live []byte
	for !bytes.Contains(live, []byte("end")) {
		_ = daemon.SetReadDeadline(time.Now().Add(5 * time.Second))
		frame, err := ReadFrame(daemon)
		if err != nil {
			t.Fatalf("read live output: %v (got %q)", err, live)
		}
		if frame.Type == FrameData {
			live = append(live, frame.Payload...)
		}
	}
	if want := "more " + done + "end"; string(live) != want {
		t.Fatalf("live output = %q, want %q", live, want)
	}
	awaitScrollback(t, h, "end")
	if got := string(h.scroll.Bytes()); got != "before middle aftermore end" {
		t.Fatalf("scrollback = %q, want the text with no reports", got)
	}
}

// A session that reported nothing puts nothing into the stream of a daemon
// that connects.
func TestSessionHostWithNoRecordsReplaysNothing(t *testing.T) {
	h, tty, daemon, server := ptySessionHost(t)

	go h.serve(t.Context(), server)
	if frame, err := ReadFrame(daemon); err != nil || frame.Type != FrameHello {
		t.Fatalf("first frame = %#x (%v), want the hello", frame.Type, err)
	}
	if _, err := tty.Write([]byte("hello")); err != nil {
		t.Fatalf("write child output: %v", err)
	}
	_ = daemon.SetReadDeadline(time.Now().Add(5 * time.Second))
	frame, err := ReadFrame(daemon)
	if err != nil || frame.Type != FrameData || string(frame.Payload) != "hello" {
		t.Fatalf("second frame = %#x %q (%v), want the child output", frame.Type, frame.Payload, err)
	}
}
