//go:build !windows

package daemon

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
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

// awaitSink waits until serve has given the connection to the pump. serve
// sends the hello first, so a test that has read the hello does not know that
// the pump sends output already. Output that comes before that is dropped.
func awaitSink(t *testing.T, h *sessionHost) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		h.mu.Lock()
		ready := h.sink != nil
		h.mu.Unlock()
		if ready {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the host did not start to send output to the daemon")
		}
		time.Sleep(time.Millisecond)
	}
}

// readData returns the payload of the next frame from the host, which must be
// a data frame.
func readData(t *testing.T, daemon net.Conn) []byte {
	t.Helper()
	_ = daemon.SetReadDeadline(time.Now().Add(5 * time.Second))
	frame, err := ReadFrame(daemon)
	if err != nil || frame.Type != FrameData {
		t.Fatalf("frame = %#x (%v), want data", frame.Type, err)
	}
	return frame.Payload
}

// firstDaemon gives the host a daemon that only keeps what it gets, and
// returns a function that waits until the host sent it output that ends with
// want. The pump is then done with that output. A test that connects a
// daemon after it needs this: the scrollback has the output before the pump
// sends it, and a daemon that connects between the two can get the output
// before its replay or after it.
func firstDaemon(t *testing.T, h *sessionHost) (await func(want string)) {
	t.Helper()
	first := &sharedBuffer{}
	h.mu.Lock()
	h.sink = newFrameSink(first)
	h.mu.Unlock()
	return func(want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !strings.HasSuffix(first.data(t), want) {
			if time.Now().After(deadline) {
				t.Fatalf("the first daemon got %q, want output that ends with %q", first.data(t), want)
			}
			time.Sleep(time.Millisecond)
		}
		// The pump holds the link until its write is complete.
		func() {
			h.link.mu.Lock()
			defer h.link.mu.Unlock()
		}()
	}
}

// dataFrom reads the frames that the host sends, in the background, and
// returns a function that gives the payloads of the data frames so far. A
// write of the host waits for a read of the daemon, so a test that must do
// something else while the host writes uses this.
func dataFrom(daemon net.Conn) func() []byte {
	var mu sync.Mutex
	var data []byte
	go func() {
		for {
			frame, err := ReadFrame(daemon)
			if err != nil {
				return // the test closes the connection when it ends
			}
			if frame.Type == FrameData {
				mu.Lock()
				data = append(data, frame.Payload...)
				mu.Unlock()
			}
		}
	}()
	return func() []byte {
		mu.Lock()
		defer mu.Unlock()
		return bytes.Clone(data)
	}
}

// awaitData waits until done says that the host sent all that the test waits
// for, and returns the data.
func awaitData(t *testing.T, data func() []byte, done func(got []byte) bool) []byte {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		got := data()
		if done(got) {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("the daemon got %q, and the test waits for more", got)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// withoutReports returns output with no OSC 7501 sequences.
func withoutReports(output []byte) string {
	return string(osc7501.NewTracker().Filter(nil, output))
}

// A report says what the child does now. The scrollback is replayed to each
// client that attaches, possibly an hour later: a report in it would tell the
// terminal about a question that was answered long ago. The reports go to
// the record set, and a daemon that connects gets the records.
func TestSessionHostKeepsReportsOutOfTheScrollback(t *testing.T) {
	h, tty, daemon, server := ptySessionHost(t)
	forwarded := firstDaemon(t, h)

	if _, err := tty.Write([]byte("before " + osc7501.Encode(statusWorking) + "middle " + osc7501.Encode(statusBlocked) + "after")); err != nil {
		t.Fatalf("write child output: %v", err)
	}
	awaitScrollback(t, h, "after")
	forwarded("after")
	if got := string(h.scroll.Bytes()); got != "before middle after" {
		t.Fatalf("scrollback = %q, want the text with no reports", got)
	}
	root, ok := h.status.Root()
	if !ok || root.Report != statusBlocked {
		t.Fatalf("the host has %+v, want the last report", root)
	}

	// A different daemon connects. It did not see the reports.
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
	awaitSink(t, h)
	if _, err := tty.Write([]byte("hello")); err != nil {
		t.Fatalf("write child output: %v", err)
	}
	if got := readData(t, daemon); string(got) != "hello" {
		t.Fatalf("second frame = %q, want the child output", got)
	}
}

// A read from the PTY can end in the middle of a report. The daemon then gets
// the output up to the report, and the report in one piece with the next
// frame. A frame of a replay that goes between the two thus cannot stop the
// report, and the daemon does not keep the older state from the replay.
func TestSessionHostSendsEachReportInOneFrame(t *testing.T) {
	h, tty, daemon, server := ptySessionHost(t)
	write := func(part string) {
		t.Helper()
		if _, err := tty.Write([]byte(part)); err != nil {
			t.Fatalf("write child output: %v", err)
		}
	}

	// One record, so that the host has something to replay. The record does
	// not come through the PTY: the pump would then have output to send at
	// the moment when the daemon connects, before the replay or after it.
	h.status.Feed([]byte(osc7501.Encode(statusWorking)))

	// serve returns when its replay is on the link.
	served := make(chan struct{})
	go func() {
		h.serve(t.Context(), server)
		close(served)
	}()
	if frame, err := ReadFrame(daemon); err != nil || frame.Type != FrameHello {
		t.Fatalf("first frame = %#x (%v), want the hello", frame.Type, err)
	}
	learned := osc7501.NewTracker()
	replay := osc7501.ClearAll + osc7501.Encode(statusWorking)
	if got := readData(t, daemon); string(got) != replay {
		t.Fatalf("second frame = %q, want the records", got)
	}
	learned.Feed([]byte(replay))
	<-served

	// The first half of a report: the daemon gets the text before it only.
	report := osc7501.Encode(statusBlocked)
	half := len(report) / 2
	write("before " + report[:half])
	var got []byte
	for string(got) != "before " {
		got = append(got, readData(t, daemon)...)
		if len(got) > len("before ") {
			t.Fatalf("the daemon got %q: a frame has the start of a report", got)
		}
	}
	learned.Feed(got)

	// A replay at this moment. The second half comes only when the replay
	// is complete, so that the order of the two frames is sure.
	replayed := make(chan struct{})
	go func() {
		h.replayStatus()
		close(replayed)
	}()
	if got := readData(t, daemon); string(got) != replay {
		t.Fatalf("frame after the first half = %q, want the replay", got)
	}
	learned.Feed([]byte(replay))
	<-replayed

	// The second half: the report comes in one piece.
	write(report[half:] + " after")
	got = readData(t, daemon)
	if !bytes.HasPrefix(got, []byte(report)) {
		t.Fatalf("frame after the second half = %q, want it to start with the report", got)
	}
	for !bytes.HasSuffix(got, []byte(" after")) {
		got = append(got, readData(t, daemon)...)
	}
	if want := report + " after"; string(got) != want {
		t.Fatalf("the daemon got %q, want %q", got, want)
	}
	learned.Feed(got)

	if root, ok := learned.Root(); !ok || root.Report != statusBlocked {
		t.Fatalf("the daemon has %+v, want the report that came in two reads", root)
	}
	if got, want := learned.Records(), h.status.Records(); !slices.Equal(got, want) {
		t.Fatalf("the daemon learned %+v, the host has %+v", got, want)
	}
	awaitScrollback(t, h, "after")
	if got := string(h.scroll.Bytes()); got != "before  after" {
		t.Fatalf("scrollback = %q, want the text with no reports", got)
	}
}

// The pump reads a report before it sends the report to the daemon. A daemon
// can connect between the two, and its replay has the report already. If the
// report came a second time after the replay, a daemon with a full record set
// would lose a record. So the frame goes without the reports that the daemon
// got in the replay.
func TestSessionHostDoesNotSendAReportASecondTimeAfterAReplay(t *testing.T) {
	h, tty, daemon, server := ptySessionHost(t)
	for i := 1; i < osc7501.MaxRecords; i++ {
		h.status.Feed([]byte(osc7501.Encode(osc7501.Report{State: osc7501.StateIdle, ID: fmt.Sprintf("job/%d", i)})))
	}
	// A daemon is connected.
	h.mu.Lock()
	h.sink = newFrameSink(server)
	h.mu.Unlock()
	data := dataFrom(daemon)

	// One record comes and goes, and one more stays: the set is full.
	x := osc7501.Report{State: osc7501.StateWorking, ID: "x"}
	y := osc7501.Report{State: osc7501.StateWorking, ID: "y"}
	output := "one " + osc7501.Encode(x) + osc7501.Encode(osc7501.Report{State: osc7501.StateClear, ID: "x"}) + osc7501.Encode(y) + " two"

	// The pump cannot send now: a replay has the link.
	func() {
		h.link.mu.Lock()
		defer h.link.mu.Unlock()
		if _, err := tty.Write([]byte(output)); err != nil {
			t.Fatalf("write child output: %v", err)
		}
		// The pump has read output and waits for the link. A PTY can give
		// the output in more than one read. The pump then has the first
		// part only, and the rest comes after the replay as it is: the
		// daemon has the same records at the end in the two cases.
		deadline := time.Now().Add(5 * time.Second)
		for len(h.scroll.Bytes()) == 0 {
			if time.Now().After(deadline) {
				t.Fatal("the pump did not read the output of the child")
			}
			time.Sleep(time.Millisecond)
		}
		h.link.writeReplayLocked(h.status, h.toOneDaemon())
	}()

	got := awaitData(t, data, func(got []byte) bool { return strings.HasSuffix(withoutReports(got), " two") })
	if text := withoutReports(got); text != "one  two" {
		t.Fatalf("the daemon got the text %q, want the output of the child one time", text)
	}
	learned := osc7501.NewTracker()
	learned.Feed(got)
	if got, want := learned.Records(), h.status.Records(); !slices.Equal(got, want) {
		t.Fatalf("the daemon has %d records, the host has %d", len(got), len(want))
	}
	if len(learned.Records()) != osc7501.MaxRecords {
		t.Fatalf("the daemon has %d records, want a full set", len(learned.Records()))
	}
}

// The scrollback has no reports, but it can have a full reset of the terminal
// from some time ago. A client that attaches gets the scrollback, and the
// daemon and the terminal read the reset as one that comes now: they remove
// their records. The child does not report again while it waits for an
// answer. So the host gives the records again after such a scrollback.
func TestSessionHostGivesTheRecordsAgainAfterAScrollbackWithAFullReset(t *testing.T) {
	h, tty, daemon, server := ptySessionHost(t)
	write := func(output string) {
		t.Helper()
		if _, err := tty.Write([]byte(output)); err != nil {
			t.Fatalf("write child output: %v", err)
		}
	}
	blocked := osc7501.Encode(statusBlocked)
	replay := osc7501.ClearAll + blocked
	// What the child wrote before a daemon connected. It does not come
	// through the PTY: the pump would then have output to send at the
	// moment when the daemon connects, before the replay or after it.
	h.status.Feed([]byte(blocked))
	h.scroll.Write([]byte("first screenquestion"))

	// A daemon connects and learns the records. learned gets all that the
	// daemon gets, in order.
	data := dataFrom(daemon)
	go h.serve(t.Context(), server)
	learned := osc7501.NewTracker()
	seen := 0
	learn := func(done func(got []byte) bool) []byte {
		t.Helper()
		got := awaitData(t, data, func(all []byte) bool { return done(all[seen:]) })[seen:]
		learned.Feed(got)
		seen += len(got)
		return got
	}
	learn(func(got []byte) bool { return string(got) == replay })

	// A client attaches, and the daemon asks for the screen. This
	// scrollback has no reset, so the records do not follow it: the
	// terminal of each client would get them again for nothing. redraw
	// returns when the daemon has all of its frames. The size is not
	// known, as for a client that did not give one: the host then does not
	// change the size of the PTY some time later, when the test has closed
	// it.
	h.redraw(0, 0)
	if got := learn(func(got []byte) bool { return bytes.HasSuffix(got, []byte("question")) }); string(got) != "first screenquestion" {
		t.Fatalf("the redraw is %q, want only the scrollback", got)
	}

	// The child resets the terminal, asks again and waits.
	write("\x1bc" + blocked + "question again")
	learn(func(got []byte) bool { return bytes.HasSuffix(got, []byte("question again")) })

	// The next client attaches. The scrollback now has the reset.
	h.redraw(0, 0)
	got := learn(func(got []byte) bool { return bytes.HasSuffix(got, []byte(replay)) })
	if want := "first screenquestion\x1bcquestion again" + replay; string(got) != want {
		t.Fatalf("the redraw is %q, want the scrollback and then the records", got)
	}
	if got, want := learned.Records(), h.status.Records(); !slices.Equal(got, want) || len(got) != 1 {
		t.Fatalf("after the redraw the daemon has %+v, the host has %+v", got, want)
	}
}

// hookWriter is a connection that runs a function after its first write.
type hookWriter struct {
	sharedBuffer
	once  sync.Once
	after func()
}

func (w *hookWriter) Write(p []byte) (int, error) {
	n, err := w.sharedBuffer.Write(p)
	w.once.Do(w.after)
	return n, err
}

// A replay can have more than one frame, and a different daemon can connect
// between two of them. That daemon gets a replay of its own. The rest of
// the replay for the first daemon must not go to it: it would have some
// records before its clear.
func TestSessionHostSendsAllOfAReplayToOneDaemon(t *testing.T) {
	h, _, _, _ := ptySessionHost(t)
	text := strings.Repeat("x", osc7501.MaxMsgBytes)
	for i := range osc7501.MaxRecords {
		h.status.Feed([]byte(osc7501.Encode(osc7501.Report{State: osc7501.StateWorking, ID: fmt.Sprintf("job/%d", i), Msg: text})))
	}
	parts, _ := h.status.Replay(chunkSize)
	if len(parts) < 2 {
		t.Fatalf("the replay has %d parts, want more than one", len(parts))
	}

	// The second daemon connects when the first one has one part.
	second := &sharedBuffer{}
	first := &hookWriter{after: func() {
		h.mu.Lock()
		h.sink = newFrameSink(second)
		h.mu.Unlock()
	}}
	h.mu.Lock()
	h.sink = newFrameSink(first)
	h.mu.Unlock()

	h.replayStatus()

	if got := second.data(t); got != "" {
		t.Fatalf("the second daemon got %d bytes of the replay for the first one", len(got))
	}
	if got, want := first.data(t), string(bytes.Join(parts, nil)); got != want {
		t.Fatalf("the first daemon got %d bytes, want all %d bytes of the replay", len(got), len(want))
	}
}
