package osc7501

import (
	"bytes"
	"encoding/base64"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// The terminal role: read the reports of a program and keep its records.

// MaxRecords is the number of records that a Tracker keeps. When a report
// would make one more, the record that changed least recently is removed. The
// protocol tells a terminal to keep 64 records or more.
const MaxRecords = 64

// Record is what a terminal keeps for one ID: the keys of the last report
// that used the ID.
type Record struct {
	Report
	// Progress is a percentage from 0 to 100, or -1 if the report has none.
	Progress int
}

// Tracker keeps the records of one terminal up to date from the bytes that a
// program writes to it. It is not a terminal emulator: it finds the OSC 7501
// sequences and the full reset (RIS) and ignores all other bytes.
//
// A Tracker is safe for concurrent use. The zero value is not ready: use
// NewTracker.
type Tracker struct {
	mu      sync.Mutex
	scan    scanner
	records map[string]*trackedRecord
	// clock gives each change of a record its age. version counts the
	// changes of the set. resets counts the full resets in the stream.
	clock   uint64
	version uint64
	resets  uint64
}

type trackedRecord struct {
	rec     Record
	changed uint64
}

// NewTracker returns a Tracker with no records.
func NewTracker() *Tracker {
	return &Tracker{records: make(map[string]*trackedRecord)}
}

// Feed reads one part of the output of the program.
func (t *Tracker) Feed(p []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.scan.feed(p, nil, nil, t)
}

// Filter reads one part of the output of the program, as Feed does. It appends
// the output without the OSC 7501 sequences to dst and returns the result.
// Use it for output that is kept and shown again later: an old report must
// not go to a terminal a second time, because the terminal can tell the user
// about it again.
//
// A sequence can start in one part and end in a later part. Filter holds the
// bytes of such a sequence back until it knows what they are.
func (t *Tracker) Filter(dst, p []byte) []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.scan.feed(p, &dst, nil, t)
	return dst
}

// Relay reads one part of the output of the program, as Feed does. It appends
// the output to dst and returns the result. Use it for output that goes on to
// a terminal, or to a different Tracker, through a link that also carries a
// Replay.
//
// The output is complete and in order. But the bytes of a sequence that can
// be a report are appended only when the sequence is complete, so no result
// ends in the middle of a report. A link that sends each result in one write
// thus never divides a report, and a Replay can go between two writes. If the
// link divided a report, the Replay in the middle would stop the report, and
// the terminal would lose it.
//
// A result is not longer than len(p) + MaxSequenceBytes.
func (t *Tracker) Relay(dst, p []byte) []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.scan.feed(p, nil, &dst, t)
	return dst
}

// FilterRelay does the work of Filter and of Relay in one read: it appends
// the output without the reports to kept, and the output with each report in
// one piece to relay.
func (t *Tracker) FilterRelay(kept, relay, p []byte) ([]byte, []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.scan.feed(p, &kept, &relay, t)
	return kept, relay
}

// Root returns the root record.
func (t *Tracker) Root() (Record, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if e, ok := t.records[""]; ok {
		return e.rec, true
	}
	return Record{}, false
}

// Summary returns the one record that tells a user most about the program:
// a record that is blocked before one that failed, then one that is done, one
// that works, and one that is idle. A program can be idle at its prompt while
// one of its workers is blocked, so the root record alone is not sufficient.
// Between records with the same state, the root record is first, then the
// lowest ID. It returns false if there are no records.
func (t *Tracker) Summary() (Record, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var best Record
	found := false
	for _, rec := range t.sortedLocked() {
		if !found || urgency(rec.State) > urgency(best.State) {
			best, found = rec, true
		}
	}
	return best, found
}

// urgency orders the states for Summary.
func urgency(s State) int {
	switch s {
	case StateBlocked:
		return 4
	case StateError:
		return 3
	case StateDone:
		return 2
	case StateWorking:
		return 1
	}
	return 0
}

// Records returns a copy of all records in ID order. The root record is first.
func (t *Tracker) Records() []Record {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.sortedLocked()
}

// Version returns a number that changes each time a report changes the set.
func (t *Tracker) Version() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.version
}

// Resets returns the number of full resets (RIS) in the stream so far. A
// full reset is not a report: Filter keeps it, and a terminal that gets it
// has no records afterwards.
func (t *Tracker) Resets() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.resets
}

// Replay returns the sequences that give a terminal exactly this record set:
// one report that removes all records, then one report for each record. It
// also returns the version of the set that it describes.
//
// The record that changed least recently is first. A terminal with a full
// set removes the record that it got first, so with this order it removes the
// same record as this Tracker does when the next record comes.
//
// The sequences come in parts of not more than partBytes bytes, for a link
// that has a size limit for one write. No sequence is divided between two
// parts, so other output can go between the parts. A partBytes below
// MaxSequenceBytes is read as MaxSequenceBytes.
//
// A terminal that also gets the live output must get each report one time,
// and in the order in which this Tracker got it. A replay that is older than
// a report before it puts an old record back. A report that the replay has
// already, and that comes after it, is applied a second time, and with a full
// set that removes a record. To prevent the two faults, write the replay and
// the output with one lock for the link, take the replay with the lock held,
// and send output that the replay has already without its reports: compare
// the version from Replay with Version after the read of that output, and
// use the two results of FilterRelay. Output without its reports can still
// have a full reset, which removes the records that the replay gave: see
// Resets, and send a new replay after such output.
func (t *Tracker) Replay(partBytes int) ([][]byte, uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	partBytes = max(partBytes, MaxSequenceBytes)
	parts := [][]byte{[]byte(ClearAll)}
	for _, rec := range t.oldestFirstLocked() {
		// The text of a record is not cleaned again: CleanText can change
		// text that the parser accepted, and the receiver must get the
		// record that this Tracker has.
		seq := encode(rec.Report, rec.Progress, asReceived)
		if last := len(parts) - 1; len(parts[last])+len(seq) <= partBytes {
			parts[last] = append(parts[last], seq...)
		} else {
			parts = append(parts, []byte(seq))
		}
	}
	return parts, t.version
}

func (t *Tracker) sortedLocked() []Record {
	out := make([]Record, 0, len(t.records))
	for _, e := range t.records {
		out = append(out, e.rec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// oldestFirstLocked returns the records in the order in which they changed
// last: the order in which they leave a full set, first to last.
func (t *Tracker) oldestFirstLocked() []Record {
	entries := make([]*trackedRecord, 0, len(t.records))
	for _, e := range t.records {
		entries = append(entries, e)
	}
	// Each change has its own clock value, so the order is total.
	sort.Slice(entries, func(i, j int) bool { return entries[i].changed < entries[j].changed })
	out := make([]Record, len(entries))
	for i, e := range entries {
		out[i] = e.rec
	}
	return out
}

// apply changes the set for one correct report.
func (t *Tracker) apply(rec Record) {
	t.version++
	if rec.State == StateClear {
		if rec.ID == "" {
			clear(t.records)
			return
		}
		for id := range t.records {
			if id == rec.ID || strings.HasPrefix(id, rec.ID+"/") {
				delete(t.records, id)
			}
		}
		return
	}
	t.clock++
	if e, ok := t.records[rec.ID]; ok {
		e.rec, e.changed = rec, t.clock
		return
	}
	if len(t.records) >= MaxRecords {
		oldest, found := "", false
		for id, e := range t.records {
			if !found || e.changed < t.records[oldest].changed {
				oldest, found = id, true
			}
		}
		delete(t.records, oldest)
	}
	t.records[rec.ID] = &trackedRecord{rec: rec, changed: t.clock}
}

// reset removes all records, for a full reset of the terminal.
func (t *Tracker) reset() {
	t.resets++
	if len(t.records) == 0 {
		return
	}
	t.version++
	clear(t.records)
}

// scanner finds OSC 7501 sequences in a byte stream. The stream comes in
// parts, so the scanner keeps its position between calls.
type scanner struct {
	state scanState
	// held has the bytes of a sequence that is not complete: an ESC, the
	// start of an OSC, or an OSC 7501 up to this point. It is never longer
	// than MaxSequenceBytes.
	held []byte
}

type scanState uint8

const (
	// scanGround: not in a sequence that the scanner follows.
	scanGround scanState = iota
	// scanEsc: an ESC came. The next byte says what it starts.
	scanEsc
	// scanHead: in an OSC. Its number is not complete.
	scanHead
	// scanBody: in the body of an OSC 7501.
	scanBody
	// scanBodyEsc: an ESC came in the body. A "\" ends the sequence.
	scanBodyEsc
	// scanDrop: in an OSC 7501 that is too long. Its bytes are dropped.
	scanDrop
	// scanDropEsc: an ESC came in such a sequence.
	scanDropEsc
)

const (
	esc = 0x1b
	bel = 0x07
)

// feed reads p. A correct report goes to t.
//
// If kept is not nil, each byte that is not part of an OSC 7501 sequence is
// appended to it, in order. If whole is not nil, each byte of p is appended
// to it, in order, but a byte of a sequence that can be a report only when
// the scanner knows that the sequence is complete, or that it is no report.
//
// The body of a string sequence (OSC, DCS, APC) cannot contain an ESC, so the
// scanner does not follow sequences of other types: their bytes go through
// scanGround, and no part of them can look like the start of an OSC.
func (s *scanner) feed(p []byte, kept, whole *[]byte, t *Tracker) {
	// emit is for bytes that are not part of an OSC 7501 sequence.
	emit := func(b ...byte) {
		if kept != nil {
			*kept = append(*kept, b...)
		}
		if whole != nil {
			*whole = append(*whole, b...)
		}
	}
	// pass is for the bytes of an OSC 7501 sequence: a report, or a
	// sequence that was stopped or is too long. They are not kept.
	pass := func(b ...byte) {
		if whole != nil {
			*whole = append(*whole, b...)
		}
	}
	// release gives up a sequence that is not an OSC 7501.
	release := func() {
		emit(s.held...)
		s.held = s.held[:0]
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch s.state {
		case scanGround:
			// Most output is not an escape sequence. Go to the next ESC
			// in one step.
			n := bytes.IndexByte(p[i:], esc)
			if n < 0 {
				emit(p[i:]...)
				return
			}
			emit(p[i : i+n]...)
			i += n
			s.held = append(s.held[:0], esc)
			s.state = scanEsc

		case scanEsc:
			switch c {
			case ']':
				s.held = append(s.held, c)
				s.state = scanHead
			case esc:
				// The first ESC started nothing. This one can.
				release()
				s.held = append(s.held, c)
			default:
				if c == 'c' {
					t.reset() // RIS: a full reset removes all records
				}
				release()
				emit(c)
				s.state = scanGround
			}

		case scanHead:
			if c == introducer[len(s.held)] {
				s.held = append(s.held, c)
				if len(s.held) == len(introducer) {
					s.state = scanBody
				}
				continue
			}
			// An OSC with a different number. Look at this byte again: it
			// can be the ESC that ends the sequence.
			release()
			s.state = scanGround
			i--

		case scanBody:
			switch {
			case c == bel:
				pass(s.held...)
				pass(c)
				s.finish(t)
			case len(s.held)+len(terminator) > MaxSequenceBytes:
				// One more byte and its terminator do not fit. A sequence
				// of this length is no report, so its bytes are not held
				// back from here on.
				pass(s.held...)
				s.held = s.held[:0]
				s.state = scanDrop
				i--
			case c == esc:
				s.state = scanBodyEsc
			default:
				s.held = append(s.held, c)
			}

		case scanBodyEsc:
			if c == '\\' {
				pass(s.held...)
				pass(esc, c)
				s.finish(t)
				continue
			}
			// The ESC did not end the sequence: it stopped it. The report
			// is dropped, and the ESC starts something new.
			pass(s.held...)
			s.held = append(s.held[:0], esc)
			s.state = scanEsc
			i--

		case scanDrop:
			switch c {
			case bel:
				pass(c)
				s.state = scanGround
			case esc:
				// Not passed on yet: it can be the start of a report.
				s.state = scanDropEsc
			default:
				pass(c)
			}

		case scanDropEsc:
			if c == '\\' {
				pass(esc, c)
				s.state = scanGround
				continue
			}
			s.held = append(s.held[:0], esc)
			s.state = scanEsc
			i--
		}
	}
}

// finish ends an OSC 7501 sequence. Its bytes are not emitted.
func (s *scanner) finish(t *Tracker) {
	if rec, ok := parseReport(s.held[len(introducer):]); ok {
		t.apply(rec)
	}
	s.held = s.held[:0]
	s.state = scanGround
}

// parseReport reads the body of a report: the pairs between "OSC 7501 ;" and
// ST. It returns false for a report that a terminal must ignore, which
// includes the feature query ("?").
//
// A pair that is not correct is skipped, and the other pairs are used. A
// report that is larger than a limit, or has text that does not decode or
// contains a control character, is ignored fully. So is a report with an ID
// that is not correct: the report names a record, and it must not change a
// different one.
func parseReport(body []byte) (Record, bool) {
	rec := Record{Progress: -1}
	values := make(map[string]string, 8)
	for pair := range strings.SplitSeq(string(body), ":") {
		key, value, found := strings.Cut(pair, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if len(key) > maxKeyBytes {
			return rec, false
		}
		if key == "id" {
			// The ID says which record the report is for. Any other pair
			// that is not correct is skipped, but not this one: the report
			// would then be for the root record, and a clear would remove
			// all records. The value stays as it is, and a value that is
			// no ID stops the report below.
			values[key] = value
			continue
		}
		if !found || !validKey(key) || !validValue(value) {
			continue
		}
		values[key] = value
	}

	rec.State = State(values["state"])
	if !validState(rec.State) {
		return rec, false
	}
	if id, ok := values["id"]; ok {
		if !ValidID(id) {
			// Not the root record: a bad ID must not replace it.
			return rec, false
		}
		rec.ID = id
	}
	if len(values["app"]) > maxAppBytes {
		return rec, false
	}
	title, ok := decodeText(values["title"], maxTitleEncoded, MaxTitleBytes)
	if !ok {
		return rec, false
	}
	msg, ok := decodeText(values["msg"], maxMsgEncoded, MaxMsgBytes)
	if !ok {
		return rec, false
	}
	if rec.State == StateClear {
		return rec, true
	}

	rec.Title, rec.Msg = title, msg
	if app := values["app"]; validName(app, maxAppBytes) {
		rec.App = app
	}
	if kind := Kind(values["kind"]); rec.State == StateBlocked && validKind(kind) {
		rec.Kind = kind
	}
	if rec.State == StateWorking || rec.State == StateBlocked {
		rec.Progress = parseProgress(values["progress"])
	}
	return rec, true
}

// decodeText decodes the base64 text of msg or title. Padding is optional. It
// returns false if the report must be ignored.
func decodeText(value string, maxEncoded, maxDecoded int) (string, bool) {
	if value == "" {
		return "", true
	}
	if len(value) > maxEncoded {
		return "", false
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(value, "="))
	if err != nil || len(raw) > maxDecoded || !utf8.Valid(raw) {
		return "", false
	}
	text := string(raw)
	if strings.ContainsFunc(text, isControl) {
		return "", false
	}
	return text, true
}

// parseProgress returns the percentage in value, or -1 if value is not an
// integer from 0 to 100.
func parseProgress(value string) int {
	if value == "" || len(value) > 3 {
		return -1
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return -1
		}
	}
	n, err := strconv.Atoi(value)
	if err != nil || n > 100 {
		return -1
	}
	return n
}

func validKey(key string) bool {
	if key == "" {
		return false
	}
	for i := 0; i < len(key); i++ {
		if key[i] < 'a' || key[i] > 'z' {
			return false
		}
	}
	return true
}

func validValue(value string) bool {
	for i := 0; i < len(value); i++ {
		c := value[i]
		if !nameByte(c) && c != ',' && c != '/' && c != '=' {
			return false
		}
	}
	return true
}
