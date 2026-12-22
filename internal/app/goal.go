package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/kit/internal/goal"
	"github.com/mark3labs/kit/internal/message"
	"github.com/mark3labs/kit/internal/session"
	kit "github.com/mark3labs/kit/pkg/kit"
)

// errNoVerdict marks a reviewer answer that could not be parsed into a
// usable verdict.
var errNoVerdict = errors.New("the goal reviewer gave no usable verdict")

// goalRuntime holds one session's goal state and the guards of its
// continuation loop. It is created with the App and rebound whenever the
// session changes, because a goal belongs to its session: children and forks
// start without one.
//
// The runtime is safe for concurrent use. State transitions use the same
// revision check the loop uses after a review, so a pause, resume, or clear
// that lands while the reviewer runs invalidates the stale continuation.
type goalRuntime struct {
	store *goal.Store

	mu    sync.Mutex
	state *goal.State

	// waitSince is when the last agent batch finished, or the zero value
	// when the goal has not been observed waiting yet. The wait limit runs
	// from this moment.
	waitSince time.Time
	// waitTimer fires when the wait limit expires while background work
	// still runs. It is stopped on every state change and batch start.
	waitTimer *time.Timer
}

// initGoalRuntime binds the goal runtime to the session tree at
// a.opts.TreeSession and loads its stored goal. A goal an earlier process
// left active comes back paused: nothing in this process drives it, so it
// must not show as running.
func (a *App) initGoalRuntime() {
	a.goalMu.Lock()
	rt := a.goalRT
	a.goalMu.Unlock()
	if rt == nil {
		return
	}
	tm := a.opts.TreeSession
	if tm == nil {
		rt.rebind(goal.OpenStore(""))
		return
	}
	rt.rebind(goal.OpenStore(tm.GetFilePath()))
	if st := rt.Get(); st != nil && st.Status == goal.StatusActive && st.Boot != goal.Boot() {
		rt.settle(st, goal.StatusPaused, "The server restarted while the goal was active")
	}
}

// rebind swaps the store and drops wait tracking for the new session.
func (rt *goalRuntime) rebind(store *goal.Store) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.waitTimer != nil {
		rt.waitTimer.Stop()
		rt.waitTimer = nil
	}
	rt.waitSince = time.Time{}
	rt.store = store
	rt.state = store.Get()
}

// Get returns a copy of the current goal state, or nil.
func (rt *goalRuntime) Get() *goal.State {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.state.Clone()
}

// set stores state (nil clears it). User commands write through set: the
// user's command wins over the loop.
func (rt *goalRuntime) set(state *goal.State) {
	rt.storeState(state)
}

// setCAS stores next only while expected is still the current revision, and
// reports whether the write happened. The loop uses it so a pause, resume, or
// clear that lands while the reviewer runs invalidates the stale continuation.
func (rt *goalRuntime) setCAS(expected, next *goal.State) bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !goal.SameRevision(rt.state, expected) {
		return false
	}
	rt.state = next.Clone()
	rt.stopWaitTimerLocked()
	rt.waitSince = time.Time{}
	rt.saveLocked(next)
	return true
}

func (rt *goalRuntime) storeState(state *goal.State) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.state = state.Clone()
	rt.stopWaitTimerLocked()
	rt.waitSince = time.Time{}
	rt.saveLocked(state)
}

// saveLocked persists state; callers must hold rt.mu. The save must complete
// in the same order as the in-memory change it follows: otherwise an older
// save (a loop continuation, say) can land after a newer one (a user clear)
// and write the stale state back to the sidecar, so a cleared goal would
// load again on the next start.
func (rt *goalRuntime) saveLocked(state *goal.State) {
	if rt.store == nil {
		return
	}
	if err := rt.store.Set(state); err != nil {
		log.Printf("WARN goal state save failed: %v", err)
	}
}

// settle applies a terminal or paused status to expected, but only while
// expected is still the current revision. It reports whether the write
// happened.
func (rt *goalRuntime) settle(expected *goal.State, status goal.Status, reason string) bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	cur := rt.state
	if !goal.SameRevision(cur, expected) {
		return false
	}
	next := cur.Clone()
	next.Status = status
	next.Reason = reason
	next.UpdatedAt = goal.BumpUpdatedAt(cur.UpdatedAt, time.Now())
	rt.state = next
	rt.stopWaitTimerLocked()
	rt.waitSince = time.Time{}
	rt.saveLocked(next)
	return true
}

// publish notifies the UI of a state change. Notice, when non-empty, is a
// one-line transcript notice (the kickoff shows "Goal: <objective>").
func (a *App) publishGoal(state *goal.State, notice string) {
	a.sendEvent(GoalUpdatedEvent{State: state.Clone(), Notice: notice})
}

// goalPauseActive pauses the session's active goal, if any. User commands
// and loop transitions write through settle; this is the narrow path used by
// cancellation and failure handling, where the caller only knows the reason.
func (a *App) goalPauseActive(reason string) {
	rt := a.goalRuntimeOrNil()
	if rt == nil {
		return
	}
	rt.mu.Lock()
	st := rt.state.Clone()
	rt.mu.Unlock()
	if st == nil || st.Status != goal.StatusActive {
		return
	}
	if rt.settle(st, goal.StatusPaused, reason) {
		a.publishGoal(rt.Get(), "")
	}
}

// goalRuntimeOrNil returns the goal runtime, or nil when goals are off.
func (a *App) goalRuntimeOrNil() *goalRuntime {
	a.goalMu.Lock()
	defer a.goalMu.Unlock()
	if a.opts.Kit == nil {
		return nil
	}
	return a.goalRT
}

// GoalState returns a copy of the active session's goal state, or nil when
// the session has no goal. Satisfies ui.AppController.
func (a *App) GoalState() *goal.State {
	rt := a.goalRuntimeOrNil()
	if rt == nil {
		return nil
	}
	return rt.Get()
}

// GoalCommandResult is what RunGoalCommand reports to its caller: the new
// goal state (nil when the goal was cleared) and the transcript notice to
// print. The command runs on the UI goroutine, so it returns its result
// instead of sending a GoalUpdatedEvent: prog.Send from inside Update would
// deadlock the event loop. Background loop transitions do send the event.
type GoalCommandResult struct {
	State  *goal.State
	Notice string
}

// RunGoalCommand runs /goal argument text: an objective, or the control word
// pause, resume, or clear. Empty text reports the current goal and the usage
// line. The returned error is user-facing.
func (a *App) RunGoalCommand(args string) (GoalCommandResult, error) {
	rt := a.goalRuntimeOrNil()
	if rt == nil {
		return GoalCommandResult{}, errors.New("goals are not available in this session")
	}
	text := goal.Unquote(strings.TrimSpace(args))
	cur := rt.Get()

	switch {
	case text == "":
		// The UI answers a bare /goal itself (goal sheet or usage line); this
		// branch only guards direct API callers.
		return GoalCommandResult{}, errors.New("no objective provided")

	case strings.EqualFold(text, "pause"):
		if cur == nil || cur.Status != goal.StatusActive {
			return GoalCommandResult{}, errors.New("no active goal to pause")
		}
		// The user's command wins over the loop, so it writes without the
		// loop's revision guard.
		paused := cur.Clone()
		paused.Status = goal.StatusPaused
		paused.Reason = "Paused by the user"
		paused.UpdatedAt = goal.BumpUpdatedAt(cur.UpdatedAt, time.Now())
		rt.set(paused)
		return GoalCommandResult{State: paused}, nil

	case strings.EqualFold(text, "resume"):
		if cur == nil || cur.Status != goal.StatusPaused {
			return GoalCommandResult{}, errors.New("no paused goal to resume")
		}
		resumed := &goal.State{
			ID:        cur.ID,
			Objective: cur.Objective,
			Status:    goal.StatusActive,
			// The resume continuation is the first round of the new budget.
			Rounds:    1,
			MaxRounds: cur.MaxRounds,
			Boot:      goal.Boot(),
			UpdatedAt: goal.BumpUpdatedAt(cur.UpdatedAt, time.Now()),
		}
		if err := a.goalAppend(goal.Continuation(resumed.Objective, "The user resumed the goal."), goal.SourceContinue, ""); err != nil {
			return GoalCommandResult{}, err
		}
		rt.set(resumed)
		a.scheduleGoalContinue()
		return GoalCommandResult{State: resumed}, nil

	case strings.EqualFold(text, "clear"):
		if cur == nil {
			return GoalCommandResult{}, errors.New("no goal is set")
		}
		rt.set(nil)
		return GoalCommandResult{}, nil
	}

	if len([]rune(text)) > goal.MaxObjective {
		return GoalCommandResult{}, fmt.Errorf("a goal objective is limited to %d characters (got %d)", goal.MaxObjective, len([]rune(text)))
	}
	created := &goal.State{
		ID:        goal.NewID(),
		Objective: text,
		Status:    goal.StatusActive,
		Rounds:    0,
		MaxRounds: goal.MaxRounds,
		Boot:      goal.Boot(),
		UpdatedAt: time.Now(),
	}
	notice := "Goal: " + goal.Truncate(text, 120)
	if err := a.goalAppend(goal.Kickoff(text), goal.SourceKickoff, notice); err != nil {
		return GoalCommandResult{}, err
	}
	rt.set(created)
	// Titles come from the first user message, and a notice kickoff is not
	// one, so name the session here when it is still unnamed.
	if tm := a.opts.TreeSession; tm != nil && tm.GetSessionName() == "" {
		if err := a.SetSessionName(goal.Truncate(text, 60)); err != nil {
			log.Printf("WARN goal session naming failed: %v", err)
		}
	}
	a.scheduleGoalContinue()
	return GoalCommandResult{State: created, Notice: notice}, nil
}

// goalAppend adds a goal-injected user message to the session tree.
func (a *App) goalAppend(text, source, description string) error {
	tm := a.opts.TreeSession
	if tm == nil {
		return errors.New("goals need a session")
	}
	if _, err := tm.AppendSyntheticMessage(text, source, description); err != nil {
		return fmt.Errorf("append goal message: %w", err)
	}
	return nil
}

// scheduleGoalContinue admits a goal turn: the kickoff or continuation
// message is already in the session tree, so the run continues from the
// current context instead of adding another user message.
func (a *App) scheduleGoalContinue() {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	item := queueItem{GoalContinue: true}
	if a.busy {
		a.queue = append(a.queue, item)
		a.mu.Unlock()
		return
	}
	a.setBusyLocked(true)
	a.wg.Add(1)
	a.mu.Unlock()
	go a.drainQueue(item)
}

// --------------------------------------------------------------------------
// The continuation loop
// --------------------------------------------------------------------------

// goalAdmitContinuation is the idle hook: it runs when the queue is empty
// and the agent is about to go idle. An active goal may admit a continuation
// to keep this execution working. It returns true when a continuation was
// appended to the session tree and the caller should queue a goal turn.
//
// The review is a one-shot, tool-less completion on the session's model. It
// runs while the app is still busy, so user input arriving meanwhile queues
// behind it and the revision guard below catches any state change.
func (a *App) goalAdmitContinuation() bool {
	rt := a.goalRuntimeOrNil()
	if rt == nil || a.closed || a.rootCtx.Err() != nil {
		return false
	}
	st := rt.Get()
	if st == nil || st.Status != goal.StatusActive {
		return false
	}
	if st.Boot != goal.Boot() {
		if rt.settle(st, goal.StatusPaused, "The server restarted while the goal was active") {
			a.publishGoal(rt.Get(), "")
		}
		return false
	}

	// Background work wakes the app when it finishes, so the goal waits for
	// it instead of reviewing a half-done round.
	running := a.runningGoalJobs()
	if running.blocking {
		rt.armWait(a)
		return false
	}

	// A round limit is a backstop for loops that stall detection misses.
	if st.Rounds >= st.MaxRounds {
		if rt.settle(st, goal.StatusPaused, fmt.Sprintf("Reached the limit of %d rounds", st.MaxRounds)) {
			a.publishGoal(rt.Get(), "")
		}
		return false
	}

	round := a.scanGoalRound()
	if !round.found {
		// The kickoff was reverted or undone: this branch has no round to
		// continue, so the goal is stale.
		rt.set(nil)
		a.publishGoal(nil, "")
		return false
	}

	verdict, err := a.reviewGoal(rt, st, round, running.shells)
	if err != nil {
		// The chain holds a cancelledReviewError value, so the As target is
		// the value type, not a pointer to it.
		var cancelled cancelledReviewError
		switch {
		case errors.As(err, &cancelled):
			// ESC during the review is a user stop; shutdown leaves the goal
			// active and the boot check pauses it on the next start.
			if a.rootCtx.Err() == nil {
				rt.settle(st, goal.StatusPaused, "Stopped by the user")
				a.publishGoal(rt.Get(), "")
			}
		case errors.Is(err, errNoVerdict):
			rt.settle(st, goal.StatusPaused, "The goal reviewer gave no usable verdict")
			a.publishGoal(rt.Get(), "")
		case errors.Is(err, errReviewerOverflow):
			rt.settle(st, goal.StatusPaused, "The goal reviewer's request is too large for the model")
			a.publishGoal(rt.Get(), "")
		default:
			rt.settle(st, goal.StatusPaused, fmt.Sprintf("The goal stopped after an error: %v", err))
			a.publishGoal(rt.Get(), "")
		}
		return false
	}

	// A pause, resume, or clear can land while the review ran. The revision
	// guard drops the stale continuation.
	cur := rt.Get()
	if !goal.SameRevision(cur, st) {
		return false
	}

	switch verdict.Verdict {
	case goal.VerdictDone:
		if rt.settle(st, goal.StatusComplete, verdict.Reason) {
			a.publishGoal(rt.Get(), "")
		}
		return false

	case goal.VerdictWait:
		// The goal needs the result of a running shell. Only shells were
		// offered to the reviewer, so something is running; wait for it.
		rt.armWait(a)
		return false

	case goal.VerdictBlocked, goal.VerdictPaused:
		if rt.settle(st, goal.StatusPaused, verdict.Reason) {
			a.publishGoal(rt.Get(), "")
		}
		return false

	case goal.VerdictContinue:
		// User input that arrived during the review takes precedence: its
		// batch runs first, and the next review includes it. Admitting a
		// continuation now would run a model turn the review did not judge.
		// The executeBatch guard covers the race where input arrives after
		// this check.
		a.mu.Lock()
		inputQueued := len(a.queue) > 0
		a.mu.Unlock()
		if inputQueued {
			return false
		}
		stalled := goal.SameReason(st.Reason, verdict.Reason) || !round.progress
		stalls := 0
		if stalled {
			stalls = st.Stalls + 1
		}
		if stalls >= goal.MaxStalls {
			if rt.settle(st, goal.StatusPaused, fmt.Sprintf("Not making progress: %s", verdict.Reason)) {
				a.publishGoal(rt.Get(), "")
			}
			return false
		}
		next := st.Clone()
		next.Rounds = st.Rounds + 1
		next.Stalls = stalls
		next.Reason = verdict.Reason
		next.UpdatedAt = goal.BumpUpdatedAt(st.UpdatedAt, time.Now())

		// Commit the new revision before writing the message, so a state
		// change that lands during the review drops the stale continuation
		// before anything reaches the transcript.
		if !rt.setCAS(st, next) {
			return false
		}
		feedback := []string{verdict.Reason}
		if verdict.NextStep != "" {
			feedback = append(feedback, "Next step: "+verdict.NextStep)
		}
		if err := a.goalAppend(goal.Continuation(next.Objective, feedback...), goal.SourceContinue, ""); err != nil {
			log.Printf("WARN goal continuation append failed: %v", err)
			if rt.settle(next, goal.StatusPaused, fmt.Sprintf("The goal continuation could not be written: %v", err)) {
				a.publishGoal(rt.Get(), "")
			}
			return false
		}
		a.publishGoal(next, "")
		return true

	default:
		// ParseVerdict only returns known verdicts; stay defensive.
		rt.settle(st, goal.StatusPaused, "The goal reviewer gave no usable verdict")
		a.publishGoal(rt.Get(), "")
		return false
	}
}

// cancelledReviewError marks a review cut short by the user.
type cancelledReviewError struct{ error }

// errReviewerOverflow marks a review whose request stayed too large for the
// model even after a compaction.
var errReviewerOverflow = errors.New("goal reviewer request too large")

// reviewGoal runs the reviewer for one round, retrying once after a
// compaction when the request overflows the context.
func (a *App) reviewGoal(rt *goalRuntime, st *goal.State, round goalRound, shells []string) (goal.Verdict, error) {
	judgeCtx, cancel := context.WithCancel(a.rootCtx)
	defer cancel()
	// Let the user's cancel reach the review: CancelCurrentStep replaces the
	// step context with this one for the duration of the review.
	a.mu.Lock()
	prevCancel := a.cancelStep
	a.cancelStep = cancel
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.cancelStep = prevCancel
		a.mu.Unlock()
	}()

	background := goal.NoBackgroundShells
	if len(shells) > 0 {
		background = goal.BackgroundShells(shells)
	}
	req := kit.CompleteRequest{
		// An empty Model reuses the session's active model, as the reviewer
		// of a goal does.
		Messages: a.goalJudgeMessages(),
		Prompt: goal.JudgePrompt(goal.JudgeInput{
			Objective:    st.Objective,
			Background:   background,
			UserMessages: round.users,
			Shells:       shells,
		}),
	}

	attempt := func() (goal.Verdict, error) {
		complete := a.opts.GoalJudgeFunc
		if complete == nil {
			complete = a.opts.Kit.ExecuteCompletion
		}
		resp, err := complete(judgeCtx, req)
		if err != nil {
			if judgeCtx.Err() != nil {
				return goal.Verdict{}, cancelledReviewError{err}
			}
			return goal.Verdict{}, kit.ClassifyProviderError(err)
		}
		verdict, ok := goal.ParseVerdict(resp.Text)
		if !ok {
			return goal.Verdict{}, errNoVerdict
		}
		// "wait" is only offered while a shell runs; without one, nothing
		// would wake the session to judge again.
		if verdict.Verdict == goal.VerdictWait && len(shells) == 0 {
			return goal.Verdict{}, errNoVerdict
		}
		// "paused" is only offered when the user spoke this round.
		if verdict.Verdict == goal.VerdictPaused && len(round.users) == 0 {
			return goal.Verdict{}, errNoVerdict
		}
		return verdict, nil
	}

	verdict, err := attempt()
	if err == nil {
		return verdict, nil
	}
	if !errors.Is(err, kit.ErrContextOverflow) {
		return goal.Verdict{}, err
	}

	// One compaction per round when the reviewer's request is too large; a
	// second overflow pauses instead.
	compact := a.opts.GoalCompactFunc
	if compact == nil {
		compact = func(ctx context.Context) error {
			_, cerr := a.opts.Kit.Compact(ctx, nil, "")
			return cerr
		}
	}
	if cerr := compact(judgeCtx); cerr != nil {
		if judgeCtx.Err() != nil {
			return goal.Verdict{}, cancelledReviewError{cerr}
		}
		return goal.Verdict{}, fmt.Errorf("compact for goal reviewer: %w", cerr)
	}
	// Rebuild the request against the compacted conversation.
	req.Messages = a.goalJudgeMessages()
	verdict, err = attempt()
	if err != nil {
		if errors.Is(err, kit.ErrContextOverflow) {
			return goal.Verdict{}, errReviewerOverflow
		}
		return goal.Verdict{}, err
	}
	return verdict, nil
}

// goalRound is what one goal round looks like in the session history.
type goalRound struct {
	// found reports that a kickoff or continuation marker exists on the
	// branch. Without one the goal has no round to continue.
	found bool
	// progress reports work done since the marker: a tool call, a tool
	// result, or a compaction that hid earlier tool calls.
	progress bool
	// users holds this round's user-typed messages, oldest first, within a
	// shared character budget.
	users []string
}

// scanGoalRound walks the session history from the leaf back to the last
// kickoff or continuation marker. Goal entries are part of the stored
// history, not just the active context: a compaction hides older messages
// from the context and re-roots the branch, so the walk follows compaction
// entries back into the pre-compaction history, the way the stored message
// log does.
func (a *App) scanGoalRound() goalRound {
	tm := a.opts.TreeSession
	if tm == nil {
		return goalRound{}
	}
	var users []string
	progress := false
	seenCompactions := map[string]bool{}
	// current is "" for the live branch; a compaction jump switches it to
	// the leaf that was active before the compaction.
	current := ""
	for {
		branch := tm.GetBranch(current)
		jumpedTo := ""
		for _, entry := range slices.Backward(branch) {
			switch e := entry.(type) {
			case *session.CompactionEntry:
				// A completed compaction hides earlier tool calls from the
				// active context and counts as progress.
				progress = true
				if e.PreCompactionLeafID != "" && !seenCompactions[e.ID] {
					seenCompactions[e.ID] = true
					jumpedTo = e.PreCompactionLeafID
				}
			case *session.MessageEntry:
				if e.Source == goal.SourceKickoff || e.Source == goal.SourceContinue {
					return goalRound{found: true, progress: progress, users: goal.Excerpts(users, 2000)}
				}
				if strings.HasPrefix(e.Source, "goal-") {
					// A synthetic reminder: not user speech. Keep scanning
					// past it for the round marker.
					continue
				}
				msg, err := e.ToMessage()
				if err != nil {
					continue
				}
				switch msg.Role {
				case message.RoleUser:
					if text := strings.TrimSpace(msg.Content()); text != "" {
						users = append([]string{text}, users...)
					}
				case message.RoleAssistant:
					if len(msg.ToolCalls()) > 0 {
						progress = true
					}
				case message.RoleTool:
					if len(msg.ToolResults()) > 0 {
						progress = true
					}
				}
			}
		}
		if jumpedTo == "" {
			return goalRound{}
		}
		current = jumpedTo
	}
}

// goalJobSnapshot is what the idle hook needs to know about background work.
type goalJobSnapshot struct {
	// blocking reports work whose completion wakes the session (subagents
	// and other non-shell kinds), so the review must wait for it.
	blocking bool
	// shells lists the running background shell job IDs, offered to the
	// reviewer as things it may wait for.
	shells []string
}

// runningGoalJobs snapshots the session's running background jobs.
func (a *App) runningGoalJobs() goalJobSnapshot {
	var snap goalJobSnapshot
	for _, job := range a.Jobs() {
		if job.Status != kit.JobRunning {
			continue
		}
		if job.Kind == "shell" {
			snap.shells = append(snap.shells, fmt.Sprintf("background shell job %s", job.ID))
			continue
		}
		// A subagent or other retained work reports to this session when it
		// finishes, and that notice wakes the goal hook again.
		snap.blocking = true
	}
	return snap
}

// armWait starts the wait-limit watch when the goal is idle with background
// work still running. When the limit has already passed it pauses at once.
// Anything that runs restarts the clock (goalClearWait on batch start), so
// the limit measures the quiet after the last observation, not the whole
// wait.
func (rt *goalRuntime) armWait(a *App) {
	pause := func() {
		rt.mu.Lock()
		st := rt.state.Clone()
		rt.mu.Unlock()
		if st == nil || st.Status != goal.StatusActive {
			return
		}
		// Only pause while the work it waits for is still running.
		if !a.runningGoalJobs().anyRunning() {
			return
		}
		reason := fmt.Sprintf("Nothing ran for %d minutes while the goal waited on background work", int(goal.WaitLimit.Minutes()))
		if rt.settle(st, goal.StatusPaused, reason) {
			a.publishGoal(rt.Get(), "")
		}
	}

	rt.mu.Lock()
	if rt.state == nil || rt.state.Status != goal.StatusActive {
		rt.mu.Unlock()
		return
	}
	if rt.waitSince.IsZero() {
		rt.waitSince = time.Now()
	}
	remaining := time.Until(rt.waitSince.Add(goal.WaitLimit))
	if rt.waitTimer != nil {
		rt.waitTimer.Stop()
		rt.waitTimer = nil
	}
	if remaining <= 0 {
		rt.mu.Unlock()
		pause()
		return
	}
	rt.waitTimer = time.AfterFunc(remaining, func() {
		rt.mu.Lock()
		rt.waitTimer = nil
		rt.mu.Unlock()
		pause()
	})
	rt.mu.Unlock()
}

// anyRunning reports whether any job is running.
func (s goalJobSnapshot) anyRunning() bool {
	return s.blocking || len(s.shells) > 0
}

// stopWaitTimerLocked cancels the wait timer. Callers must hold rt.mu.
func (rt *goalRuntime) stopWaitTimerLocked() {
	if rt.waitTimer != nil {
		rt.waitTimer.Stop()
		rt.waitTimer = nil
	}
}

// goalClearWait resets wait tracking when a batch starts to run: anything
// that runs restarts the wait-limit clock.
func (a *App) goalClearWait() {
	rt := a.goalRuntimeOrNil()
	if rt == nil {
		return
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.waitSince = time.Time{}
	rt.stopWaitTimerLocked()
}

// goalJudgeMessages flattens the session's current context for the reviewer:
// text plus tool calls and results as text summaries, because the reviewer
// only trusts evidence it can see. The compacted context is used, so the
// reviewer sees what the model sees.
func (a *App) goalJudgeMessages() []kit.ExtensionSessionMessage {
	tm := a.opts.TreeSession
	if tm == nil {
		return nil
	}
	msgs, _, _ := tm.BuildContext()
	var out []kit.ExtensionSessionMessage
	for _, fm := range msgs {
		msg := message.FromLLMMessage(fm)
		if msg.Role == message.RoleSystem {
			continue
		}
		text := flattenMessageForJudge(&msg)
		if strings.TrimSpace(text) == "" {
			continue
		}
		out = append(out, kit.ExtensionSessionMessage{
			ID:      msg.ID,
			Role:    string(msg.Role),
			Content: text,
		})
	}
	return out
}

// flattenMessageForJudge serializes one message for the reviewer: its text,
// then tool calls and tool results as labeled blocks.
func flattenMessageForJudge(msg *message.Message) string {
	var sb strings.Builder
	if text := msg.Content(); strings.TrimSpace(text) != "" {
		sb.WriteString(text)
	}
	for _, tc := range msg.ToolCalls() {
		if sb.Len() > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString("[tool call] ")
		sb.WriteString(tc.Name)
		if strings.TrimSpace(tc.Input) != "" {
			sb.WriteString(" ")
			sb.WriteString(tc.Input)
		}
	}
	for _, tr := range msg.ToolResults() {
		if sb.Len() > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString("[tool result] ")
		if tr.Name != "" {
			sb.WriteString(tr.Name)
			sb.WriteString(" ")
		}
		sb.WriteString(tr.Content)
		if tr.IsError {
			sb.WriteString(" (error)")
		}
	}
	return sb.String()
}

// --------------------------------------------------------------------------
// Durable reminders
// --------------------------------------------------------------------------

// goalMaybeRemind injects the durable objective reminder before a batch runs
// when the active context lost it: compaction can drop the kickoff and the
// continuations, and the model must not lose sight of the goal mid-session.
// The reminder is persisted like the other goal messages, so later steps and
// turns see the same prefix, and the marker check keeps exactly one copy in
// the context at a time.
func (a *App) goalMaybeRemind() {
	rt := a.goalRuntimeOrNil()
	if rt == nil {
		return
	}
	st := rt.Get()
	if st == nil || st.Status != goal.StatusActive || st.Boot != goal.Boot() {
		return
	}
	tm := a.opts.TreeSession
	if tm == nil {
		return
	}
	if !a.scanGoalRound().found {
		return
	}
	// The marker check reads the compacted context: entries before the last
	// compaction are no longer what the model sees, and kept entries are not
	// on the current branch, so the context's own entry IDs are scanned.
	marker := goal.ObjectiveBlock(st.Objective)
	for _, id := range tm.GetContextEntryIDs() {
		if id == "" {
			continue
		}
		me, ok := tm.GetEntry(id).(*session.MessageEntry)
		if !ok || me.Role != string(message.RoleUser) {
			continue
		}
		if strings.Contains(me.Text(), marker) {
			return
		}
	}
	if _, err := tm.AppendSyntheticMessage(goal.Reminder(st.Objective), goal.SourceReminder, ""); err != nil {
		log.Printf("WARN goal reminder append failed: %v", err)
	}
}
