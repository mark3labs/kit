package ui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/mark3labs/kit/internal/app"
	"github.com/mark3labs/kit/internal/goal"
	"github.com/mark3labs/kit/internal/message"
	"github.com/mark3labs/kit/internal/ui/commands"
)

// goalStateFor builds a goal state for UI fixtures.
func goalStateFor(status goal.Status) *goal.State {
	return &goal.State{
		ID:        "g1",
		Objective: "Fix the tests",
		Status:    status,
		MaxRounds: goal.MaxRounds,
		Boot:      goal.Boot(),
	}
}

// transcriptTexts joins the visible transcript content for assertions.
func transcriptTexts(m *AppModel) []string {
	var out []string
	for _, item := range m.messages {
		out = append(out, item.Render(80))
	}
	return out
}

// TestGoalCommandDispatch checks /goal <objective> reaches the app layer and
// its result updates the indicator and the transcript.
func TestGoalCommandDispatch(t *testing.T) {
	ctrl := &stubAppController{}
	m, _, _ := newTestAppModel(ctrl)
	ctrl.goalState = goalStateFor(goal.StatusActive)
	ctrl.goalNotice = "Goal: Fix the tests"

	cmd := commands.GetCommandByName("/goal")
	if cmd == nil {
		t.Fatal("/goal is not registered")
	}
	if !cmd.HasArgs {
		t.Error("/goal should take arguments")
	}
	if got := cmd.Complete("p"); len(got) != 1 || got[0] != "pause" {
		t.Errorf("Complete(p) = %v", got)
	}

	m.handleSlashCommand(cmd, "Fix the tests")

	if len(ctrl.goalCalls) != 1 || ctrl.goalCalls[0] != "Fix the tests" {
		t.Fatalf("goal calls = %v", ctrl.goalCalls)
	}
	if m.goalState == nil || m.goalState.Status != goal.StatusActive {
		t.Fatalf("goalState = %+v", m.goalState)
	}
	// The notice line was printed.
	found := false
	for _, text := range transcriptTexts(m) {
		if strings.Contains(text, "Goal: Fix the tests") {
			found = true
		}
	}
	if !found {
		t.Errorf("kickoff notice missing from transcript: %v", transcriptTexts(m))
	}
}

// TestGoalCommandError checks a rejected command is shown, not swallowed.
func TestGoalCommandError(t *testing.T) {
	ctrl := &stubAppController{goalErr: errors.New("boom")}
	m, _, _ := newTestAppModel(ctrl)

	m.handleSlashCommand(commands.GetCommandByName("/goal"), "pause")

	if !strings.Contains(transcriptTexts(m)[len(m.messages)-1], "boom") {
		t.Errorf("error not shown: %v", transcriptTexts(m))
	}
}

// TestGoalBareCommand checks bare /goal: usage with no goal, the sheet with one.
func TestGoalBareCommand(t *testing.T) {
	ctrl := &stubAppController{}
	m, _, _ := newTestAppModel(ctrl)

	m.handleSlashCommand(commands.GetCommandByName("/goal"), "")
	last := transcriptTexts(m)
	if len(last) == 0 || !strings.Contains(last[len(last)-1], goal.Usage) {
		t.Fatalf("usage not shown: %v", last)
	}
	if m.sheet != nil {
		t.Fatal("sheet opened with no goal")
	}

	// With a goal, the sheet opens and offers the controls.
	ctrl.goalState = goalStateFor(goal.StatusActive)
	m.refreshGoalState()
	m.handleSlashCommand(commands.GetCommandByName("/goal"), "   ")
	if m.sheet == nil || !m.sheet.isGoal {
		t.Fatalf("goal sheet did not open: %+v", m.sheet)
	}
	if len(m.sheet.actions) != 3 {
		t.Fatalf("actions = %d, want 3", len(m.sheet.actions))
	}
}

// TestGoalSheetActions checks the sheet's single-key controls run through the
// app layer, and clear closes the sheet.
func TestGoalSheetActions(t *testing.T) {
	ctrl := &stubAppController{goalState: goalStateFor(goal.StatusActive)}
	m, _, _ := newTestAppModel(ctrl)
	m.refreshGoalState()
	m.openGoalSheet()

	// p pauses while the goal is active.
	m.updateSheet(tea.KeyPressMsg{Code: 'p', Text: "p"})
	if len(ctrl.goalCalls) != 1 || ctrl.goalCalls[0] != "pause" {
		t.Fatalf("goal calls = %v, want [pause]", ctrl.goalCalls)
	}
	if m.sheet == nil {
		t.Fatal("pause closed the sheet")
	}

	// r is disabled while active, so it does nothing.
	m.updateSheet(tea.KeyPressMsg{Code: 'r', Text: "r"})
	if len(ctrl.goalCalls) != 1 {
		t.Fatalf("goal calls = %v, want still [pause]", ctrl.goalCalls)
	}

	// x clears and closes.
	m.updateSheet(tea.KeyPressMsg{Code: 'x', Text: "x"})
	if len(ctrl.goalCalls) != 2 || ctrl.goalCalls[1] != "clear" {
		t.Fatalf("goal calls = %v, want [pause clear]", ctrl.goalCalls)
	}
	if m.sheet != nil {
		t.Fatal("clear did not close the sheet")
	}
}

// TestGoalStatusBarIndicator checks the ambient status bar entry per state.
func TestGoalStatusBarIndicator(t *testing.T) {
	ctrl := &stubAppController{}
	m, _, _ := newTestAppModel(ctrl)

	if got := m.renderStatusBar(); strings.Contains(got, "goal") {
		t.Errorf("indicator shown with no goal: %q", got)
	}

	for _, tc := range []struct {
		status goal.Status
		want   string
	}{
		{goal.StatusActive, "◎ goal"},
		{goal.StatusPaused, "◎ goal paused"},
		{goal.StatusComplete, "◎ goal met"},
	} {
		m.goalState = goalStateFor(tc.status)
		if got := m.renderStatusBar(); !strings.Contains(got, tc.want) {
			t.Errorf("status %s: indicator %q missing from %q", tc.status, tc.want, got)
		}
	}
}

// TestGoalHistoryRendering checks the transcript rebuild: the kickoff shows
// as one notice row, continuations and reminders stay out of sight.
func TestGoalHistoryRendering(t *testing.T) {
	kickoff := message.Message{
		Role: message.RoleUser, Source: goal.SourceKickoff, Description: "Goal: Fix the tests",
		Parts: []message.ContentPart{message.TextContent{Text: "kickoff body"}},
	}
	continued := message.Message{
		Role: message.RoleUser, Source: goal.SourceContinue,
		Parts: []message.ContentPart{message.TextContent{Text: "continue body"}},
	}
	reminder := message.Message{
		Role: message.RoleUser, Source: goal.SourceReminder,
		Parts: []message.ContentPart{message.TextContent{Text: "reminder body"}},
	}
	plain := textMessage(message.RoleUser, "typed by the user")

	ctrl := &stubAppController{
		hasSession:     true,
		sessionHistory: []message.Message{plain, kickoff, continued, reminder},
	}
	m, _, _ := newTestAppModel(ctrl)
	m.renderSessionHistory()

	texts := transcriptTexts(m)
	joined := strings.Join(texts, "\n")
	if !strings.Contains(joined, "typed by the user") {
		t.Errorf("plain user message missing: %v", texts)
	}
	if !strings.Contains(joined, "◎ Goal: Fix the tests") {
		t.Errorf("kickoff notice missing: %v", texts)
	}
	if strings.Contains(joined, "kickoff body") {
		t.Errorf("kickoff body leaked into the transcript: %v", texts)
	}
	if strings.Contains(joined, "continue body") || strings.Contains(joined, "reminder body") {
		t.Errorf("hidden goal messages leaked: %v", texts)
	}
}

// TestGoalUpdatedEvent checks the background event path: the indicator
// follows the app's authoritative state, transitions toast, and a cleared
// goal closes its sheet. A stale event snapshot must never overwrite a
// newer state.
func TestGoalUpdatedEvent(t *testing.T) {
	active := goalStateFor(goal.StatusActive)
	ctrl := &stubAppController{goalState: active}
	m, _, _ := newTestAppModel(ctrl)
	m.goalState = active
	m.openGoalSheet()

	paused := goalStateFor(goal.StatusPaused)
	paused.Reason = "Paused by the user"
	ctrl.goalState = paused
	m = sendMsg(m, app.GoalUpdatedEvent{State: paused})

	if m.goalState == nil || m.goalState.Status != goal.StatusPaused {
		t.Fatalf("goalState = %+v", m.goalState)
	}
	// The sheet stays open and shows the new state.
	if m.sheet == nil || !m.sheet.isGoal {
		t.Fatal("goal sheet closed on pause")
	}

	// A stale event carries the old active snapshot, but the app already
	// moved to paused: the display must keep the authoritative state.
	m = sendMsg(m, app.GoalUpdatedEvent{State: active})
	if m.goalState == nil || m.goalState.Status != goal.StatusPaused {
		t.Fatalf("stale event overwrote state: %+v", m.goalState)
	}

	// A cleared goal closes the sheet and clears the indicator.
	ctrl.goalState = nil
	m = sendMsg(m, app.GoalUpdatedEvent{State: nil})
	if m.goalState != nil {
		t.Fatalf("goalState = %+v, want nil", m.goalState)
	}
	if m.sheet != nil {
		t.Fatal("cleared goal did not close the sheet")
	}
}

// TestGoalSheetSubtitleIsLive checks that the sheet subtitle follows live
// goal state: a resume resets the round budget, and the subtitle must not
// stay frozen at the value from when the sheet opened.
func TestGoalSheetSubtitleIsLive(t *testing.T) {
	ctrl := &stubAppController{goalState: goalStateFor(goal.StatusActive)}
	m, _, _ := newTestAppModel(ctrl)
	m.refreshGoalState()
	m.goalState.Rounds = 4
	m.goalState.Status = goal.StatusPaused
	m.openGoalSheet()
	if m.sheet == nil || m.sheet.subtitleFn == nil {
		t.Fatal("goal sheet did not open with a live subtitle")
	}
	if got := m.sheet.subtitleFn(); !strings.Contains(got, "Round 4 of 50") {
		t.Errorf("subtitle = %q, want round 4", got)
	}
	// A resume resets the budget: the subtitle follows.
	m.goalState.Status = goal.StatusActive
	m.goalState.Rounds = 1
	if got := m.sheet.subtitleFn(); !strings.Contains(got, "Round 1 of 50") {
		t.Errorf("subtitle = %q, want round 1", got)
	}
}

// TestGoalRefreshOnSessionHistory checks the indicator is re-read whenever
// the transcript is rebuilt for a different session.
func TestGoalRefreshOnSessionHistory(t *testing.T) {
	ctrl := &stubAppController{goalState: goalStateFor(goal.StatusComplete)}
	m, _, _ := newTestAppModel(ctrl)

	m.renderSessionHistory()
	if m.goalState == nil || m.goalState.Status != goal.StatusComplete {
		t.Fatalf("goalState = %+v, want complete", m.goalState)
	}

	ctrl.goalState = nil
	m.renderSessionHistory()
	if m.goalState != nil {
		t.Fatalf("goalState survived a session switch: %+v", m.goalState)
	}
}
