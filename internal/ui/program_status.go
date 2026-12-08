package ui

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/mark3labs/kit/internal/app"
	"github.com/mark3labs/kit/internal/osc7501"
	uicore "github.com/mark3labs/kit/internal/ui/core"
	kit "github.com/mark3labs/kit/pkg/kit"
)

// Program status reports (OSC 7501).
//
// A turn can run for many minutes, and the user frequently works in a
// different tab, pane or session during that time. With the Program Status
// Protocol the TUI tells the terminal what it does: it is idle, it works, it
// waits for the user, it is done, or it failed. A terminal that knows the
// protocol can show that state where the user looks. The Kit daemon reads the
// same reports to show the state of each session in the session picker (see
// internal/daemon and internal/osc7501).
//
// All of it is in this file. No handler sends a report: syncProgramStatus
// calculates the records from the state of the model after each message, and
// sends only what changed. A new way into or out of a state thus cannot
// forget its report.
//
// Privacy: a terminal can show the text of a report in a notification or send
// it to a phone. The text here is general on purpose. It names a tool, and
// never its arguments, the prompt of the user, text from the model or the
// text of an error.

// programStatusApp is the app key of each root report. A report replaces its
// record fully, so each report must have it.
const programStatusApp = "kit"

// programStatusState is what the TUI knows about its records in the terminal.
type programStatusState struct {
	// on is false when the configuration turns the reports off.
	on bool
	// sent has the last report that was given to the terminal for each
	// record ID. The root record has the ID "".
	sent map[string]osc7501.Report
	// writing is true from the moment a sequence is given to Bubble Tea
	// until Bubble Tea has written it. See syncProgramStatus.
	writing bool
	// outcome is how the last turn ended: StateDone, StateError, or "" when
	// there is nothing to tell the user. It stays until the user does
	// something in the TUI. outcomeMsg is the text of a failure.
	outcome    osc7501.State
	outcomeMsg string
	// notATool has the names that the model gave to a tool call and that
	// are not the name of a tool, so that the list of tools is read again
	// only one time for each name. See knownToolName.
	notATool map[string]struct{}
}

// programStatusSeq is the type of the sequences that this file gives to
// tea.Raw. Bubble Tea gives each raw message back to Update after it wrote the
// message; the type tells these from other raw output.
type programStatusSeq string

// syncProgramStatus brings the records in the terminal up to date with the
// model. Update calls it after each message, with that message. It returns the
// command that writes the reports, or nil when nothing changed.
//
// One sequence is in flight at a time. Bubble Tea runs each command in its own
// goroutine, so two raw writes that start close together can change places,
// and the terminal would keep the older state. The next sequence is therefore
// calculated only when the last one is written. States that came and went in
// between are not sent: the terminal needs the current state, not the history.
func (m *AppModel) syncProgramStatus(msg tea.Msg) tea.Cmd {
	st := &m.programStatus
	if !st.on {
		return nil
	}
	if raw, ok := msg.(tea.RawMsg); ok {
		if _, mine := raw.Msg.(programStatusSeq); mine {
			st.writing = false
		}
	}
	m.noteTurnOutcome(msg)
	if st.writing {
		return nil
	}

	want := m.programStatusRecords()
	var seq strings.Builder
	// A record that is not there any more: a subagent or a job that stopped.
	for _, id := range sortedKeys(st.sent) {
		if _, ok := want[id]; !ok {
			seq.WriteString(osc7501.Encode(osc7501.Report{State: osc7501.StateClear, ID: id}))
			delete(st.sent, id)
		}
	}
	for _, id := range sortedKeys(want) {
		report := want[id]
		if last, ok := st.sent[id]; ok && last == report {
			continue
		}
		seq.WriteString(osc7501.Encode(report))
		if st.sent == nil {
			st.sent = make(map[string]osc7501.Report)
		}
		st.sent[id] = report
	}
	if seq.Len() == 0 {
		return nil
	}
	st.writing = true
	return tea.Raw(programStatusSeq(seq.String()))
}

// noteTurnOutcome records how a turn ended, from the message that ended it,
// and forgets it when the user comes back.
//
// "Done" and "error" tell the user that there is a result that they did not
// see. The protocol lets the terminal decide how long to show them. Kit knows
// more: a key press, a paste or a click in the TUI means that the user is
// here and saw the result, so the record goes back to idle then.
func (m *AppModel) noteTurnOutcome(msg tea.Msg) {
	st := &m.programStatus
	switch msg := msg.(type) {
	case tea.KeyPressMsg, tea.PasteMsg, tea.MouseClickMsg:
		st.outcome, st.outcomeMsg = "", ""
	case app.StepCompleteEvent, app.CompactCompleteEvent:
		st.outcome, st.outcomeMsg = osc7501.StateDone, ""
	case app.StepErrorEvent:
		st.outcome, st.outcomeMsg = osc7501.StateError, errorStatusText(msg.Err)
	case app.CompactErrorEvent:
		st.outcome, st.outcomeMsg = osc7501.StateError, errorStatusText(msg.Err)
	case app.StepCancelledEvent:
		// The user stopped the turn: the protocol asks for idle.
		st.outcome, st.outcomeMsg = "", ""
	case uicore.ShellCommandResultMsg:
		switch {
		case msg.TimedOut:
			st.outcome, st.outcomeMsg = osc7501.StateError, "The shell command timed out"
		case msg.Err != nil:
			st.outcome, st.outcomeMsg = osc7501.StateError, "The shell command did not run"
		default:
			st.outcome, st.outcomeMsg = osc7501.StateDone, ""
		}
	}
	// More work is in the queue, or a new turn runs already: the result of
	// the last turn is not what the user waits for.
	if st.outcome == osc7501.StateDone && (len(m.queuedMessages) > 0 || len(m.pendingUserPrints) > 0) {
		st.outcome = ""
	}
	if m.turnRuns() {
		st.outcome, st.outcomeMsg = "", ""
	}
}

// errorStatusText is the text for a turn that failed: one of a small set of
// general causes, or no text when the cause is not known.
//
// The text of the error itself is not sent. It comes from the provider or
// the network, and it can contain an address with the name of an account or
// with a key, or a part of the request. The transcript shows all of it.
//
// The cause is the class that the error has in its chain, and nothing is
// read from its text here. The SDK gives a class to the error of a turn, and
// the app gives one to a compaction that the provider failed (see
// app.CompactErrorEvent). An error with no class has no text: for example an
// extension that cancelled a compaction, whatever its reason says.
func errorStatusText(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, kit.ErrContextOverflow):
		return "Context window full"
	case errors.Is(err, kit.ErrRateLimit):
		return "Rate limit"
	case errors.Is(err, kit.ErrAuth):
		return "Authentication failed"
	case errors.Is(err, kit.ErrProviderUnavailable):
		return "Provider not available"
	case errors.Is(err, kit.ErrInvalidRequest):
		return "Request refused"
	}
	return ""
}

// programStatusRecords returns the records that the terminal must have: the
// root record, and one child record for each subagent and each background job
// that runs.
func (m *AppModel) programStatusRecords() map[string]osc7501.Report {
	records := map[string]osc7501.Report{"": m.rootProgramStatus()}

	// The list of runs is the cached one of the subagent status bar. A read
	// of the full list on each message would copy the events of each run.
	for _, run := range m.subagentStatusRuns() {
		if run.Status != "starting" && run.Status != "running" {
			continue
		}
		segment := osc7501.Segment(strings.TrimPrefix(run.ID, "subagent-"))
		if segment == "" {
			continue
		}
		title := strings.TrimSpace(run.Agent)
		if title == "" {
			title = "Subagent"
		}
		id := "sub/" + segment
		records[id] = osc7501.Report{State: osc7501.StateWorking, ID: id, Title: title}
	}

	if ctrl, ok := m.appCtrl.(jobController); ok {
		for _, job := range ctrl.Jobs() {
			if job.Status != kit.JobRunning {
				continue
			}
			segment := osc7501.Segment(job.ID)
			if segment == "" {
				continue
			}
			title := "Job"
			if kind := strings.TrimSpace(job.Kind); kind != "" {
				title = "Job: " + kind
			}
			id := "job/" + segment
			records[id] = osc7501.Report{State: osc7501.StateWorking, ID: id, Title: title}
		}
	}
	return records
}

// rootProgramStatus calculates the root record from the state of the model.
func (m *AppModel) rootProgramStatus() osc7501.Report {
	report := osc7501.Report{App: programStatusApp}
	st := &m.programStatus
	switch {
	case m.turnBlocked():
		report.State = osc7501.StateBlocked
		report.Kind = m.promptKind
		if m.state == stateOverlay || report.Kind == "" {
			report.Kind = osc7501.KindQuestion
		}
		report.Msg = blockedStatusText(report.Kind)
	case m.turnRuns():
		report.State = osc7501.StateWorking
		report.Msg = m.workingStatusText()
	case st.outcome != "":
		report.State = st.outcome
		report.Msg = st.outcomeMsg
	default:
		report.State = osc7501.StateIdle
	}
	return report
}

// turnRuns reports whether a turn or a shell command of the user runs.
//
// It is agentWorking, and in addition it is true while a prompt or an overlay
// that opened during the turn has the keyboard: the turn is not over then, it
// waits.
func (m *AppModel) turnRuns() bool {
	return m.agentWorking() || m.turnBlocked()
}

// turnBlocked reports whether a turn cannot continue until the user answers
// a prompt or an overlay that opened during the turn.
//
// A prompt or a selector that the user opened at the composer is not a block:
// nothing waits behind it, and the user is there.
func (m *AppModel) turnBlocked() bool {
	switch m.state {
	case statePrompt:
		return m.prompt != nil && m.prePromptState == stateWorking
	case stateOverlay:
		return m.overlay != nil && m.preOverlayState == stateWorking
	}
	return false
}

// blockedStatusText is the text for a turn that waits for the user. The
// question of the prompt itself is not sent: it can contain the arguments of
// a tool.
func blockedStatusText(kind osc7501.Kind) string {
	switch kind {
	case osc7501.KindPermission:
		return "Approval needed"
	case osc7501.KindAuth:
		return "Password needed"
	}
	return "Answer needed"
}

// promptStatusKind is the kind for a prompt of an extension. A kind that is
// empty or not known is a question.
func promptStatusKind(kind string) osc7501.Kind {
	switch k := osc7501.Kind(kind); k {
	case osc7501.KindPermission, osc7501.KindAuth:
		return k
	}
	return osc7501.KindQuestion
}

// activeToolNamer is the part of the stream component that knows which tools
// run. It is optional, so that a different stream component can omit it.
type activeToolNamer interface {
	ActiveToolNames() []string
}

// workingStatusText is the text for a turn that runs: a retry that waits, or
// the name of the tool that runs. It is empty while the model itself works.
func (m *AppModel) workingStatusText() string {
	pane := m.parentConversationPane()
	if pane == nil {
		return ""
	}
	if pane.retryAttempt > 0 {
		return fmt.Sprintf("Retry %d", pane.retryAttempt)
	}
	namer, ok := pane.stream.(activeToolNamer)
	if !ok {
		return ""
	}
	switch names := namer.ActiveToolNames(); {
	case len(names) == 0:
		return ""
	case len(names) == 1 && m.knownToolName(names[0]):
		return names[0]
	case len(names) == 1:
		return "1 tool"
	default:
		return fmt.Sprintf("%d tools", len(names))
	}
}

// knownToolName reports whether name is the name of a tool that Kit gave to
// the model.
//
// The name of a tool call is text from the model. The model can call a tool
// that does not exist, and the name is then any text that the model wrote.
// The stream shows the call all the same, but a report must not have text
// from the model. So only the name of a real tool goes into a report.
func (m *AppModel) knownToolName(name string) bool {
	if slices.Contains(m.toolNames, name) {
		return true
	}
	// The tool can be newer than the list: an extension or an MCP server
	// added it. Read the list again, one time for each name.
	st := &m.programStatus
	if _, asked := st.notATool[name]; asked {
		return false
	}
	m.refreshToolNames()
	if slices.Contains(m.toolNames, name) {
		return true
	}
	if st.notATool == nil || len(st.notATool) >= maxNotAToolNames {
		st.notATool = make(map[string]struct{})
	}
	st.notATool[name] = struct{}{}
	return false
}

// maxNotAToolNames is the limit for programStatusState.notATool. A model
// that makes a new name for each call must not make the set grow.
const maxNotAToolNames = 64

// parentConversationPane returns the pane of the parent agent, also while a
// subagent pane is shown. The root record is about the parent agent.
func (m *AppModel) parentConversationPane() *conversationPane {
	if m.childView != nil && m.parentPane != nil {
		return m.parentPane
	}
	return m.conversationPane
}

func sortedKeys(records map[string]osc7501.Report) []string {
	keys := make([]string, 0, len(records))
	for k := range records {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
