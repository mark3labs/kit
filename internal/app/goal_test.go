package app

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mark3labs/kit/internal/goal"
	"github.com/mark3labs/kit/internal/message"
	"github.com/mark3labs/kit/internal/session"
	kit "github.com/mark3labs/kit/pkg/kit"
)

// newGoalTestApp builds an App over an offline Kit and a real file-backed
// session, so goal state persists in a sidecar next to the session file.
// opts carries the goal test seams (judge, continue, compact); Kit and
// TreeSession are filled in.
func newGoalTestApp(t *testing.T, opts Options) (*App, *session.TreeManager) {
	t.Helper()
	k := newEstimateKit(t)
	tm, err := session.CreateTreeSession(t.TempDir())
	if err != nil {
		t.Fatalf("CreateTreeSession: %v", err)
	}
	k.SetTreeSession(tm)
	opts.Kit = k
	opts.TreeSession = tm
	a := New(opts, tm.GetLLMMessages())
	return a, tm
}

// activeState is a goal state armed by this process, ready for the loop.
func activeState(objective string) *goal.State {
	return &goal.State{
		ID:        goal.NewID(),
		Objective: objective,
		Status:    goal.StatusActive,
		MaxRounds: goal.MaxRounds,
		Boot:      goal.Boot(),
		UpdatedAt: time.Now(),
	}
}

// countSource counts session entries by goal source.
func countSource(t *testing.T, tm *session.TreeManager, source string) int {
	t.Helper()
	n := 0
	for _, entry := range tm.GetEntries() {
		if me, ok := entry.(*session.MessageEntry); ok && me.Source == source {
			n++
		}
	}
	return n
}

// judgeReturns builds a GoalJudgeFunc that answers the given verdict JSON
// texts in order, repeating the last one.
func judgeReturns(texts ...string) func(context.Context, kit.CompleteRequest) (kit.CompleteResponse, error) {
	var calls atomic.Int32
	return func(context.Context, kit.CompleteRequest) (kit.CompleteResponse, error) {
		n := int(calls.Add(1)) - 1
		if n >= len(texts) {
			n = len(texts) - 1
		}
		return kit.CompleteResponse{Text: texts[n]}, nil
	}
}

// TestGoalLoopRunsUntilMet drives the whole loop through the real drain
// queue: the kickoff continues from the session context, the reviewer says
// continue once and done once, and the goal completes.
func TestGoalLoopRunsUntilMet(t *testing.T) {
	var judgeCalls atomic.Int32
	a, tm := newGoalTestApp(t, Options{
		GoalJudgeFunc: func(ctx context.Context, req kit.CompleteRequest) (kit.CompleteResponse, error) {
			n := judgeCalls.Add(1)
			// The reviewer must see the conversation, including the kickoff.
			if n == 1 && len(req.Messages) == 0 {
				t.Error("reviewer got no conversation messages")
			}
			if n == 1 {
				return kit.CompleteResponse{Text: `{"verdict":"continue","reason":"not yet","next_step":"run the tests"}`}, nil
			}
			return kit.CompleteResponse{Text: `{"verdict":"done","reason":"tests pass"}`}, nil
		},
	})
	defer a.Close()

	res, err := a.RunGoalCommand("Fix the tests")
	if err != nil {
		t.Fatalf("RunGoalCommand: %v", err)
	}
	if res.State == nil || res.State.Status != goal.StatusActive {
		t.Fatalf("state = %+v, want active", res.State)
	}
	if res.Notice != "Goal: Fix the tests" {
		t.Errorf("notice = %q", res.Notice)
	}
	// The session is named from the objective when it was unnamed.
	if tm.GetSessionName() != "Fix the tests" {
		t.Errorf("session name = %q", tm.GetSessionName())
	}
	// The kickoff is stored as a tagged user message.
	if got := countSource(t, tm, goal.SourceKickoff); got != 1 {
		t.Fatalf("kickoff entries = %d, want 1", got)
	}

	if err := a.WaitForIdle(20 * time.Second); err != nil {
		t.Fatalf("loop did not settle: %v", err)
	}

	st := a.GoalState()
	if st == nil || st.Status != goal.StatusComplete {
		t.Fatalf("state = %+v, want complete", st)
	}
	if st.Reason != "tests pass" {
		t.Errorf("reason = %q", st.Reason)
	}
	if st.Rounds != 1 {
		t.Errorf("rounds = %d, want 1", st.Rounds)
	}
	if got := judgeCalls.Load(); got != 2 {
		t.Errorf("judge calls = %d, want 2", got)
	}
	// One continuation was admitted; the loop stopped at the done verdict.
	if got := countSource(t, tm, goal.SourceContinue); got != 1 {
		t.Errorf("continuation entries = %d, want 1", got)
	}
	// The kickoff's objective block kept the reminder out of the context.
	if got := countSource(t, tm, goal.SourceReminder); got != 0 {
		t.Errorf("reminder entries = %d, want 0", got)
	}
	// Both continue turns produced assistant replies in the session.
	assistants := 0
	for _, entry := range tm.GetEntries() {
		if me, ok := entry.(*session.MessageEntry); ok && me.Role == "assistant" {
			assistants++
		}
	}
	if assistants != 2 {
		t.Errorf("assistant messages = %d, want 2", assistants)
	}
}

// TestGoalCommandControls checks pause, resume, clear, the usage error, and
// the objective length limit. The reviewer always answers blocked, so each
// armed round pauses on its own.
func TestGoalCommandControls(t *testing.T) {
	a, tm := newGoalTestApp(t, Options{
		GoalJudgeFunc: judgeReturns(`{"verdict":"blocked","reason":"needs a decision"}`),
	})
	defer a.Close()

	if _, err := a.RunGoalCommand("Ship the release"); err != nil {
		t.Fatalf("set: %v", err)
	}
	if err := a.WaitForIdle(20 * time.Second); err != nil {
		t.Fatalf("settle: %v", err)
	}
	st := a.GoalState()
	if st == nil || st.Status != goal.StatusPaused || st.Reason != "needs a decision" {
		t.Fatalf("state = %+v, want paused/needs a decision", st)
	}

	// Pause needs an active goal.
	if _, err := a.RunGoalCommand("pause"); err == nil || !strings.Contains(err.Error(), "no active goal") {
		t.Errorf("pause on paused: err = %v", err)
	}

	// Resume re-arms the goal as the first round of a new budget, and the
	// reviewer pauses it again.
	res, err := a.RunGoalCommand("resume")
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if res.State.Status != goal.StatusActive || res.State.Rounds != 1 {
		t.Fatalf("resumed = %+v", res.State)
	}
	if err := a.WaitForIdle(20 * time.Second); err != nil {
		t.Fatalf("settle after resume: %v", err)
	}
	if st := a.GoalState(); st.Status != goal.StatusPaused {
		t.Fatalf("state = %+v, want paused", st)
	}
	// One continuation: the resume prompt. The reviewer blocked instead of
	// continuing, so the loop added none.
	if got := countSource(t, tm, goal.SourceContinue); got != 1 {
		t.Errorf("continuation entries = %d, want 1", got)
	}

	// Clear removes the goal; a second clear fails.
	if _, err := a.RunGoalCommand("clear"); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if a.GoalState() != nil {
		t.Fatal("goal survived clear")
	}
	if _, err := a.RunGoalCommand("clear"); err == nil || !strings.Contains(err.Error(), "no goal is set") {
		t.Errorf("second clear: err = %v", err)
	}

	// A bare command with no objective is rejected; the UI answers a bare
	// /goal itself with the goal sheet or the usage line.
	if _, err := a.RunGoalCommand(""); err == nil || !strings.Contains(err.Error(), "no objective") {
		t.Errorf("bare command: err = %v", err)
	}

	// The objective length limit is enforced.
	if _, err := a.RunGoalCommand(strings.Repeat("a", goal.MaxObjective+1)); err == nil ||
		!strings.Contains(err.Error(), "limited to") {
		t.Errorf("long objective: err = %v", err)
	}
}

// TestGoalUserPauseBeatsRunningReview checks that a user pause lands while
// the reviewer is still running, and the loop's later verdict cannot
// overwrite it: the revision guard drops the stale continuation.
func TestGoalUserPauseBeatsRunningReview(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	a, tm := newGoalTestApp(t, Options{
		GoalJudgeFunc: func(ctx context.Context, req kit.CompleteRequest) (kit.CompleteResponse, error) {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return kit.CompleteResponse{}, ctx.Err()
			}
			// A continue verdict: only the revision guard keeps the loop from
			// appending a continuation behind the user's pause.
			return kit.CompleteResponse{Text: `{"verdict":"continue","reason":"keep going"}`}, nil
		},
	})
	defer a.Close()

	if _, err := a.RunGoalCommand("obj"); err != nil {
		t.Fatalf("set: %v", err)
	}
	// Wait until the reviewer is actually running, so the pause below lands
	// mid-review and exercises the guard instead of racing ahead of it.
	select {
	case <-entered:
	case <-time.After(20 * time.Second):
		t.Fatal("reviewer never ran")
	}
	if _, err := a.RunGoalCommand("PAUSE"); err != nil {
		t.Fatalf("PAUSE: %v", err)
	}
	close(release)
	if err := a.WaitForIdle(20 * time.Second); err != nil {
		t.Fatalf("settle: %v", err)
	}

	st := a.GoalState()
	if st == nil || st.Status != goal.StatusPaused || st.Reason != "Paused by the user" {
		t.Fatalf("state = %+v, want paused by the user", st)
	}
	if got := countSource(t, tm, goal.SourceContinue); got != 0 {
		t.Errorf("continuation entries = %d, want 0", got)
	}
}

// TestGoalStallDetectionPauses checks that a reviewer that keeps saying the
// same thing without progress pauses the goal after MaxStalls rounds.
func TestGoalStallDetectionPauses(t *testing.T) {
	var judgeCalls atomic.Int32
	a, _ := newGoalTestApp(t, Options{
		GoalJudgeFunc: func(ctx context.Context, req kit.CompleteRequest) (kit.CompleteResponse, error) {
			judgeCalls.Add(1)
			return kit.CompleteResponse{Text: `{"verdict":"continue","reason":"still missing"}`}, nil
		},
	})
	defer a.Close()

	if _, err := a.RunGoalCommand("obj"); err != nil {
		t.Fatalf("set: %v", err)
	}
	if err := a.WaitForIdle(20 * time.Second); err != nil {
		t.Fatalf("settle: %v", err)
	}

	st := a.GoalState()
	if st == nil || st.Status != goal.StatusPaused {
		t.Fatalf("state = %+v, want paused", st)
	}
	if !strings.HasPrefix(st.Reason, "Not making progress:") {
		t.Errorf("reason = %q", st.Reason)
	}
	// Rounds 1 and 2 continued with a stall each; the third stalled verdict
	// paused instead of continuing.
	if st.Rounds != 2 {
		t.Errorf("rounds = %d, want 2", st.Rounds)
	}
	if got := judgeCalls.Load(); got != 3 {
		t.Errorf("judge calls = %d, want 3", got)
	}
}

// TestGoalMaxRoundsPauses checks the round backstop.
func TestGoalMaxRoundsPauses(t *testing.T) {
	a, tm := newGoalTestApp(t, Options{
		GoalJudgeFunc: judgeReturns(`{"verdict":"done","reason":"ok"}`),
	})
	defer a.Close()

	if _, err := tm.AppendSyntheticMessage(goal.Kickoff("obj"), goal.SourceKickoff, ""); err != nil {
		t.Fatal(err)
	}
	armed := activeState("obj")
	armed.Rounds = goal.MaxRounds
	a.goalRT.set(armed)

	if a.goalAdmitContinuation() {
		t.Fatal("maxed-out goal must not continue")
	}
	st := a.GoalState()
	if st.Status != goal.StatusPaused || !strings.Contains(st.Reason, "Reached the limit") {
		t.Fatalf("state = %+v", st)
	}
}

// TestGoalBootMismatchPausesOnLoad checks that a goal an earlier process
// left active comes back paused instead of resuming on its own.
func TestGoalBootMismatchPausesOnLoad(t *testing.T) {
	k := newEstimateKit(t)
	tm, err := session.CreateTreeSession(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	k.SetTreeSession(tm)

	stored := activeState("old objective")
	stored.Boot = "some-other-process"
	if err := goal.OpenStore(tm.GetFilePath()).Set(stored); err != nil {
		t.Fatal(err)
	}

	a := New(Options{Kit: k, TreeSession: tm}, nil)
	defer a.Close()

	st := a.GoalState()
	if st == nil || st.Status != goal.StatusPaused {
		t.Fatalf("state = %+v, want paused", st)
	}
	if st.Reason != "The server restarted while the goal was active" {
		t.Errorf("reason = %q", st.Reason)
	}
}

// TestGoalBootMismatchPausesAtIdle checks the same rule inside the loop.
func TestGoalBootMismatchPausesAtIdle(t *testing.T) {
	a, tm := newGoalTestApp(t, Options{
		GoalJudgeFunc: judgeReturns(`{"verdict":"done","reason":"ok"}`),
	})
	defer a.Close()

	if _, err := tm.AppendSyntheticMessage(goal.Kickoff("obj"), goal.SourceKickoff, ""); err != nil {
		t.Fatal(err)
	}
	armed := activeState("obj")
	armed.Boot = "stale-process"
	a.goalRT.set(armed)

	if a.goalAdmitContinuation() {
		t.Fatal("stale goal must not continue")
	}
	if st := a.GoalState(); st.Status != goal.StatusPaused {
		t.Fatalf("state = %+v, want paused", st)
	}
}

// TestGoalRebindsOnSessionSwitch checks that a goal belongs to its session:
// switching sessions loads the new session's goal, usually none.
func TestGoalRebindsOnSessionSwitch(t *testing.T) {
	a, _ := newGoalTestApp(t, Options{})
	defer a.Close()

	a.goalRT.set(activeState("obj"))
	if a.GoalState() == nil {
		t.Fatal("goal should be set")
	}

	fresh := session.InMemoryTreeSession(t.TempDir())
	a.SwitchTreeSession(fresh)
	if a.GoalState() != nil {
		t.Fatal("new session should have no goal")
	}
}

// TestScanGoalRound checks the round walk: markers, progress, and the
// user messages of the round.
func TestScanGoalRound(t *testing.T) {
	a, tm := newGoalTestApp(t, Options{})
	defer a.Close()

	appendUser := func(text string) {
		t.Helper()
		if _, err := tm.AppendMessage(message.Message{
			Role:  message.RoleUser,
			Parts: []message.ContentPart{message.TextContent{Text: text}},
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Nothing stored: no round.
	if r := a.scanGoalRound(); r.found {
		t.Fatal("empty session found a round")
	}

	appendUser("hello")
	if _, err := tm.AppendSyntheticMessage(goal.Kickoff("obj"), goal.SourceKickoff, ""); err != nil {
		t.Fatal(err)
	}
	// An assistant tool call and its result count as progress.
	if _, err := tm.AppendMessage(message.Message{
		Role: message.RoleAssistant,
		Parts: []message.ContentPart{message.ToolCall{
			ID: "call1", Name: "bash", Input: `{"command":"ls"}`, Finished: true,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tm.AppendMessage(message.Message{
		Role: message.RoleTool,
		Parts: []message.ContentPart{message.ToolResult{
			ToolCallID: "call1", Name: "bash", Content: "file.txt",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	appendUser("are we there yet?")

	r := a.scanGoalRound()
	if !r.found || !r.progress {
		t.Fatalf("round = %+v, want found+progress", r)
	}
	if len(r.users) != 1 || r.users[0] != "are we there yet?" {
		t.Errorf("users = %v", r.users)
	}

	// A later marker wins: the scan stops at the newest one.
	if _, err := tm.AppendSyntheticMessage(goal.Continuation("obj", "again"), goal.SourceContinue, ""); err != nil {
		t.Fatal(err)
	}
	appendUser("still going?")
	r = a.scanGoalRound()
	if len(r.users) != 1 || r.users[0] != "still going?" {
		t.Errorf("users after new marker = %v", r.users)
	}
}

// TestScanGoalRoundFollowsCompaction checks that a compaction, which re-roots
// the branch, does not hide the round marker or the round's user messages.
func TestScanGoalRoundFollowsCompaction(t *testing.T) {
	a, tm := newGoalTestApp(t, Options{})
	defer a.Close()

	if _, err := tm.AppendSyntheticMessage(goal.Kickoff("obj"), goal.SourceKickoff, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := tm.AppendMessage(message.Message{
		Role:  message.RoleUser,
		Parts: []message.ContentPart{message.TextContent{Text: "mid-round question"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tm.AppendCompaction("summary", "", 100, 10, 2, nil, nil); err != nil {
		t.Fatal(err)
	}

	r := a.scanGoalRound()
	if !r.found {
		t.Fatal("compaction hid the round marker")
	}
	if !r.progress {
		t.Error("compaction should count as progress")
	}
	if len(r.users) != 1 || r.users[0] != "mid-round question" {
		t.Errorf("users = %v", r.users)
	}
}

// TestGoalReminderInjectedAfterCompaction checks the durable reminder: it
// stays out while the objective is visible, and comes back when compaction
// drops it from the active context.
func TestGoalReminderInjectedAfterCompaction(t *testing.T) {
	a, tm := newGoalTestApp(t, Options{})
	defer a.Close()

	if _, err := tm.AppendSyntheticMessage(goal.Kickoff("Fix it"), goal.SourceKickoff, ""); err != nil {
		t.Fatal(err)
	}
	a.goalRT.set(activeState("Fix it"))

	// The objective block is in the context: no reminder.
	a.goalMaybeRemind()
	if got := countSource(t, tm, goal.SourceReminder); got != 0 {
		t.Fatalf("reminders = %d, want 0 while visible", got)
	}

	// Compaction drops the kickoff from the context.
	if _, err := tm.AppendCompaction("summary", "", 100, 10, 1, nil, nil); err != nil {
		t.Fatal(err)
	}
	a.goalMaybeRemind()
	if got := countSource(t, tm, goal.SourceReminder); got != 1 {
		t.Fatalf("reminders = %d, want 1 after compaction", got)
	}

	// The reminder itself keeps the objective visible: no second copy.
	a.goalMaybeRemind()
	if got := countSource(t, tm, goal.SourceReminder); got != 1 {
		t.Fatalf("reminders = %d, want still 1", got)
	}
}

// TestGoalJudgeMessagesFlatten checks that the reviewer sees tool calls and
// results as text: the reviewer only trusts evidence it can see.
func TestGoalJudgeMessagesFlatten(t *testing.T) {
	a, tm := newGoalTestApp(t, Options{})
	defer a.Close()

	if _, err := tm.AppendMessage(message.Message{
		Role:  message.RoleUser,
		Parts: []message.ContentPart{message.TextContent{Text: "run ls"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tm.AppendMessage(message.Message{
		Role: message.RoleAssistant,
		Parts: []message.ContentPart{message.ToolCall{
			ID: "c1", Name: "bash", Input: `{"command":"ls"}`, Finished: true,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tm.AppendMessage(message.Message{
		Role: message.RoleTool,
		Parts: []message.ContentPart{message.ToolResult{
			ToolCallID: "c1", Name: "bash", Content: "file.txt",
		}},
	}); err != nil {
		t.Fatal(err)
	}

	msgs := a.goalJudgeMessages()
	if len(msgs) != 3 {
		t.Fatalf("messages = %d, want 3", len(msgs))
	}
	if !strings.Contains(msgs[1].Content, "[tool call] bash") || !strings.Contains(msgs[1].Content, "ls") {
		t.Errorf("assistant flatten = %q", msgs[1].Content)
	}
	if !strings.Contains(msgs[2].Content, "[tool result]") || !strings.Contains(msgs[2].Content, "file.txt") {
		t.Errorf("tool flatten = %q", msgs[2].Content)
	}
}

// TestSyntheticMessagePersistence checks that the source and description
// tags survive a session reopen, so the transcript and the loop still know
// their own messages after a restart.
func TestSyntheticMessagePersistence(t *testing.T) {
	dir := t.TempDir()
	tm, err := session.CreateTreeSession(dir)
	if err != nil {
		t.Fatal(err)
	}
	path := tm.GetFilePath()
	id, err := tm.AppendSyntheticMessage("kickoff text", goal.SourceKickoff, "Goal: kickoff")
	if err != nil {
		t.Fatal(err)
	}
	if err := tm.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := session.OpenTreeSession(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()

	me, ok := reopened.GetEntry(id).(*session.MessageEntry)
	if !ok {
		t.Fatal("entry missing after reopen")
	}
	if me.Source != goal.SourceKickoff || me.Description != "Goal: kickoff" || me.Role != "user" {
		t.Fatalf("entry = %+v", me)
	}
	msg, err := me.ToMessage()
	if err != nil {
		t.Fatal(err)
	}
	if msg.Source != goal.SourceKickoff || msg.Description != "Goal: kickoff" {
		t.Fatalf("message tags lost: %+v", msg)
	}
}

// TestGoalReviewerOverflowCompactsAndRetries checks the overflow path: the
// first overflow compacts and retries; a second overflow pauses.
func TestGoalReviewerOverflowCompactsAndRetries(t *testing.T) {
	t.Run("recovers after compaction", func(t *testing.T) {
		var judgeCalls, compactCalls atomic.Int32
		a, tm := newGoalTestApp(t, Options{
			GoalCompactFunc: func(ctx context.Context) error {
				compactCalls.Add(1)
				return nil
			},
			GoalJudgeFunc: func(ctx context.Context, req kit.CompleteRequest) (kit.CompleteResponse, error) {
				if judgeCalls.Add(1) == 1 {
					return kit.CompleteResponse{}, kit.ErrContextOverflow
				}
				return kit.CompleteResponse{Text: `{"verdict":"continue","reason":"keep going"}`}, nil
			},
		})
		defer a.Close()

		if _, err := tm.AppendSyntheticMessage(goal.Kickoff("obj"), goal.SourceKickoff, ""); err != nil {
			t.Fatal(err)
		}
		a.goalRT.set(activeState("obj"))

		if !a.goalAdmitContinuation() {
			t.Fatal("goal should continue after the retry succeeds")
		}
		if compactCalls.Load() != 1 {
			t.Errorf("compactions = %d, want 1", compactCalls.Load())
		}
	})

	t.Run("pauses on repeated overflow", func(t *testing.T) {
		a, tm := newGoalTestApp(t, Options{
			GoalCompactFunc: func(ctx context.Context) error { return nil },
			GoalJudgeFunc: func(ctx context.Context, req kit.CompleteRequest) (kit.CompleteResponse, error) {
				return kit.CompleteResponse{}, kit.ErrContextOverflow
			},
		})
		defer a.Close()

		if _, err := tm.AppendSyntheticMessage(goal.Kickoff("obj"), goal.SourceKickoff, ""); err != nil {
			t.Fatal(err)
		}
		a.goalRT.set(activeState("obj"))

		if a.goalAdmitContinuation() {
			t.Fatal("overflow must not continue")
		}
		st := a.GoalState()
		if st.Status != goal.StatusPaused || !strings.Contains(st.Reason, "too large") {
			t.Fatalf("state = %+v", st)
		}
	})
}

// TestGoalUnusableVerdictPauses checks that a reviewer answer which cannot
// be parsed pauses the goal instead of looping.
func TestGoalUnusableVerdictPauses(t *testing.T) {
	a, tm := newGoalTestApp(t, Options{
		GoalJudgeFunc: judgeReturns("I think the goal is fine, no JSON here."),
	})
	defer a.Close()

	if _, err := tm.AppendSyntheticMessage(goal.Kickoff("obj"), goal.SourceKickoff, ""); err != nil {
		t.Fatal(err)
	}
	a.goalRT.set(activeState("obj"))

	if a.goalAdmitContinuation() {
		t.Fatal("unparseable verdict must not continue")
	}
	st := a.GoalState()
	if st.Status != goal.StatusPaused || !strings.Contains(st.Reason, "no usable verdict") {
		t.Fatalf("state = %+v", st)
	}
}

// TestGoalRoundNotFoundClears checks the reconciliation: when the kickoff
// was reverted or undone, the goal has no round to continue and is dropped.
func TestGoalRoundNotFoundClears(t *testing.T) {
	a, _ := newGoalTestApp(t, Options{
		GoalJudgeFunc: judgeReturns(`{"verdict":"done","reason":"ok"}`),
	})
	defer a.Close()

	// No kickoff in the session at all.
	a.goalRT.set(activeState("obj"))
	if a.goalAdmitContinuation() {
		t.Fatal("must not continue without a round")
	}
	if a.GoalState() != nil {
		t.Fatal("stale goal should be cleared")
	}
}

// TestGoalJudgeCancelPausesGoal checks that cancelling while the reviewer
// runs is a user stop: the goal pauses with the user-stop reason.
func TestGoalJudgeCancelPausesGoal(t *testing.T) {
	entered := make(chan struct{})
	a, _ := newGoalTestApp(t, Options{
		GoalJudgeFunc: func(ctx context.Context, req kit.CompleteRequest) (kit.CompleteResponse, error) {
			close(entered)
			<-ctx.Done()
			return kit.CompleteResponse{}, ctx.Err()
		},
	})
	defer a.Close()

	if _, err := a.RunGoalCommand("obj"); err != nil {
		t.Fatalf("set: %v", err)
	}
	select {
	case <-entered:
	case <-time.After(20 * time.Second):
		t.Fatal("reviewer never ran")
	}

	// ESC during the review cancels the reviewer's context.
	a.CancelCurrentStep()

	if err := a.WaitForIdle(20 * time.Second); err != nil {
		t.Fatalf("settle: %v", err)
	}
	st := a.GoalState()
	if st == nil || st.Status != goal.StatusPaused || st.Reason != "Stopped by the user" {
		t.Fatalf("state = %+v, want paused/Stopped by the user", st)
	}
}

// TestScanGoalRoundSkipsReminders checks that synthetic goal messages are
// not treated as user speech: a reminder between the marker and the leaf must
// not reach the reviewer as a user message, while the scan still finds the
// round marker behind it.
func TestScanGoalRoundSkipsReminders(t *testing.T) {
	a, tm := newGoalTestApp(t, Options{})
	defer a.Close()

	if _, err := tm.AppendSyntheticMessage(goal.Kickoff("obj"), goal.SourceKickoff, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := tm.AppendSyntheticMessage(goal.Reminder("obj"), goal.SourceReminder, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := tm.AppendMessage(message.Message{
		Role:  message.RoleUser,
		Parts: []message.ContentPart{message.TextContent{Text: "real question"}},
	}); err != nil {
		t.Fatal(err)
	}

	r := a.scanGoalRound()
	if !r.found {
		t.Fatal("round marker not found behind the reminder")
	}
	if len(r.users) != 1 || r.users[0] != "real question" {
		t.Errorf("users = %v, want only the typed message", r.users)
	}
}

// TestGoalContinueDeferredWhenInputQueued checks that a user prompt queued
// during the review takes precedence: the loop must not admit a continuation
// behind it, because the review never judged that prompt.
func TestGoalContinueDeferredWhenInputQueued(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	a, tm := newGoalTestApp(t, Options{
		GoalJudgeFunc: func(ctx context.Context, req kit.CompleteRequest) (kit.CompleteResponse, error) {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return kit.CompleteResponse{}, ctx.Err()
			}
			return kit.CompleteResponse{Text: `{"verdict":"continue","reason":"keep going"}`}, nil
		},
	})
	defer a.Close()

	if _, err := tm.AppendSyntheticMessage(goal.Kickoff("obj"), goal.SourceKickoff, ""); err != nil {
		t.Fatal(err)
	}
	a.goalRT.set(activeState("obj"))

	admitted := make(chan bool, 1)
	go func() { admitted <- a.goalAdmitContinuation() }()
	select {
	case <-entered:
	case <-time.After(20 * time.Second):
		t.Fatal("reviewer never ran")
	}
	// The prompt arrives while the review runs: the queue check must happen
	// after the judge, not before it. A check that only ran before the
	// review would see an empty queue here and admit the continuation.
	a.mu.Lock()
	a.queue = append(a.queue, queueItem{Prompt: "user input"})
	a.mu.Unlock()
	close(release)

	select {
	case ok := <-admitted:
		if ok {
			t.Fatal("continuation admitted behind queued user input")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("admission never returned")
	}
	if st := a.GoalState(); st.Rounds != 0 {
		t.Errorf("rounds = %d, want 0: the deferred admission must not commit", st.Rounds)
	}
	if got := countSource(t, tm, goal.SourceContinue); got != 0 {
		t.Errorf("continuation entries = %d, want 0", got)
	}
}

// TestGoalContinueSkippedInMixedBatch checks the executeBatch guard: a batch
// that carries both a user prompt and an admitted continuation runs the
// prompt alone, so no model turn follows the prompt unreviewed. A pure goal
// batch still runs the continuation.
func TestGoalContinueSkippedInMixedBatch(t *testing.T) {
	var promptCalls, continueCalls atomic.Int32
	a, _ := newGoalTestApp(t, Options{
		PromptFunc: func(ctx context.Context, prompt string) (*kit.TurnResult, error) {
			promptCalls.Add(1)
			return &kit.TurnResult{}, nil
		},
		GoalContinueFunc: func(ctx context.Context) (*kit.TurnResult, error) {
			continueCalls.Add(1)
			return &kit.TurnResult{}, nil
		},
	})
	defer a.Close()

	ctx := context.Background()
	if _, err := a.executeBatch(ctx, []queueItem{{Prompt: "user"}, {GoalContinue: true}}, nil); err != nil {
		t.Fatalf("mixed batch: %v", err)
	}
	if promptCalls.Load() != 1 || continueCalls.Load() != 0 {
		t.Fatalf("prompt calls = %d, continuation calls = %d; want 1 and 0", promptCalls.Load(), continueCalls.Load())
	}

	if _, err := a.executeBatch(ctx, []queueItem{{GoalContinue: true}}, nil); err != nil {
		t.Fatalf("goal batch: %v", err)
	}
	if continueCalls.Load() != 1 {
		t.Fatalf("continuation calls = %d, want 1 for a pure goal batch", continueCalls.Load())
	}
}

// TestGoalSaveOrderMatchesState checks that sidecar writes complete in the
// same order as the in-memory changes they follow: after concurrent writers
// finish, the persisted goal must match memory, so a reopen cannot load a
// state that a newer writer already replaced.
func TestGoalSaveOrderMatchesState(t *testing.T) {
	a, tm := newGoalTestApp(t, Options{})
	defer a.Close()

	rt := a.goalRT
	const writers, ops = 8, 40
	var wg sync.WaitGroup
	for w := range writers {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := range ops {
				switch i % 4 {
				case 0:
					rt.set(nil)
				case 1:
					rt.set(activeState(fmt.Sprintf("obj-%d-%d", w, i)))
				case 2:
					if cur := rt.Get(); cur != nil {
						next := cur.Clone()
						next.Reason = "touched"
						next.UpdatedAt = goal.BumpUpdatedAt(cur.UpdatedAt, time.Now())
						rt.setCAS(cur, next)
					}
				case 3:
					if cur := rt.Get(); cur != nil {
						rt.settle(cur, goal.StatusPaused, "touched")
					}
				}
			}
		}(w)
	}
	wg.Wait()

	mem := rt.Get()
	disk := goal.OpenStore(tm.GetFilePath()).Get()
	if (mem == nil) != (disk == nil) {
		t.Fatalf("sidecar and memory disagree on presence: memory=%+v disk=%+v", mem, disk)
	}
	// Compare the full persisted revision: an older revision of the same
	// goal (same ID, stale status or round count) must also be caught.
	if mem != nil && !sameGoalRevision(mem, disk) {
		t.Fatalf("sidecar and memory disagree: memory=%+v disk=%+v", mem, disk)
	}
}

// sameGoalRevision reports whether two states are the same persisted
// revision: every field matches, with UpdatedAt compared as an instant.
func sameGoalRevision(a, b *goal.State) bool {
	return a.ID == b.ID && a.Objective == b.Objective && a.Status == b.Status &&
		a.Reason == b.Reason && a.Rounds == b.Rounds && a.MaxRounds == b.MaxRounds &&
		a.Stalls == b.Stalls && a.Boot == b.Boot && a.UpdatedAt.Equal(b.UpdatedAt)
}

// TestGoalStateChangesDuringReviewAbort checks the revision guard: a pause
// that lands while the reviewer runs invalidates the continuation.
func TestGoalStateChangesDuringReviewAbort(t *testing.T) {
	// The state the "user" pauses to lands while the review runs.
	paused := activeState("obj")
	paused.Status = goal.StatusPaused
	paused.Reason = "Paused by the user"
	var a *App
	var tm *session.TreeManager
	a, tm = newGoalTestApp(t, Options{
		GoalJudgeFunc: func(ctx context.Context, req kit.CompleteRequest) (kit.CompleteResponse, error) {
			a.goalRT.set(paused.Clone())
			return kit.CompleteResponse{Text: `{"verdict":"continue","reason":"go on"}`}, nil
		},
	})
	defer a.Close()

	if _, err := tm.AppendSyntheticMessage(goal.Kickoff("obj"), goal.SourceKickoff, ""); err != nil {
		t.Fatal(err)
	}
	a.goalRT.set(activeState("obj"))

	if a.goalAdmitContinuation() {
		t.Fatal("stale continuation must be dropped")
	}
	if got := countSource(t, tm, goal.SourceContinue); got != 0 {
		t.Errorf("continuation entries = %d, want 0", got)
	}
}
