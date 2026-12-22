package ui

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/mark3labs/kit/internal/app"
	"github.com/mark3labs/kit/internal/goal"
	"github.com/mark3labs/kit/internal/ui/style"
)

// The goal sheet shows the session's goal: the objective, its status, and
// the reason it last changed, with pause, resume, and clear actions. Bare
// /goal opens it when a goal exists; the status bar indicator names the
// state while the sheet is closed.
//
// Like every sheet, its body is built on each render from live state, so a
// loop transition (met, paused) updates the open sheet on its own.

// handleGoalCommand runs /goal: bare /goal opens the goal sheet when a goal
// exists and otherwise prints the usage; arguments set an objective or run
// the pause, resume, or clear controls.
func (m *AppModel) handleGoalCommand(args string) tea.Cmd {
	if m.appCtrl == nil {
		return nil
	}
	if strings.TrimSpace(args) == "" {
		if m.goalState != nil {
			m.openGoalSheet()
			return nil
		}
		m.printSystemMessage(goal.Usage)
		return nil
	}
	result, err := m.appCtrl.RunGoalCommand(args)
	if err != nil {
		m.printSystemMessage(err.Error())
		return nil
	}
	m.applyGoalResult(result)
	return nil
}

// refreshGoalState re-reads the goal indicator from the app layer. Call it
// whenever the session changes: a goal belongs to its session.
func (m *AppModel) refreshGoalState() {
	if m.appCtrl == nil {
		m.goalState = nil
		return
	}
	m.goalState = m.appCtrl.GoalState()
}

// openGoalSheet shows the goal dialog for the current goal state.
func (m *AppModel) openGoalSheet() {
	m.openSheet("◆ Goal", "", sheetInfoMaxW, m.goalSheetBody)
	if m.sheet == nil {
		return
	}
	m.sheet.isGoal = true
	// The round budget is live state: a resume resets it to 1, and the
	// subtitle must follow instead of freezing at the value from when the
	// sheet opened.
	m.sheet.subtitleFn = func() string { return goalSubtitle(m.goalState) }
	m.sheet.actions = []sheetAction{
		{
			binding: bind("p", "pause", "p"),
			enabled: func() bool { return m.goalState != nil && m.goalState.Status == goal.StatusActive },
			run:     func() { m.runGoalControl("pause") },
		},
		{
			binding: bind("r", "resume", "r"),
			enabled: func() bool { return m.goalState != nil && m.goalState.Status == goal.StatusPaused },
			run:     func() { m.runGoalControl("resume") },
		},
		{
			binding: bind("x", "clear", "x"),
			enabled: func() bool { return m.goalState != nil },
			run: func() {
				m.runGoalControl("clear")
				m.sheet = nil
			},
		},
	}
}

// goalSubtitle is the sheet subtitle: the round budget of the goal.
func goalSubtitle(st *goal.State) string {
	if st == nil {
		return "Start one with /goal <objective>."
	}
	return "Round " + strconv.Itoa(st.Rounds) + " of " + strconv.Itoa(st.MaxRounds)
}

// goalSheetBody renders the objective, the status line, and the reason.
func (m *AppModel) goalSheetBody(width int, s helpStyles) []string {
	st := m.goalState
	if st == nil {
		return infoEmpty("No goal is set. Start one with /goal <objective>.", width, s)
	}
	theme := style.GetTheme()
	base := lipgloss.NewStyle().Background(theme.Background)

	var body []string
	// The objective, wrapped to the sheet width.
	body = append(body, sheetText(st.Objective, width, base.Foreground(theme.Text), s)...)
	body = append(body, s.padLine(strings.Repeat(" ", 1), width))

	// The status line: ◎ Active / ◎ Paused / ◎ Met, colored like the status
	// bar indicator.
	statusStyle := base.Foreground(theme.Muted)
	statusText := "◎ Active"
	switch st.Status {
	case goal.StatusPaused:
		statusStyle = base.Foreground(theme.Warning)
		statusText = "◎ Paused"
	case goal.StatusComplete:
		statusStyle = base.Foreground(theme.Success)
		statusText = "◎ Met"
	}
	body = append(body, s.padLine(statusStyle.Render(statusText), width))

	// The reason the goal last changed, when there is one.
	if st.Reason != "" {
		body = append(body, sheetText(st.Reason, width, base.Foreground(theme.VeryMuted), s)...)
	}
	return body
}

// runGoalControl runs a goal control word (pause, resume, clear) through the
// app layer and applies the result to the display.
func (m *AppModel) runGoalControl(control string) {
	if m.appCtrl == nil {
		return
	}
	result, err := m.appCtrl.RunGoalCommand(control)
	if err != nil {
		m.printSystemMessage(err.Error())
		return
	}
	m.applyGoalResult(result)
}

// applyGoalResult updates the goal indicator from a command result and
// prints its transcript notice. User commands answer the user directly, so
// they do not toast; loop-driven transitions arrive as GoalUpdatedEvents.
func (m *AppModel) applyGoalResult(result app.GoalCommandResult) {
	m.goalState = result.State
	m.layoutDirty = true
	if result.Notice != "" {
		m.printSystemMessage("◎ " + result.Notice)
	}
}

// goalIndicator renders the status bar entry for the session's goal: the
// state word, colored like the sheet's status line. It returns "" when the
// session has no goal.
func (m *AppModel) goalIndicator() string {
	st := m.goalState
	if st == nil {
		return ""
	}
	theme := style.GetTheme()
	label := "◎ goal"
	statusStyle := lipgloss.NewStyle().Foreground(theme.Muted)
	switch st.Status {
	case goal.StatusPaused:
		label = "◎ goal paused"
		statusStyle = lipgloss.NewStyle().Foreground(theme.Warning)
	case goal.StatusComplete:
		label = "◎ goal met"
		statusStyle = lipgloss.NewStyle().Foreground(theme.Success)
	}
	return statusStyle.Render(label)
}
