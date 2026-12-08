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
	sess.attachClient(conn.id, winSize{})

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

	quiet := statusSession(table, 1)
	quiet.attachClient(conn.id, winSize{})
	table.sendProgramStatus(quiet, conn.id)
	if payloads := readDataFrames(t, &buf); len(payloads) != 1 || string(payloads[0]) != osc7501.ClearAll {
		t.Fatalf("replay = %q, want only the clear", payloads)
	}

	// A session with no record set at all is left alone.
	buf = lockedBuffer{}
	older := table.fakeSession(2)
	older.attachClient(conn.id, winSize{})
	table.sendProgramStatus(older, conn.id)
	if payloads := readDataFrames(t, &buf); len(payloads) != 0 {
		t.Fatalf("a session with no record set got %q", payloads)
	}

	// A client that is not attached to a session gets no replay of it: the
	// records are not for the screen that the client shows.
	table.sendProgramStatus(statusSession(table, 3, statusBlocked), conn.id)
	if payloads := readDataFrames(t, &buf); len(payloads) != 0 {
		t.Fatalf("a client that is not attached got %q", payloads)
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
	sess.attachClient(conn.id, winSize{})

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

// sharedBuffer is a client connection that the test reads while the daemon
// writes to it.
type sharedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	// duringWrite, if it is set, runs one time in the middle of the next
	// write: the daemon has started the write and has not completed it.
	duringWrite func()
}

func (b *sharedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	hook := b.duringWrite
	b.duringWrite = nil
	n, err := b.buf.Write(p)
	b.mu.Unlock()
	if hook != nil {
		hook()
	}
	return n, err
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

// watchedSession is a session whose output the test writes, with one client
// that is attached. The daemon reads the output and gives it to the client,
// as for a real session.
type watchedSession struct {
	table *sessionTable
	sess  *remoteSession
	wire  uint32
	buf   *sharedBuffer
	out   *io.PipeWriter
	ended chan struct{}
}

func newWatchedSession(t *testing.T, reports ...osc7501.Report) *watchedSession {
	t.Helper()
	table := newTestTable(t)
	// The table is closing: the end of this session must not retire it.
	table.closing.Store(true)

	r, w := io.Pipe()
	ws := &watchedSession{table: table, buf: &sharedBuffer{}, out: w, ended: make(chan struct{})}
	ws.sess = statusSession(table, 1, reports...)
	ws.sess.io = &streamIO{r: r, ended: ws.ended}
	ws.wire = table.conns.addLocal(newFrameSink(ws.buf)).id
	ws.sess.attachClient(ws.wire, winSize{80, 24})
	table.watchSession(ws.sess)
	t.Cleanup(func() {
		// The end of the stream stops the reader.
		_ = w.Close()
		close(ws.ended)
	})
	return ws
}

// write gives the daemon one read of session output.
func (ws *watchedSession) write(t *testing.T, part string) {
	t.Helper()
	if _, err := ws.out.Write([]byte(part)); err != nil {
		t.Fatalf("write session output: %v", err)
	}
}

// await waits until the client has exactly want.
func (ws *watchedSession) await(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for ws.buf.data(t) != want {
		if time.Now().After(deadline) {
			t.Fatalf("the client got %q, want %q", ws.buf.data(t), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// awaitRecord waits until the daemon has a record with the ID and the state.
func (ws *watchedSession) awaitRecord(t *testing.T, id string, state osc7501.State) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if slices.ContainsFunc(ws.sess.status.Records(), func(r osc7501.Record) bool { return r.ID == id && r.State == state }) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the daemon has %+v, want the record %q with the state %q", ws.sess.status.Records(), id, state)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// whileLinkHeld runs fn with the link of the client held, as a replay holds
// it: the daemon cannot write session output to the client in that time. fn
// gets the link. The link is free again when fn fails the test, so the
// reader of the session can stop.
func (ws *watchedSession) whileLinkHeld(fn func(link *statusLink)) {
	link := ws.sess.attachment(ws.wire)
	link.mu.Lock()
	defer link.mu.Unlock()
	fn(link)
}

// terminal returns the records of a terminal that got what the client got.
func (ws *watchedSession) terminal(t *testing.T) *osc7501.Tracker {
	t.Helper()
	terminal := osc7501.NewTracker()
	terminal.Feed([]byte(ws.buf.data(t)))
	return terminal
}

// A read of the session output can end in the middle of a report, and a
// client can attach at that moment. The replay to that client then goes out
// between the two reads. If the client had the first half of the report
// already, the replay would stop the report: the terminal would keep the
// older state from the replay, for example "working" for a session that
// waits for an approval. So the start of a report waits for its end.
func TestProgramStatusReplayBetweenTwoReadsOfAReport(t *testing.T) {
	ws := newWatchedSession(t, statusWorking)

	report := osc7501.Encode(statusBlocked)
	half := len(report) / 2
	ws.write(t, "before "+report[:half])
	// The client has the output up to the report, and no part of the report.
	ws.await(t, "before ")

	ws.table.sendProgramStatus(ws.sess, ws.wire)
	replay := osc7501.ClearAll + osc7501.Encode(statusWorking)
	ws.await(t, "before "+replay)

	ws.write(t, report[half:]+" after")
	ws.await(t, "before "+replay+report+" after")

	terminal := ws.terminal(t)
	if got, want := terminal.Records(), ws.sess.status.Records(); !slices.Equal(got, want) {
		t.Fatalf("the terminal has %+v, the daemon has %+v", got, want)
	}
	if root, ok := terminal.Root(); !ok || root.Report != statusBlocked {
		t.Fatalf("the terminal has %+v, want the report that came in two reads", root)
	}
}

// The output of the session goes to the client from a different goroutine. A
// report that the daemon gets while it writes a replay is not in that replay.
// It must get to the client after the last part of the replay: a part that
// comes after the report has the older record, and puts it back.
//
// The connection of the client keeps one frame whole. It does not keep the
// parts of a replay together: the link of the client does that. So the report
// comes between two parts here, when no lock of the connection is held.
func TestProgramStatusReportDuringAReplayComesAfterIt(t *testing.T) {
	ws := newWatchedSession(t)
	// A record set that is larger than one frame. The record that changed
	// last is in the last part of the replay.
	const last = "job/last"
	text := strings.Repeat("x", osc7501.MaxMsgBytes)
	for i := 1; i < osc7501.MaxRecords; i++ {
		ws.sess.status.Feed([]byte(osc7501.Encode(osc7501.Report{State: osc7501.StateWorking, ID: fmt.Sprintf("job/%d", i), Msg: text})))
	}
	ws.sess.status.Feed([]byte(osc7501.Encode(osc7501.Report{State: osc7501.StateWorking, ID: last, Msg: text})))
	parts, _ := ws.sess.status.Replay(chunkSize)
	if len(parts) < 2 {
		t.Fatalf("the replay has %d parts, want more than one", len(parts))
	}
	replay := string(bytes.Join(parts, nil))
	done := osc7501.Encode(osc7501.Report{State: osc7501.StateDone, ID: last})

	link := ws.sess.attachment(ws.wire)
	sent := 0
	link.writeReplay(ws.sess.status, func(part []byte) error {
		err := ws.table.writeAttached(ws.wire, link, part)
		if sent++; sent > 1 {
			return err
		}
		// After the first part: the child reports, and the daemon reads the
		// report. The reader of the session then writes it to the client,
		// if nothing stops it. It gets some time for that.
		ws.write(t, done)
		ws.awaitRecord(t, last, osc7501.StateDone)
		for end := time.Now().Add(100 * time.Millisecond); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
			if strings.Contains(ws.buf.data(t), done) {
				break
			}
		}
		return err
	})

	ws.await(t, replay+done)
	terminal := ws.terminal(t)
	if got, want := terminal.Records(), ws.sess.status.Records(); !slices.Equal(got, want) {
		t.Fatalf("the terminal and the daemon do not have the same records")
	}
	if !slices.ContainsFunc(terminal.Records(), func(r osc7501.Record) bool { return r.ID == last && r.State == osc7501.StateDone }) {
		t.Fatalf("the terminal does not have the report that came during the replay")
	}
}

// The daemon reads a report before it writes the report to a client. A
// replay to that client can go out between the two, and it has the report
// already. If the report came a second time after the replay, a terminal with
// a full record set would lose a record: a record that came and went in that
// output removes the oldest one, and the replay does not come again. So the
// output goes without the reports that the client got in the replay.
func TestProgramStatusReportInAReplayIsNotSentAgain(t *testing.T) {
	ws := newWatchedSession(t)
	for i := 1; i < osc7501.MaxRecords; i++ {
		ws.sess.status.Feed([]byte(osc7501.Encode(osc7501.Report{State: osc7501.StateIdle, ID: fmt.Sprintf("job/%d", i)})))
	}

	// The daemon cannot write to the client now: a replay has the link.
	ws.whileLinkHeld(func(link *statusLink) {
		// One record comes and goes, and one more stays: the set is full.
		x := osc7501.Report{State: osc7501.StateWorking, ID: "x"}
		y := osc7501.Report{State: osc7501.StateWorking, ID: "y"}
		ws.write(t, "one "+osc7501.Encode(x)+osc7501.Encode(osc7501.Report{State: osc7501.StateClear, ID: "x"})+osc7501.Encode(y)+" two")
		ws.awaitRecord(t, "y", osc7501.StateWorking)

		link.writeReplayLocked(ws.sess.status, func(part []byte) error {
			return ws.table.writeAttached(ws.wire, link, part)
		})
	})

	parts, _ := ws.sess.status.Replay(chunkSize)
	replay := string(bytes.Join(parts, nil))
	ws.await(t, replay+"one  two")
	terminal := ws.terminal(t)
	if got, want := terminal.Records(), ws.sess.status.Records(); !slices.Equal(got, want) {
		t.Fatalf("the terminal has %d records, the daemon has %d", len(got), len(want))
	}
	if len(terminal.Records()) != osc7501.MaxRecords {
		t.Fatalf("the terminal has %d records, want a full set", len(terminal.Records()))
	}

	// A report that comes after the replay goes to the client as it is.
	done := osc7501.Encode(osc7501.Report{State: osc7501.StateDone, ID: "y"})
	ws.write(t, done)
	ws.await(t, replay+"one  two"+done)
}

// Output without its reports can still have a full reset of the terminal.
// After a replay, that reset removes the records that the replay gave. The
// client must then get the records again.
func TestProgramStatusFullResetAfterAReplayGivesTheRecordsAgain(t *testing.T) {
	ws := newWatchedSession(t, statusWorking)

	// The daemon cannot write to the client now: a replay has the link.
	y := osc7501.Report{State: osc7501.StateWorking, ID: "y"}
	ws.whileLinkHeld(func(link *statusLink) {
		ws.write(t, "one \x1bc"+osc7501.Encode(y)+" two")
		ws.awaitRecord(t, "y", osc7501.StateWorking)

		link.writeReplayLocked(ws.sess.status, func(part []byte) error {
			return ws.table.writeAttached(ws.wire, link, part)
		})
	})

	replay := osc7501.ClearAll + osc7501.Encode(y)
	ws.await(t, replay+"one \x1bc two"+replay)
	terminal := ws.terminal(t)
	if got, want := terminal.Records(), ws.sess.status.Records(); !slices.Equal(got, want) || len(got) != 1 {
		t.Fatalf("the terminal has %+v, the daemon has %+v", got, want)
	}
}

// The reader of a session chooses the clients for one read of output, and
// writes to them one after the other. A write to one client can take a long
// time, and a client later in the list can leave the session in that time.
// Output that was chosen for an attachment that is over must not get to the
// client: the client is on a different session now, or it has a new replay
// of this one, and the old output is not for its screen and its records.
func TestSessionOutputForAnAttachmentThatIsOverIsNotWritten(t *testing.T) {
	ws := newWatchedSession(t, statusWorking)
	blocked := osc7501.Encode(statusBlocked)
	old := ws.sess.attachment(ws.wire)
	conn := ws.table.conns.get(ws.wire)

	func() {
		// The connection of the client is busy: the reader cannot write.
		conn.sink.mu.Lock()
		defer conn.sink.mu.Unlock()
		ws.write(t, "old "+blocked)
		// The reader holds the link of the client while it waits for the
		// connection, and it takes the link only after it chose its
		// clients. So when the link is held, the output is on its way to
		// the attachment that the client has now.
		deadline := time.Now().Add(5 * time.Second)
		for old.mu.TryLock() {
			old.mu.Unlock()
			if time.Now().After(deadline) {
				t.Fatal("the reader of the session did not start to write the output")
			}
			time.Sleep(time.Millisecond)
		}

		// The client leaves the session and comes back.
		ws.sess.detachClient(ws.wire)
		ws.sess.attachClient(ws.wire, winSize{80, 24})
	}()

	// The client gets a replay for its new attachment, and then the output
	// that comes now. The reader reads that output when it is done with the
	// old output.
	ws.table.sendProgramStatus(ws.sess, ws.wire)
	ws.write(t, " new")
	ws.await(t, osc7501.ClearAll+blocked+" new")
}

// A session that ends removes the wire bindings of its clients. The detach
// of a client that goes to a different session at that moment then finds
// nothing to end. So the session ends its attachments itself: output that
// its reader has not written yet must not get to the client later.
func TestSessionThatEndsEndsItsAttachments(t *testing.T) {
	ws := newWatchedSession(t, statusWorking)
	ws.table.mu.Lock()
	ws.table.wireMap[ws.wire] = ws.sess.id
	ws.table.mu.Unlock()
	link := ws.sess.attachment(ws.wire)

	// The fixture has a table that closes, which keeps its sessions. This
	// table runs, so the session can end.
	ws.table.closing.Store(false)
	ws.table.retireSession(ws.sess.id)

	if link.current() {
		t.Fatal("the attachment of the client is not over")
	}
	// The reader had this output for the client. The client has the
	// goodbye of the session, and gets nothing after it.
	size := func() int {
		ws.buf.mu.Lock()
		defer ws.buf.mu.Unlock()
		return ws.buf.buf.Len()
	}
	before := size()
	link.writeOutput(statusOutput{live: []byte("late output")}, ws.sess.status, func(p []byte) error {
		return ws.table.writeAttached(ws.wire, link, p)
	})
	if after := size(); after != before {
		t.Fatalf("the client got %d bytes after the session ended", after-before)
	}

	// The child of a session that ends can write some more, and the reader
	// reads it. The session has no clients now, so this output goes to no
	// one. The reader is done with the first output when it reads the
	// second one.
	if targets, clients := ws.sess.outputTargets(), ws.sess.clientIDs(); len(targets) != 0 || len(clients) != 0 {
		t.Fatalf("the session that ended has %d attachments and %d clients, want none", len(targets), len(clients))
	}
	ws.write(t, "more output")
	ws.write(t, "the last output")
	if after := size(); after != before {
		t.Fatalf("the client got %d bytes of output that came after the session ended", after-before)
	}
	// A redraw request of the client that was on its way gets no records.
	ws.table.sendProgramStatus(ws.sess, ws.wire)
	if after := size(); after != before {
		t.Fatalf("the client got %d bytes of a replay after the session ended", after-before)
	}
	// A new size of the client that was on its way does not put the client
	// back into the session.
	if got := ws.sess.resizeClient(ws.wire, winSize{100, 30}); got != (winSize{}) || len(ws.sess.clientIDs()) != 0 {
		t.Fatalf("the session that ended has the size %v and %d clients after a resize, want none", got, len(ws.sess.clientIDs()))
	}
}

// The status text of a session can have 2048 bytes, and a frame has 65535.
// A list that does not go into a frame is not sent, and the client then
// waits for it until its time limit. The text is the part that the list can
// do without.
func TestSessionListGoesIntoOneFrame(t *testing.T) {
	text := strings.Repeat("界", osc7501.MaxMsgBytes/len("界"))
	blocked := func(id int, cwd, message string) sessionInfo {
		return sessionInfo{ID: uint64(id), Started: "2026-01-02T03:04:05Z", Cwd: cwd, State: "blocked", Kind: "permission", Message: message}
	}
	list := func(sessions int, cwd, message string) []sessionInfo {
		infos := make([]sessionInfo, sessions)
		for i := range infos {
			infos[i] = blocked(i+1, cwd, message)
		}
		return infos
	}
	decode := func(t *testing.T, payload []byte, sessions int) []sessionInfo {
		t.Helper()
		if len(payload) > maxPayload {
			t.Fatalf("the list has %d bytes, want %d at most", len(payload), maxPayload)
		}
		var infos []sessionInfo
		if err := json.Unmarshal(payload, &infos); err != nil {
			t.Fatalf("decode the list: %v", err)
		}
		if len(infos) != sessions {
			t.Fatalf("the list has %d sessions, want %d", len(infos), sessions)
		}
		return infos
	}
	short := func(message string) bool {
		return message != "" && len(message) <= sessionListMessageBytes && strings.HasPrefix(text, message)
	}
	longPath := "/" + strings.Repeat("d", 579)
	tests := []struct {
		name  string
		infos []sessionInfo
		want  func(id int, got sessionInfo) bool
	}{
		{"all of the text when the list goes into a frame", list(8, "", text), func(id int, got sessionInfo) bool {
			return got == blocked(id, "", text)
		}},
		{"short text when all of the text is too much", list(40, "", text), func(id int, got sessionInfo) bool {
			return short(got.Message) && got == blocked(id, "", got.Message)
		}},
		{"no text when short text is too much", list(500, "", text), func(id int, got sessionInfo) bool {
			return got == blocked(id, "", "")
		}},
		// This list goes into a frame only as a daemon that does not know
		// the status sends it. The client got it before, and must get it.
		{"no status when the state is too much", list(100, longPath, ""), func(id int, got sessionInfo) bool {
			return got == sessionInfo{ID: uint64(id), Started: "2026-01-02T03:04:05Z", Cwd: longPath}
		}},
		{"the state when it goes into a frame", list(90, longPath, ""), func(id int, got sessionInfo) bool {
			return got == blocked(id, longPath, "")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payload, err := encodeSessionList(tt.infos)
			if err != nil {
				t.Fatalf("encode the list: %v", err)
			}
			for i, info := range decode(t, payload, len(tt.infos)) {
				if !tt.want(i+1, info) {
					t.Fatalf("session %d is not as it must be: state %q, kind %q, %d bytes of text, %d bytes of path", i+1, info.State, info.Kind, len(info.Message), len(info.Cwd))
				}
			}
		})
	}

	// The daemon sends such a list.
	table := newTestTable(t)
	const sessions = 40
	for id := uint64(1); id <= sessions; id++ {
		statusSession(table, id, osc7501.Report{State: osc7501.StateBlocked, Kind: osc7501.KindPermission, Msg: text})
	}
	var buf lockedBuffer
	conn := table.conns.addLocal(newFrameSink(&buf))
	table.sendSessionList(conn.id)
	frame, err := ReadFrame(&buf)
	if err != nil || frame.Type != FrameSessionListReply {
		t.Fatalf("frame = %#x (%v), want the session list", frame.Type, err)
	}
	for _, info := range decode(t, frame.Payload, sessions) {
		if info.State != "blocked" || info.Kind != "permission" || !short(info.Message) {
			t.Fatalf("session %d: state %q, kind %q, %d bytes of text", info.ID, info.State, info.Kind, len(info.Message))
		}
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
