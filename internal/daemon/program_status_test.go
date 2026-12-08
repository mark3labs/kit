package daemon

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mark3labs/kit/internal/osc7501"
)

// Tests for the program status records (OSC 7501) on the daemon path: what
// a client that attaches gets, what the session list says, and what a client
// tells its terminal when it leaves.

var (
	statusBlocked = osc7501.Report{State: osc7501.StateBlocked, Kind: osc7501.KindPermission, App: "kit", Msg: "Approval needed"}
	statusWorking = osc7501.Report{State: osc7501.StateWorking, App: "kit", Msg: "bash"}
	statusChild   = osc7501.Report{State: osc7501.StateWorking, ID: "sub/1", Title: "reviewer"}
)

// statusSession is a session with a record set, as the daemon makes them.
func statusSession(table *sessionTable, id uint64, reports ...osc7501.Report) *remoteSession {
	sess := table.fakeSession(id)
	sess.status = osc7501.NewTracker()
	for _, r := range reports {
		sess.status.Feed([]byte("output " + osc7501.Encode(r) + " more output"))
	}
	return sess
}

// readDataFrames returns the payload of each data frame in buf.
func readDataFrames(t *testing.T, buf io.Reader) [][]byte {
	t.Helper()
	var payloads [][]byte
	for {
		frame, err := ReadFrame(buf)
		if err != nil {
			return payloads
		}
		if frame.Type != FrameData {
			t.Fatalf("frame type = %#x, want data", frame.Type)
		}
		payloads = append(payloads, frame.Payload)
	}
}

// A client that attaches did not see the reports of the session: the child
// sent each one once. The daemon gives it the records.
func TestProgramStatusReplayToAClient(t *testing.T) {
	table := newTestTable(t)
	sess := statusSession(table, 1, statusBlocked, statusChild)
	var buf lockedBuffer
	conn := table.conns.addLocal(newFrameSink(&buf))

	table.sendProgramStatus(sess, conn.id)

	payloads := readDataFrames(t, &buf)
	if len(payloads) != 1 {
		t.Fatalf("%d frames, want 1", len(payloads))
	}
	// The terminal of the client has a record of the session that it showed
	// before. It must have the records of this session and no others.
	terminal := osc7501.NewTracker()
	terminal.Feed([]byte(osc7501.Encode(osc7501.Report{State: osc7501.StateDone, ID: "old"})))
	terminal.Feed(payloads[0])
	if got, want := terminal.Records(), sess.status.Records(); !slices.Equal(got, want) {
		t.Fatalf("the terminal has %+v, the session has %+v", got, want)
	}
	if len(terminal.Records()) != 2 {
		t.Fatalf("records = %+v, want the root and one child", terminal.Records())
	}
}

// A session that reported nothing still removes the records of the session
// that the client showed before.
func TestProgramStatusReplayOfAQuietSession(t *testing.T) {
	table := newTestTable(t)
	var buf lockedBuffer
	conn := table.conns.addLocal(newFrameSink(&buf))

	table.sendProgramStatus(statusSession(table, 1), conn.id)
	if payloads := readDataFrames(t, &buf); len(payloads) != 1 || string(payloads[0]) != osc7501.ClearAll {
		t.Fatalf("replay = %q, want only the clear", payloads)
	}

	// A session with no record set at all is left alone.
	buf = lockedBuffer{}
	table.sendProgramStatus(table.fakeSession(2), conn.id)
	if payloads := readDataFrames(t, &buf); len(payloads) != 0 {
		t.Fatalf("a session with no record set got %q", payloads)
	}
}

// A full record set is larger than the largest frame. The replay must get to
// the client all the same: a session with many records is the one that the
// user most needs to see.
func TestProgramStatusReplayOfALargeSet(t *testing.T) {
	table := newTestTable(t)
	sess := statusSession(table, 1)
	text := strings.Repeat("x", osc7501.MaxMsgBytes)
	for i := range osc7501.MaxRecords {
		report := osc7501.Report{State: osc7501.StateWorking, ID: fmt.Sprintf("job/%d", i), Msg: text}
		sess.status.Feed([]byte(osc7501.Encode(report)))
	}
	var buf lockedBuffer
	conn := table.conns.addLocal(newFrameSink(&buf))

	table.sendProgramStatus(sess, conn.id)

	payloads := readDataFrames(t, &buf)
	if len(payloads) < 2 {
		t.Fatalf("%d frames for %d large records, want more than one", len(payloads), osc7501.MaxRecords)
	}
	terminal := osc7501.NewTracker()
	for _, p := range payloads {
		terminal.Feed(p)
	}
	if got, want := terminal.Records(), sess.status.Records(); !slices.Equal(got, want) {
		t.Fatalf("the terminal has %d records, the session has %d", len(got), len(want))
	}
}

// reportOnWrite is a client connection during whose writes the child of the
// session reports again.
type reportOnWrite struct {
	lockedBuffer
	mu      sync.Mutex
	reports []func()
}

func (w *reportOnWrite) Write(p []byte) (int, error) {
	n, err := w.lockedBuffer.Write(p)
	w.mu.Lock()
	var report func()
	if len(w.reports) > 0 {
		report, w.reports = w.reports[0], w.reports[1:]
	}
	w.mu.Unlock()
	if report != nil {
		report()
	}
	return n, err
}

// The output of the session goes to the client from a different goroutine. A
// report that arrives during the replay can get to the client first, and the
// replay then puts the older record back. The replay must be sent again.
func TestProgramStatusReplayIsNotTheOlderWord(t *testing.T) {
	table := newTestTable(t)
	sess := statusSession(table, 1, statusWorking)
	done := osc7501.Report{State: osc7501.StateDone, App: "kit"}

	buf := &reportOnWrite{}
	buf.reports = []func(){func() { sess.status.Feed([]byte(osc7501.Encode(done))) }}
	conn := table.conns.addLocal(newFrameSink(buf))

	table.sendProgramStatus(sess, conn.id)

	payloads := readDataFrames(t, buf)
	if len(payloads) != 2 {
		t.Fatalf("%d replays, want 2", len(payloads))
	}
	terminal := osc7501.NewTracker()
	// The newer report got to the client first, then the two replays.
	terminal.Feed([]byte(osc7501.Encode(done)))
	for _, p := range payloads {
		terminal.Feed(p)
	}
	if root, _ := terminal.Root(); root.State != osc7501.StateDone {
		t.Fatalf("the terminal has %+v, want done", root)
	}
}

// A child that reports without a stop cannot keep the daemon in the replay.
func TestProgramStatusReplayHasALimit(t *testing.T) {
	table := newTestTable(t)
	sess := statusSession(table, 1, statusWorking)

	buf := &reportOnWrite{}
	for i := range 10 {
		state := osc7501.StateWorking
		if i%2 == 0 {
			state = osc7501.StateIdle
		}
		buf.reports = append(buf.reports, func() {
			sess.status.Feed([]byte(osc7501.Encode(osc7501.Report{State: state, App: "kit"})))
		})
	}
	conn := table.conns.addLocal(newFrameSink(buf))

	table.sendProgramStatus(sess, conn.id)
	if payloads := readDataFrames(t, buf); len(payloads) != statusReplayTries {
		t.Fatalf("%d replays, want %d", len(payloads), statusReplayTries)
	}
}

// sharedBuffer is a client connection that the test reads while the daemon
// writes to it.
type sharedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *sharedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// data returns the session output that the client got until now.
func (b *sharedBuffer) data(t *testing.T) string {
	t.Helper()
	b.mu.Lock()
	wire := bytes.Clone(b.buf.Bytes())
	b.mu.Unlock()
	return string(bytes.Join(readDataFrames(t, bytes.NewReader(wire)), nil))
}

// streamIO is a session whose output the test writes.
type streamIO struct {
	r     *io.PipeReader
	ended chan struct{}
}

func (s *streamIO) Read(p []byte) (int, error)  { return s.r.Read(p) }
func (s *streamIO) Write(p []byte) (int, error) { return len(p), nil }
func (s *streamIO) Close() error                { return s.r.Close() }
func (s *streamIO) Resize(winSize) error        { return nil }
func (s *streamIO) Redraw(winSize)              {}
func (s *streamIO) Rename(string)               {}
func (s *streamIO) Terminate()                  {}
func (s *streamIO) Wait()                       { <-s.ended }
func (s *streamIO) Hosted() bool                { return true }
func (s *streamIO) PID() int                    { return 0 }

// The daemon learns the records from the output of the session, and the
// output goes to the clients as the child sent it.
func TestWatchSessionReadsTheProgramStatus(t *testing.T) {
	table := newTestTable(t)
	// The table is closing: the end of this session must not retire it.
	table.closing.Store(true)

	r, w := io.Pipe()
	ended := make(chan struct{})
	sess := statusSession(table, 1)
	sess.io = &streamIO{r: r, ended: ended}

	var buf sharedBuffer
	conn := table.conns.addLocal(newFrameSink(&buf))
	sess.attachClient(conn.id, winSize{80, 24})

	table.watchSession(sess)
	output := "before " + osc7501.Encode(statusBlocked) + " after"
	// The report comes in two parts, as a read from a PTY can give it.
	half := len("before ") + 20
	for _, part := range []string{output[:half], output[half:]} {
		if _, err := w.Write([]byte(part)); err != nil {
			t.Fatalf("write session output: %v", err)
		}
	}
	// The end of the stream stops the reader.
	_ = w.Close()
	close(ended)

	// The reader records a part before it gives the part to the client, so
	// the record is there when the client has all the output.
	deadline := time.Now().Add(5 * time.Second)
	for buf.data(t) != output {
		if time.Now().After(deadline) {
			t.Fatalf("the client got %q, want %q", buf.data(t), output)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if root, ok := sess.status.Root(); !ok || root.Report != statusBlocked {
		t.Fatalf("the daemon has %+v, want the report", sess.status.Records())
	}
	if state, kind, message := sess.programStatus(); state != "blocked" || kind != "permission" || message != "Approval needed" {
		t.Fatalf("programStatus() = %q, %q, %q", state, kind, message)
	}
}

// A read of the session output can end in the middle of a report, and a
// client can attach at that moment. The replay to that client then goes out
// between the two reads. If the client had the first half of the report
// already, the replay would stop the report: the terminal would keep the
// older state from the replay, for example "working" for a session that
// waits for an approval. So the start of a report waits for its end.
func TestProgramStatusReplayBetweenTwoReadsOfAReport(t *testing.T) {
	table := newTestTable(t)
	// The table is closing: the end of this session must not retire it.
	table.closing.Store(true)

	r, w := io.Pipe()
	ended := make(chan struct{})
	sess := statusSession(table, 1, statusWorking)
	sess.io = &streamIO{r: r, ended: ended}

	var buf sharedBuffer
	conn := table.conns.addLocal(newFrameSink(&buf))
	sess.attachClient(conn.id, winSize{80, 24})
	table.watchSession(sess)

	write := func(part string) {
		t.Helper()
		if _, err := w.Write([]byte(part)); err != nil {
			t.Fatalf("write session output: %v", err)
		}
	}
	await := func(want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for buf.data(t) != want {
			if time.Now().After(deadline) {
				t.Fatalf("the client got %q, want %q", buf.data(t), want)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	report := osc7501.Encode(statusBlocked)
	half := len(report) / 2
	write("before " + report[:half])
	// The client has the output up to the report, and no part of the report.
	await("before ")

	table.sendProgramStatus(sess, conn.id)
	replay := osc7501.ClearAll + osc7501.Encode(statusWorking)
	await("before " + replay)

	write(report[half:] + " after")
	_ = w.Close()
	close(ended)
	await("before " + replay + report + " after")

	terminal := osc7501.NewTracker()
	terminal.Feed([]byte(buf.data(t)))
	if got, want := terminal.Records(), sess.status.Records(); !slices.Equal(got, want) {
		t.Fatalf("the terminal has %+v, the daemon has %+v", got, want)
	}
	if root, ok := terminal.Root(); !ok || root.Report != statusBlocked {
		t.Fatalf("the terminal has %+v, want the report that came in two reads", root)
	}
}

func TestSessionListHasTheProgramStatus(t *testing.T) {
	table := newTestTable(t)
	table.fakeSession(1) // no record set: an older session host
	statusSession(table, 2, statusBlocked)
	// The root is idle and a subagent works: the list shows the subagent.
	statusSession(table, 3, osc7501.Report{State: osc7501.StateIdle, App: "kit"}, statusChild)
	statusSession(table, 4) // reported nothing

	var buf lockedBuffer
	conn := table.conns.addLocal(newFrameSink(&buf))
	table.sendSessionList(conn.id)

	frame, err := ReadFrame(&buf)
	if err != nil {
		t.Fatalf("read the list: %v", err)
	}
	if frame.Type != FrameSessionListReply {
		t.Fatalf("frame type = %#x, want the session list", frame.Type)
	}
	var infos []sessionInfo
	if err := json.Unmarshal(frame.Payload, &infos); err != nil {
		t.Fatalf("decode the list: %v", err)
	}
	if len(infos) != 4 {
		t.Fatalf("%d sessions, want 4", len(infos))
	}
	type status struct{ state, kind, message string }
	want := []status{
		{},
		{"blocked", "permission", "Approval needed"},
		{"working", "", "reviewer"},
		{},
	}
	for i, info := range infos {
		if got := (status{info.State, info.Kind, info.Message}); got != want[i] {
			t.Errorf("session %d: status = %+v, want %+v", info.ID, got, want[i])
		}
	}

	// A session with no state has no status keys, so the row is the one
	// that an older client knows.
	var rows []map[string]any
	if err := json.Unmarshal(frame.Payload, &rows); err != nil {
		t.Fatalf("decode the rows: %v", err)
	}
	for _, key := range []string{"state", "kind", "message"} {
		if _, ok := rows[0][key]; ok {
			t.Errorf("the row of a session with no state has the key %q", key)
		}
	}
}

// The session list comes from a daemon, which can be a different machine and
// a different build. The client does not trust it.
func TestSessionStatusFromTheDaemonIsChecked(t *testing.T) {
	long := strings.Repeat("é", osc7501.MaxMsgBytes)
	tests := []struct {
		name    string
		in      sessionInfo
		state   osc7501.State
		kind    osc7501.Kind
		message string
	}{
		{"a correct row", sessionInfo{State: "blocked", Kind: "permission", Message: "Approval needed"},
			osc7501.StateBlocked, osc7501.KindPermission, "Approval needed"},
		{"no state", sessionInfo{}, "", "", ""},
		{"a kind with a state that is not blocked", sessionInfo{State: "working", Kind: "permission", Message: "bash"},
			osc7501.StateWorking, "", "bash"},
		{"a kind that is not known", sessionInfo{State: "blocked", Kind: "coffee"}, osc7501.StateBlocked, "", ""},
		{"a state that is not known", sessionInfo{State: "sleeping", Kind: "auth", Message: "zzz"}, "", "", ""},
		{"clear is not a state of a record", sessionInfo{State: "clear"}, "", "", ""},
		{"control characters in the message", sessionInfo{State: "error", Message: "a\x1b]0;title\x07b\nc"},
			osc7501.StateError, "", "a ]0;title b c"},
		{"a message that is too long", sessionInfo{State: "error", Message: long},
			osc7501.StateError, "", long[:osc7501.MaxMsgBytes]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state, kind, message := sessionStatus(tt.in)
			if state != tt.state || kind != tt.kind || message != tt.message {
				t.Errorf("sessionStatus() = %q, %q, %q; want %q, %q, %q",
					state, kind, message, tt.state, tt.kind, tt.message)
			}
		})
	}
}

// When a session leaves the screen of a client, the client removes the
// records of that session from its terminal, and no late output of the
// session can put one back.
func TestClientClearsTheProgramStatusWhenASessionLeaves(t *testing.T) {
	terminal := osc7501.NewTracker()
	terminal.Feed([]byte(osc7501.Encode(statusBlocked) + osc7501.Encode(statusChild)))
	terminal.Feed([]byte(sessionLeaveSeq))
	if recs := terminal.Records(); len(recs) != 0 {
		t.Fatalf("records after the session left: %+v", recs)
	}

	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = outW
	defer func() { os.Stdout = old; _ = outR.Close() }()

	conn := newClientConn(&lockedBuffer{})
	conn.attached.Store(true)
	if err := conn.writeSessionOutput([]byte("shown ")); err != nil {
		t.Fatalf("write session output: %v", err)
	}
	conn.leaveSession()
	// A frame that the read loop had in its hand when the session left.
	if err := conn.writeSessionOutput([]byte(osc7501.Encode(statusBlocked))); err != nil {
		t.Fatalf("write session output: %v", err)
	}
	_, _ = os.Stdout.WriteString(sessionLeaveSeq)
	_ = outW.Close()

	got, err := io.ReadAll(outR)
	if err != nil {
		t.Fatal(err)
	}
	if want := "shown " + sessionLeaveSeq; string(got) != want {
		t.Fatalf("the terminal got %q, want %q", got, want)
	}
}

// A user turns the reports off for a terminal that shows the sequence as
// text. The setting of the session is not sufficient for that: the session
// can be older than the setting or run on a different machine, and the daemon
// and the client write sequences of their own. The client is what writes to
// the terminal, so the client keeps all of them from it.
func TestClientKeepsTheProgramStatusFromATerminalThatMustNotGetIt(t *testing.T) {
	off := AttachOptions{NoProgramStatus: true}
	if got := off.leaveSeq(); got != terminalResetSeq {
		t.Fatalf("leave sequence with the reports off = %q, want only the mode reset", got)
	}
	if got := (AttachOptions{}).leaveSeq(); got != sessionLeaveSeq {
		t.Fatalf("leave sequence = %q, want the mode reset and the clear", got)
	}

	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = outW
	defer func() { os.Stdout = old; _ = outR.Close() }()

	conn := newClientConn(&lockedBuffer{})
	conn.statusFilter = osc7501.NewTracker()
	conn.attached.Store(true)
	report := osc7501.Encode(statusBlocked)
	half := len(report) / 2
	for _, frame := range []string{
		// What the daemon gives at attach, and other sequences.
		osc7501.ClearAll + osc7501.Encode(statusWorking) + "shown \x1b[1mbold\x1b[0m",
		// A report in two frames.
		" one " + report[:half],
		report[half:] + "two ",
		// The session leaves the screen in the middle of a sequence.
		"three" + report[:half],
	} {
		if err := conn.writeSessionOutput([]byte(frame)); err != nil {
			t.Fatalf("write session output: %v", err)
		}
	}
	conn.leaveSession()
	_, _ = os.Stdout.WriteString(off.leaveSeq())

	// The next session starts with a clean stream.
	conn.attached.Store(true)
	if err := conn.writeSessionOutput([]byte(" next")); err != nil {
		t.Fatalf("write session output: %v", err)
	}
	_ = outW.Close()

	got, err := io.ReadAll(outR)
	if err != nil {
		t.Fatal(err)
	}
	if want := "shown \x1b[1mbold\x1b[0m one two three" + terminalResetSeq + " next"; string(got) != want {
		t.Fatalf("the terminal got %q, want %q", got, want)
	}
}
