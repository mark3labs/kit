package daemon

import (
	"errors"
	"sync"
	"sync/atomic"

	"github.com/mark3labs/kit/internal/osc7501"
)

// outputReadSize is the size of one read of session output. A Tracker can
// hold back the start of a report from one read and give it with the next
// one. With those bytes, the output for one frame is not larger than
// chunkSize.
const outputReadSize = chunkSize - osc7501.MaxSequenceBytes

// statusLink puts the output of a session and the replays of its program
// status records (OSC 7501) in one order on one link: the link from the
// daemon to one client, or the link from a session host to its daemon.
//
// Two goroutines write to such a link. One reads the output of the session,
// gives it to the Tracker and writes it. The other writes a replay of the
// record set when the receiver needs it: at an attach, at a redraw, when a
// daemon adopts a session. The receiver must get each report one time, and in
// the order in which the Tracker got it:
//
//   - A replay that is older than a report before it puts an old record back.
//   - A report that the replay has already, and that comes after it, is
//     applied a second time. With a full record set that is not harmless: a
//     record that came and went in that output removes a different record.
//
// So each writer holds mu for its write. A replay is taken with mu held, and
// its version is kept. Output that comes later, and whose reports that replay
// has already, is written without them. Output that the Tracker got after the
// replay keeps its reports.
//
// Each link has its own lock. A client that does not read stops the output
// to that client, and not the replay to a different client.
//
// For a client of the daemon, a link is one attachment of the client to one
// session. The client gets a new link each time it attaches, and the link
// ends when the client detaches or attaches again. The reader of a session
// chooses the links to write to, and can then wait for a different client.
// When it writes, a client can be on a different session already, or have a
// new replay of the same session. Output for an attachment that is over
// must not get to the client: see ended.
type statusLink struct {
	mu sync.Mutex
	// replayed is the version of the record set in the last replay on this
	// link.
	replayed uint64
	// ended says that the attachment of this link is over. mu does not
	// guard it: a detach must not wait for a write to a client that does
	// not read. The connection of the client reads it with its own lock
	// held (see frameSink.writeIf), which gives the order that is
	// necessary.
	ended atomic.Bool
}

// errLinkEnded is the result of a write for an attachment that is over.
var errLinkEnded = errors.New("daemon: the client left the session")

// end says that the attachment of the link is over.
func (l *statusLink) end() { l.ended.Store(true) }

// current reports whether the attachment of the link is not over.
func (l *statusLink) current() bool { return !l.ended.Load() }

// statusOutput is one read of session output, after the Tracker read it.
type statusOutput struct {
	// live is the output with each report in one piece. kept is the same
	// output without the reports. See osc7501.Tracker.FilterRelay.
	live, kept []byte
	// version is the version of the record set after this output, and
	// changed says if this output changed the set.
	version uint64
	changed bool
	// reset says if this output has a full reset of the terminal.
	reset bool
}

// readStatusOutput gives one read of session output to tracker and returns
// the result. live and kept are buffers to use again. Only one goroutine may
// call it for a tracker: the numbers before and after must be from the same
// read.
func readStatusOutput(tracker *osc7501.Tracker, live, kept, chunk []byte) statusOutput {
	version, resets := tracker.Version(), tracker.Resets()
	kept, live = tracker.FilterRelay(kept[:0], live[:0], chunk)
	after := tracker.Version()
	return statusOutput{
		live: live, kept: kept,
		version: after, changed: after != version,
		reset: tracker.Resets() != resets,
	}
}

// writeOutput writes one read of session output to the link. tracker is the
// Tracker that read the output; it is not used for output that changed
// nothing.
func (l *statusLink) writeOutput(out statusOutput, tracker *osc7501.Tracker, write func(p []byte) error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !out.changed || l.replayed < out.version {
		if len(out.live) > 0 {
			_ = write(out.live)
		}
		return
	}
	// A replay that is on the link already has the reports of this output.
	if len(out.kept) > 0 {
		if err := write(out.kept); err != nil {
			return
		}
	}
	if out.reset {
		// The output has a full reset, and the receiver now gets it after
		// the replay: it has no records. Give them again.
		l.writeReplayLocked(tracker, write)
	}
}

// writeReplay writes the record set of tracker to the link.
func (l *statusLink) writeReplay(tracker *osc7501.Tracker, write func(p []byte) error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.writeReplayLocked(tracker, write)
}

// writeReplayLocked is writeReplay for a caller that holds mu.
func (l *statusLink) writeReplayLocked(tracker *osc7501.Tracker, write func(p []byte) error) {
	// A full record set is larger than one frame. Each part has only
	// complete reports, and no output goes between the parts.
	parts, version := tracker.Replay(chunkSize)
	for _, part := range parts {
		if err := write(part); err != nil {
			return
		}
	}
	l.replayed = version
}
