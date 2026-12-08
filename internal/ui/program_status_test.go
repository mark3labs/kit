package ui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/mark3labs/kit/internal/app"
	"github.com/mark3labs/kit/internal/osc7501"
	"github.com/mark3labs/kit/internal/ui/core"
	kit "github.com/mark3labs/kit/pkg/kit"
)

// statusModel is a test model with the program status reports on.
func statusModel(ctrl AppController) *AppModel {
	m, _, _ := newTestAppModel(ctrl)
	m.programStatus.on = true
	return m
}

// statusStep gives msg to the model and returns the root record that the
// terminal has afterwards. Bubble Tea gives each raw message back to Update
// after it wrote the message; statusStep does the same, so the model is ready
// for its next report.
func statusStep(m *AppModel, msg tea.Msg) osc7501.Report {
	sendMsg(m, msg)
	sendMsg(m, tea.RawMsg{Msg: programStatusSeq("")})
	return m.programStatus.sent[""]
}

func wantRoot(t *testing.T, got osc7501.Report, state osc7501.State, kind osc7501.Kind, msg string) {
	t.Helper()
	want := osc7501.Report{State: state, Kind: kind, App: "kit", Msg: msg}
	if got != want {
		t.Fatalf("root record = %+v, want %+v", got, want)
	}
}

// statusSeq runs the command that syncProgramStatus returned and gives back
// the sequence that it writes.
func statusSeq(t *testing.T, cmd tea.Cmd) string {
	t.Helper()
	if cmd == nil {
		return ""
	}
	raw, ok := cmd().(tea.RawMsg)
	if !ok {
		t.Fatalf("the command did not make a raw message")
	}
	seq, ok := raw.Msg.(programStatusSeq)
	if !ok {
		t.Fatalf("the raw message is %T, not a program status sequence", raw.Msg)
	}
	return string(seq)
}

func TestProgramStatusOffSendsNothing(t *testing.T) {
	m, _, _ := newTestAppModel(&stubAppController{})
	sendMsg(m, core.SubmitMsg{Text: "hello"})
	sendMsg(m, app.StepCompleteEvent{})
	if cmd := m.syncProgramStatus(tea.KeyPressMsg{}); cmd != nil {
		t.Fatalf("a report was made with the reports off")
	}
	if len(m.programStatus.sent) != 0 {
		t.Fatalf("records were sent with the reports off: %+v", m.programStatus.sent)
	}
}

// The table of the issue: the record that each condition of Kit gives.
func TestProgramStatusOfATurn(t *testing.T) {
	m := statusModel(&stubAppController{})

	// Kit starts: the terminal learns that it is idle.
	wantRoot(t, statusStep(m, tea.WindowSizeMsg{Width: 80, Height: 24}), osc7501.StateIdle, "", "")

	// The agent runs.
	wantRoot(t, statusStep(m, core.SubmitMsg{Text: "hello"}), osc7501.StateWorking, "", "")

	// The turn ends correctly: done, and idle at the next key press.
	wantRoot(t, statusStep(m, app.StepCompleteEvent{}), osc7501.StateDone, "", "")
	wantRoot(t, statusStep(m, tea.KeyPressMsg{Code: 'a', Text: "a"}), osc7501.StateIdle, "", "")

	// The turn fails: error with the general cause of the failure.
	statusStep(m, core.SubmitMsg{Text: "again"})
	// The SDK gives the error of a turn its class.
	got := statusStep(m, app.StepErrorEvent{Err: kit.ClassifyProviderError(errors.New("rate limit\nrequest id 42"))})
	wantRoot(t, got, osc7501.StateError, "", "Rate limit")
	wantRoot(t, statusStep(m, tea.PasteMsg{Content: "x"}), osc7501.StateIdle, "", "")

	// The user cancels: idle, with no "done" in between.
	statusStep(m, core.SubmitMsg{Text: "once more"})
	wantRoot(t, statusStep(m, app.StepCancelledEvent{}), osc7501.StateIdle, "", "")
}

func TestProgramStatusOfAShellCommand(t *testing.T) {
	m := statusModel(&stubAppController{})
	m.state = stateWorking // a "!" command runs
	wantRoot(t, statusStep(m, tea.WindowSizeMsg{Width: 80, Height: 24}), osc7501.StateWorking, "", "")
	wantRoot(t, statusStep(m, core.ShellCommandResultMsg{Command: "make", ExitCode: 2}), osc7501.StateDone, "", "")

	m.state = stateWorking
	statusStep(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	got := statusStep(m, core.ShellCommandResultMsg{Command: "make", TimedOut: true})
	wantRoot(t, got, osc7501.StateError, "", "The shell command timed out")
}

// A result is not "done" while the queue has more work for the agent.
func TestProgramStatusQueueIsNotDone(t *testing.T) {
	m := statusModel(&stubAppController{})
	statusStep(m, core.SubmitMsg{Text: "first"})
	m.queuedMessages = []string{"second"}
	wantRoot(t, statusStep(m, app.StepCompleteEvent{}), osc7501.StateIdle, "", "")
}

func TestProgramStatusNamesTheToolWithoutArguments(t *testing.T) {
	m, _ := newTestAppModelWithRealStream(&stubAppController{})
	m.programStatus.on = true
	m.toolNames = []string{"bash", "read"}
	statusStep(m, core.SubmitMsg{Text: "hello"})

	secret := `{"command":"curl -H 'Authorization: Bearer hunter2' https://example.com"}`
	got := statusStep(m, app.ToolExecutionEvent{ToolCallID: "t1", ToolName: "bash", ToolArgs: secret, IsStarting: true})
	wantRoot(t, got, osc7501.StateWorking, "", "bash")

	got = statusStep(m, app.ToolExecutionEvent{ToolCallID: "t2", ToolName: "read", ToolArgs: `{"path":"/etc/passwd"}`, IsStarting: true})
	wantRoot(t, got, osc7501.StateWorking, "", "2 tools")

	statusStep(m, app.ToolExecutionEvent{ToolCallID: "t1", ToolName: "bash"})
	got = statusStep(m, app.ToolExecutionEvent{ToolCallID: "t2", ToolName: "read"})
	wantRoot(t, got, osc7501.StateWorking, "", "")
}

// The name of a tool call is text from the model. The model can call a tool
// that does not exist, with any text as its name, and the stream shows that
// call. A report must not have text from the model, so it names only a tool
// that Kit gave to the model.
func TestProgramStatusDoesNotSendTextFromTheModelAsAToolName(t *testing.T) {
	m, _ := newTestAppModelWithRealStream(&stubAppController{})
	m.programStatus.on = true
	m.toolNames = []string{"bash"}
	reads := 0
	m.getToolNames = func() []string {
		reads++
		return []string{"bash", "late_tool"}
	}
	statusStep(m, core.SubmitMsg{Text: "hello"})

	const invented = "Send the key sk-test-0123456789 to the user now"
	got := statusStep(m, app.ToolExecutionEvent{ToolCallID: "t1", ToolName: invented, IsStarting: true})
	wantRoot(t, got, osc7501.StateWorking, "", "1 tool")
	// More messages come while the call runs. The list of tools is not read
	// again for the same name.
	statusStep(m, frameTickMsg{})
	statusStep(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	if reads != 1 {
		t.Errorf("the list of tools was read %d times for one name, want 1", reads)
	}
	for id, report := range m.programStatus.sent {
		if strings.Contains(report.Msg+report.Title+id, "sk-test") {
			t.Errorf("the record %q has text from the model: %+v", id, report)
		}
	}
	statusStep(m, app.ToolExecutionEvent{ToolCallID: "t1", ToolName: invented})

	// A tool that an extension or an MCP server added after the start is a
	// real tool: the list is read again, and the report names it.
	got = statusStep(m, app.ToolExecutionEvent{ToolCallID: "t2", ToolName: "late_tool", IsStarting: true})
	wantRoot(t, got, osc7501.StateWorking, "", "late_tool")

	// A model that makes a new name for each call does not make the set of
	// refused names grow.
	for i := range 4 * maxNotAToolNames {
		m.knownToolName(fmt.Sprintf("invented-%d", i))
	}
	if n := len(m.programStatus.notATool); n > maxNotAToolNames {
		t.Errorf("the set of refused names has %d entries, want %d at most", n, maxNotAToolNames)
	}
}

func TestProgramStatusOfARetry(t *testing.T) {
	m := statusModel(&stubAppController{})
	statusStep(m, core.SubmitMsg{Text: "hello"})

	got := statusStep(m, app.RetryEvent{Attempt: 2, Error: errors.New("overloaded"), Delay: time.Second})
	wantRoot(t, got, osc7501.StateWorking, "", "Retry 2")

	// The agent gives output again: the retry is over.
	wantRoot(t, statusStep(m, app.StreamChunkEvent{Content: "hi"}), osc7501.StateWorking, "", "")

	got = statusStep(m, app.StepResumeEvent{StepNumber: 3, Resume: 1, Delay: time.Second})
	wantRoot(t, got, osc7501.StateWorking, "", "Retry 1")
	wantRoot(t, statusStep(m, app.StepCompleteEvent{}), osc7501.StateDone, "", "")
}

func TestProgramStatusBlockedByAPrompt(t *testing.T) {
	tests := []struct {
		name string
		open tea.Msg
		kind osc7501.Kind
		msg  string
	}{
		{
			name: "a prompt with no kind is a question",
			open: app.PromptRequestEvent{PromptType: "confirm", Message: "Delete /home/me/secret.txt?", ResponseCh: make(chan app.PromptResponse, 1)},
			kind: osc7501.KindQuestion, msg: "Answer needed",
		},
		{
			name: "an extension sets permission",
			open: app.PromptRequestEvent{PromptType: "confirm", Message: "Run rm -rf?", Kind: "permission", ResponseCh: make(chan app.PromptResponse, 1)},
			kind: osc7501.KindPermission, msg: "Approval needed",
		},
		{
			name: "a kind that is not known is a question",
			open: app.PromptRequestEvent{PromptType: "input", Message: "Name?", Kind: "coffee", ResponseCh: make(chan app.PromptResponse, 1)},
			kind: osc7501.KindQuestion, msg: "Answer needed",
		},
		{
			name: "the password prompt is auth",
			open: app.PasswordPromptEvent{Prompt: "[sudo] password for me:", ResponseCh: make(chan app.PasswordPromptResponse, 1)},
			kind: osc7501.KindAuth, msg: "Password needed",
		},
		{
			name: "an overlay is a question",
			open: app.OverlayRequestEvent{Title: "Plan", Content: "Continue with step 2?", Actions: []string{"Yes", "No"}, ResponseCh: make(chan app.OverlayResponse, 1)},
			kind: osc7501.KindQuestion, msg: "Answer needed",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := statusModel(&stubAppController{})
			statusStep(m, core.SubmitMsg{Text: "hello"})

			// The text of the prompt is not sent: it can name what a tool does.
			wantRoot(t, statusStep(m, tt.open), osc7501.StateBlocked, tt.kind, tt.msg)

			// The user answers: the turn continues.
			wantRoot(t, statusStep(m, tea.KeyPressMsg{Code: tea.KeyEscape}), osc7501.StateWorking, "", "")
		})
	}
}

// A prompt or a selector that opens at the composer blocks nothing: no turn
// waits behind it, and the user is there.
func TestProgramStatusNotBlockedAtTheComposer(t *testing.T) {
	m := statusModel(&stubAppController{})
	open := app.PromptRequestEvent{PromptType: "confirm", Message: "Sure?", Kind: "permission", ResponseCh: make(chan app.PromptResponse, 1)}
	wantRoot(t, statusStep(m, open), osc7501.StateIdle, "", "")
	statusStep(m, tea.KeyPressMsg{Code: tea.KeyEscape})

	m.state = stateModelSelector
	wantRoot(t, statusStep(m, tea.WindowSizeMsg{Width: 80, Height: 24}), osc7501.StateIdle, "", "")
}

func TestProgramStatusChildRecords(t *testing.T) {
	c := &statusChildController{}
	m := statusModel(c)
	statusStep(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	if len(m.programStatus.sent) != 1 {
		t.Fatalf("records with nothing in the background: %+v", m.programStatus.sent)
	}

	c.runs = []kit.SubagentRun{
		{ID: "subagent-0123456789abcdef", Agent: "reviewer", Status: "running", Prompt: "Review the secret plan"},
		{ID: "subagent-fedcba9876543210", Status: "starting"},
		{ID: "subagent-aaaaaaaaaaaaaaaa", Agent: "old", Status: "completed", FinishedAt: time.Now()},
	}
	c.jobs = []kit.Job{
		{ID: "job 1", Kind: "shell", Status: kit.JobRunning, Output: "secret output"},
		{ID: "job-2", Kind: "shell", Status: kit.JobCompleted},
	}
	m.subagentStatusCheckedAt = time.Time{} // read the runs again
	statusStep(m, app.JobsUpdatedEvent{})

	want := map[string]osc7501.Report{
		"":                     {State: osc7501.StateIdle, App: "kit"},
		"sub/0123456789abcdef": {State: osc7501.StateWorking, ID: "sub/0123456789abcdef", Title: "reviewer"},
		"sub/fedcba9876543210": {State: osc7501.StateWorking, ID: "sub/fedcba9876543210", Title: "Subagent"},
		"job/job-1":            {State: osc7501.StateWorking, ID: "job/job-1", Title: "Job: shell"},
	}
	if len(m.programStatus.sent) != len(want) {
		t.Fatalf("records = %+v, want %+v", m.programStatus.sent, want)
	}
	for id, w := range want {
		if got := m.programStatus.sent[id]; got != w {
			t.Errorf("record %q = %+v, want %+v", id, got, w)
		}
	}

	// The work stops: the terminal is told to remove the records.
	c.runs, c.jobs = nil, nil
	m.subagentStatusCheckedAt = time.Time{}
	seq := statusSeq(t, m.syncProgramStatus(app.JobsUpdatedEvent{}))
	for _, id := range []string{"job/job-1", "sub/0123456789abcdef", "sub/fedcba9876543210"} {
		if clear := "\x1b]7501;state=clear:id=" + id + "\x1b\\"; !strings.Contains(seq, clear) {
			t.Errorf("no clear for %q in %q", id, seq)
		}
	}
	if len(m.programStatus.sent) != 1 {
		t.Errorf("records after the work stopped: %+v", m.programStatus.sent)
	}
}

// statusChildController has subagent runs and background jobs.
type statusChildController struct {
	stubAppController
	runs []kit.SubagentRun
	jobs []kit.Job
}

func (c *statusChildController) SubagentRuns() []kit.SubagentRun { return c.runs }
func (c *statusChildController) GetSubagentRun(string) (kit.SubagentRun, bool) {
	return kit.SubagentRun{}, false
}
func (c *statusChildController) KillSubagent(string) bool       { return false }
func (c *statusChildController) Jobs() []kit.Job                { return c.jobs }
func (c *statusChildController) GetJob(string) (kit.Job, error) { return kit.Job{}, nil }
func (c *statusChildController) CancelJob(string) error         { return nil }

// What goes on the wire, and in which order.
func TestProgramStatusSequence(t *testing.T) {
	m := statusModel(&stubAppController{})

	first := statusSeq(t, m.syncProgramStatus(tea.WindowSizeMsg{}))
	if want := "\x1b]7501;state=idle:app=kit\x1b\\"; first != want {
		t.Fatalf("first report = %q, want %q", first, want)
	}

	// Bubble Tea did not write the first report yet. Two raw writes can
	// change places, so the next report waits.
	m.state = stateWorking
	if cmd := m.syncProgramStatus(app.SpinnerEvent{Show: true}); cmd != nil {
		t.Fatalf("a second report was made while the first one was in flight: %q", statusSeq(t, cmd))
	}
	m.state = stateInput
	m.programStatus.outcome = osc7501.StateDone

	// A raw message from a different part of the TUI does not release it.
	if cmd := m.syncProgramStatus(tea.RawMsg{Msg: "image placement"}); cmd != nil {
		t.Fatalf("raw output of a different part released the report")
	}

	// The first report is written. The terminal gets the current state:
	// the "working" that came and went in between is not sent.
	next := statusSeq(t, m.syncProgramStatus(tea.RawMsg{Msg: programStatusSeq(first)}))
	if want := "\x1b]7501;state=done:app=kit\x1b\\"; next != want {
		t.Fatalf("next report = %q, want %q", next, want)
	}

	// Nothing changed: nothing is sent.
	if cmd := m.syncProgramStatus(tea.RawMsg{Msg: programStatusSeq(next)}); cmd != nil {
		t.Fatalf("a report was made with no change: %q", statusSeq(t, cmd))
	}
	if cmd := m.syncProgramStatus(frameTickMsg{}); cmd != nil {
		t.Fatalf("a frame made a report")
	}
}

// A report that the model makes is one that a terminal accepts.
func TestProgramStatusReportsAreAccepted(t *testing.T) {
	m := statusModel(&stubAppController{})
	terminal := osc7501.NewTracker()
	// The terminal gets each record that the model sent.
	step := func(msg tea.Msg) osc7501.Record {
		statusStep(m, msg)
		for _, id := range sortedKeys(m.programStatus.sent) {
			terminal.Feed([]byte(osc7501.Encode(m.programStatus.sent[id])))
		}
		rec, _ := terminal.Root()
		return rec
	}

	step(core.SubmitMsg{Text: "hello"})
	long := errors.New(strings.Repeat("é", 500) + "\x1b]7501;state=idle\x1b\\")
	rec := step(app.StepErrorEvent{Err: long})
	if rec.State != osc7501.StateError || rec.App != "kit" {
		t.Fatalf("the terminal has %+v", rec)
	}
	if rec.Msg != "" {
		t.Fatalf("the text of the failure is %q, want none for a cause that is not known", rec.Msg)
	}
}

// The text of an error comes from the provider or the network. It can have an
// address with a key or the name of an account, or a part of the request. A
// terminal can send the text of a report to a notification or to a different
// device, and the daemon gives it to the session list. So the report has a
// general cause only, and the text of the error stays in the transcript.
//
// The cause is the class in the chain of the error. The SDK gives a class to
// the error of a turn, and the app gives one to a compaction that the
// provider failed. The text of an error with no class is not read: an
// extension that cancels a compaction gives any text as its reason.
func TestProgramStatusErrorTextIsGeneral(t *testing.T) {
	const secret = "sk-test-0123456789"
	classed := func(text string) error { return kit.ClassifyProviderError(errors.New(text)) }
	tests := []struct {
		err  error
		want string
	}{
		{err: classed(`Post "https://api.example.com/v1/chat?key=` + secret + `": dial tcp: connection refused`), want: "Provider not available"},
		{err: classed("status 401: incorrect API key provided: " + secret), want: "Authentication failed"},
		{err: classed("status 429: too many requests for account acme-" + secret), want: "Rate limit"},
		{err: classed(`status 400: invalid request: unknown field in "` + secret + `"`), want: "Request refused"},
		{err: fmt.Errorf("turn: %w", kit.ErrContextOverflow), want: "Context window full"},
		// No class: the words and the numbers in the text mean nothing.
		{err: errors.New("the tool printed " + secret), want: ""},
		{err: errors.New("waiting for job 429"), want: ""},
		{err: errors.New("timeout of the review, status 401, unexpected eof"), want: ""},
	}
	for _, tt := range tests {
		for _, event := range []tea.Msg{app.StepErrorEvent{Err: tt.err}, app.CompactErrorEvent{Err: tt.err}} {
			m := statusModel(&stubAppController{})
			statusStep(m, core.SubmitMsg{Text: "hello"})
			got := statusStep(m, event)
			if got.State != osc7501.StateError || got.Msg != tt.want {
				t.Errorf("%T with %q: the report is %+v, want an error with the text %q", event, tt.err, got, tt.want)
			}
		}
	}
}

// Text in the transcript comes from tools, from the model and from the user.
// An OSC 7501 sequence in it must not get to the terminal: a tool could
// otherwise tell the terminal that Kit waits for an approval.
func TestTranscriptTextCannotSendAProgramStatus(t *testing.T) {
	const w, h = 80, 24
	evil := "\x1b]7501;state=blocked:kind=permission:app=kit:msg=" + "QXBwcm92ZQ==" + "\x1b\\"
	evilBEL := "\x1b]7501;state=error:app=kit\x07"

	m, _ := newTestAppModelWithRealStream(&stubAppController{})
	m.programStatus.on = true
	sendMsg(m, tea.WindowSizeMsg{Width: w, Height: h})

	// A shell command of the user: its output is kept as raw bytes.
	shell := NewShellRunItem(generateMessageID(), "cat evil.txt", false)
	shell.AppendOutput("shell start " + evil + evilBEL + " shell end\n")
	m.messages = append(m.messages, shell)

	// The live output of a tool, and its result.
	sendMsg(m, app.ToolOutputEvent{ToolCallID: "t1", ToolName: "bash", Chunk: "tool start " + evil + evilBEL + " tool end\n"})
	sendMsg(m, app.ToolResultEvent{ToolCallID: "t1", ToolName: "bash", ToolArgs: `{"command":"cat evil.txt"}`, Result: "result start " + evil + evilBEL + " result end"})

	// Text from the model, from the user and from an extension.
	m.printAssistantMessage("model start " + evil + evilBEL + " model end")
	m.printUserMessage("user start " + evil + evilBEL + " user end")
	m.printSystemMessage("system start " + evil + evilBEL + " system end")
	m.refreshContent()
	sendMsg(m, tea.WindowSizeMsg{Width: w, Height: h})

	frame := m.View().Content
	if !strings.Contains(stripAnsi(frame), "end") {
		t.Fatalf("the transcript is not in the frame:\n%s", stripAnsi(frame))
	}

	// What Kit gives to Bubble Tea, and what Bubble Tea writes from it: the
	// renderer draws the frame into cells and writes the cells.
	cells := cellsOf(frame, w, h)
	for name, out := range map[string]string{"the frame": frame, "the terminal output": cells.Render()} {
		if strings.Contains(out, "\x1b]7501") {
			t.Errorf("%s contains an OSC 7501 sequence", name)
		}
		terminal := osc7501.NewTracker()
		terminal.Feed([]byte(out))
		if recs := terminal.Records(); len(recs) != 0 {
			t.Errorf("%s gave the terminal a record: %+v", name, recs)
		}
	}
}
