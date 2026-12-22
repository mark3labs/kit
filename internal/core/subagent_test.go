package core

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"charm.land/fantasy"
)

func TestValuesContext_StripsDeadlineAndCancellation(t *testing.T) {
	// Parent with a tight deadline.
	parent, cancel := context.WithTimeout(context.Background(), 1*time.Millisecond)
	defer cancel()
	time.Sleep(5 * time.Millisecond) // Let deadline expire.

	if parent.Err() == nil {
		t.Fatal("expected parent to be expired")
	}

	vc := valuesContext{parent: parent}

	if _, ok := vc.Deadline(); ok {
		t.Error("valuesContext should report no deadline")
	}
	if vc.Done() != nil {
		t.Error("valuesContext.Done() should return nil")
	}
	if vc.Err() != nil {
		t.Errorf("valuesContext.Err() should be nil, got %v", vc.Err())
	}
}

func TestValuesContext_PreservesValues(t *testing.T) {
	type testKey struct{}
	parent := context.WithValue(context.Background(), testKey{}, "hello")

	vc := valuesContext{parent: parent}

	got, ok := vc.Value(testKey{}).(string)
	if !ok || got != "hello" {
		t.Errorf("expected value 'hello', got %q (ok=%v)", got, ok)
	}
}

func TestSpawnContext_SurvivesCancelledParent(t *testing.T) {
	// Simulate the exact scenario from the bug: the parent generation
	// context is already cancelled when the subagent tool handler runs.
	parent, cancel := context.WithCancel(context.Background())
	cancel() // Cancelled before detach.

	// This is what executeSubagent now does:
	spawnCtx := context.WithoutCancel(valuesContext{parent: parent})

	// The spawn context must be alive.
	if spawnCtx.Err() != nil {
		t.Fatalf("spawnCtx should be alive, got err: %v", spawnCtx.Err())
	}

	// Adding a timeout should produce a working context.
	tCtx, tCancel := context.WithTimeout(spawnCtx, 5*time.Second)
	defer tCancel()

	if tCtx.Err() != nil {
		t.Fatalf("timeout context should be alive, got err: %v", tCtx.Err())
	}
}

func TestSpawnContext_SurvivesDeadlineExceededParent(t *testing.T) {
	// Simulate: parent had a deadline that already expired.
	parent, pCancel := context.WithTimeout(context.Background(), 1*time.Millisecond)
	defer pCancel()
	time.Sleep(5 * time.Millisecond)

	if parent.Err() != context.DeadlineExceeded {
		t.Fatalf("expected parent deadline exceeded, got: %v", parent.Err())
	}

	spawnCtx := context.WithoutCancel(valuesContext{parent: parent})

	if spawnCtx.Err() != nil {
		t.Fatalf("spawnCtx should be alive after deadline-exceeded parent, got: %v", spawnCtx.Err())
	}
}

func TestSpawnContext_PreservesSpawnerValue(t *testing.T) {
	// Verify the subagent spawner callback survives context detachment.
	called := false
	spawner := SubagentSpawnFunc(func(ctx context.Context, req SubagentSpawnRequest) (*SubagentSpawnResult, error) {
		called = true
		return &SubagentSpawnResult{Response: "ok"}, nil
	})

	parent := WithSubagentSpawner(context.Background(), spawner)
	// Cancel the parent.
	parentCtx, cancel := context.WithCancel(parent)
	cancel()

	spawnCtx := context.WithoutCancel(valuesContext{parent: parentCtx})

	// Should be able to retrieve the spawner from the detached context.
	recovered := getSubagentSpawner(spawnCtx)
	if recovered == nil {
		t.Fatal("spawner should be recoverable from detached context")
	}

	result, err := recovered(spawnCtx, SubagentSpawnRequest{ToolCallID: "tc1", Prompt: "test task", Timeout: time.Minute})
	if err != nil {
		t.Fatalf("spawner call failed: %v", err)
	}
	if !called {
		t.Error("spawner was not called")
	}
	if result.Response != "ok" {
		t.Errorf("expected 'ok', got %q", result.Response)
	}
}

func TestSpawnContext_PropagatesCancellationWhileRunning(t *testing.T) {
	// Verify that if the parent context is alive on entry but is cancelled
	// WHILE the subagent is executing, the detached context is cancelled
	// promptly so the nested subagent doesn't block concurrency slots.
	parent, cancel := context.WithCancel(context.Background())
	defer cancel() // fallback

	stop := make(chan struct{})
	defer close(stop)

	childCtxCh := make(chan context.Context, 1)
	spawner := SubagentSpawnFunc(func(ctx context.Context, req SubagentSpawnRequest) (*SubagentSpawnResult, error) {
		childCtxCh <- ctx
		select {
		case <-ctx.Done():
		case <-stop:
		}
		return &SubagentSpawnResult{Response: "cancelled"}, ctx.Err()
	})

	ctx := WithSubagentSpawner(parent, spawner)

	errCh := make(chan error, 1)
	go func() {
		_, err := executeSubagent(ctx, fantasy.ToolCall{ID: "tc1", Input: `{"task":"test"}`})
		errCh <- err
	}()

	// Wait for the subagent tool to begin execution and extract its context.
	var childCtx context.Context
	select {
	case childCtx = <-childCtxCh:
	case <-time.After(1 * time.Second):
		t.Fatal("subagent did not start in time")
	}

	// Prove it is alive.
	if childCtx.Err() != nil {
		t.Fatalf("child context should be alive, got: %v", childCtx.Err())
	}

	// Cancel the parent context.
	cancel()

	// Prove the child context cancels promptly.
	select {
	case <-childCtx.Done():
	case <-time.After(500 * time.Millisecond):
		t.Fatal("child context did not propagate cancellation promptly")
	}

	// Prove the execute function unblocks.
	select {
	case err := <-errCh:
		_ = err
	case <-time.After(500 * time.Millisecond):
		t.Fatal("executeSubagent did not unblock after cancellation")
	}
}

func TestExecuteSubagent_ForwardsSessionID(t *testing.T) {
	// Issue #87: the optional session_id argument must reach the spawner so
	// the parent Kit can resume the existing subagent session.
	var captured SubagentSpawnRequest
	spawner := SubagentSpawnFunc(func(ctx context.Context, req SubagentSpawnRequest) (*SubagentSpawnResult, error) {
		captured = req
		return &SubagentSpawnResult{Response: "ok", SessionID: req.SessionID}, nil
	})

	ctx := WithSubagentSpawner(context.Background(), spawner)
	resp, err := executeSubagent(ctx, fantasy.ToolCall{
		ID:    "tc1",
		Input: `{"task":"follow-up question","session_id":"sess-123"}`,
	})
	if err != nil {
		t.Fatalf("executeSubagent: %v", err)
	}
	if resp.IsError {
		t.Fatalf("unexpected error response: %s", resp.Content)
	}
	if captured.SessionID != "sess-123" {
		t.Errorf("spawner SessionID = %q, want %q", captured.SessionID, "sess-123")
	}
	if captured.Prompt != "follow-up question" {
		t.Errorf("spawner Prompt = %q, want %q", captured.Prompt, "follow-up question")
	}
}

func TestExecuteSubagent_ReturnsSessionIDInTextAndMetadata(t *testing.T) {
	for _, sessionID := range []string{"sess-123", ""} {
		t.Run("session="+sessionID, func(t *testing.T) {
			ctx := WithSubagentSpawner(context.Background(), func(context.Context, SubagentSpawnRequest) (*SubagentSpawnResult, error) {
				return &SubagentSpawnResult{
					Response:  strings.Repeat("x", 13000),
					SessionID: sessionID,
				}, nil
			})
			resp, err := executeSubagent(ctx, fantasy.ToolCall{ID: "tc1", Input: `{"task":"test"}`})
			if err != nil {
				t.Fatalf("executeSubagent: %v", err)
			}
			if resp.IsError {
				t.Fatalf("unexpected error response: %s", resp.Content)
			}
			if sessionID == "" {
				if strings.Contains(resp.Content, "subagent_session_id:") || resp.Metadata != "" {
					t.Fatal("response must not advertise an absent session ID")
				}
				return
			}
			if !strings.Contains(resp.Content, "\nsubagent_session_id: "+sessionID+"\n\nResult:") {
				t.Fatal("model-visible response must include the session ID before the truncated result")
			}
			var metadata map[string]string
			if err := json.Unmarshal([]byte(resp.Metadata), &metadata); err != nil {
				t.Fatalf("decode metadata: %v", err)
			}
			if metadata["subagent_session_id"] != sessionID {
				t.Errorf("metadata session ID = %q, want %q", metadata["subagent_session_id"], sessionID)
			}
		})
	}
}

func TestSubagentToolDescription_MentionsResume(t *testing.T) {
	tool := NewSubagentTool()
	info := tool.Info()
	if !strings.Contains(info.Description, "session_id") {
		t.Error("tool description should document the session_id resume workflow")
	}
	if _, ok := info.Parameters["session_id"]; !ok {
		t.Error("tool parameters should include session_id")
	}
}

// TestExecuteSubagent_ForwardsThinkingLevel checks that the optional
// thinking_level argument reaches the spawner, and that a foreground call
// and a background job give the spawner the same request (issue #290).
func TestExecuteSubagent_ForwardsThinkingLevel(t *testing.T) {
	const input = `"task":"check","model":"prov/model","thinking_level":"high"`
	spawn := func(captured *SubagentSpawnRequest) SubagentSpawnFunc {
		return func(_ context.Context, req SubagentSpawnRequest) (*SubagentSpawnResult, error) {
			*captured = req
			return &SubagentSpawnResult{Response: "ok", Model: req.Model, ThinkingLevel: req.ThinkingLevel}, nil
		}
	}

	var foreground SubagentSpawnRequest
	ctx := WithSubagentSpawner(context.Background(), spawn(&foreground))
	resp := runJobTool(t, ctx, NewSubagentTool(), "{"+input+"}")
	if resp.IsError {
		t.Fatalf("foreground: %s", resp.Content)
	}
	if foreground.ThinkingLevel != "high" {
		t.Errorf("foreground ThinkingLevel = %q, want high", foreground.ThinkingLevel)
	}

	var background SubagentSpawnRequest
	s := testJobService(t)
	ctx = WithSubagentSpawner(WithJobService(context.Background(), s), spawn(&background))
	job := startedJob(t, runJobTool(t, ctx, NewSubagentTool(), "{"+input+`,"background":true}`))
	done := waitJob(t, s, job.ID)
	if background != foreground {
		t.Errorf("background request = %+v, want the foreground request %+v", background, foreground)
	}
	if !strings.Contains(done.Output, "\nmodel: prov/model\nthinking_level: high\n") {
		t.Errorf("background output does not report the resolved settings:\n%s", done.Output)
	}
	if !strings.Contains(resp.Content, "\nmodel: prov/model\nthinking_level: high\n") {
		t.Errorf("foreground output does not report the resolved settings:\n%s", resp.Content)
	}

	// Without the argument the spawner inherits the parent's level.
	var inherited SubagentSpawnRequest
	ctx = WithSubagentSpawner(context.Background(), spawn(&inherited))
	if resp := runJobTool(t, ctx, NewSubagentTool(), `{"task":"check"}`); resp.IsError {
		t.Fatalf("inherited: %s", resp.Content)
	}
	if inherited.ThinkingLevel != "" {
		t.Errorf("ThinkingLevel = %q, want empty for an inherited level", inherited.ThinkingLevel)
	}
}

// TestExecuteSubagent_ReportsResolvedSettings checks that the result tells
// the calling model which model and thinking level the subagent used, and
// that it says when the subagent replaced an inherited level.
func TestExecuteSubagent_ReportsResolvedSettings(t *testing.T) {
	run := func(t *testing.T, result *SubagentSpawnResult, spawnErr error) fantasy.ToolResponse {
		t.Helper()
		ctx := WithSubagentSpawner(context.Background(), func(context.Context, SubagentSpawnRequest) (*SubagentSpawnResult, error) {
			return result, spawnErr
		})
		return runJobTool(t, ctx, NewSubagentTool(), `{"task":"check"}`)
	}

	t.Run("replaced level", func(t *testing.T) {
		resp := run(t, &SubagentSpawnResult{
			Response: "ok", SessionID: "sess-1", Model: "prov/model",
			ThinkingLevel: "off", UnsupportedThinkingLevel: "medium",
		}, nil)
		want := "\nmodel: prov/model\nthinking_level: off (the model does not support the inherited level \"medium\")\nsubagent_session_id: sess-1\n\nResult:\nok"
		if resp.IsError || !strings.Contains(resp.Content, want) {
			t.Errorf("response = %+v, want it to contain %q", resp, want)
		}
	})

	t.Run("failed run", func(t *testing.T) {
		resp := run(t, &SubagentSpawnResult{Model: "prov/model", ThinkingLevel: "low"}, errors.New("boom"))
		want := "Subagent failed after 0s.\nmodel: prov/model\nthinking_level: low\n\nError: boom"
		if !resp.IsError || resp.Content != want {
			t.Errorf("response = %+v, want %q", resp, want)
		}
	})

	t.Run("unknown settings", func(t *testing.T) {
		resp := run(t, &SubagentSpawnResult{Response: "ok"}, nil)
		if resp.IsError || strings.Contains(resp.Content, "model:") || strings.Contains(resp.Content, "thinking_level:") {
			t.Errorf("response must not report settings that the spawner did not give: %+v", resp)
		}
	})
}

func TestSubagentTool_HasThinkingLevelParam(t *testing.T) {
	info := NewSubagentTool().Info()
	if _, ok := info.Parameters["thinking_level"]; !ok {
		t.Error("tool parameters should include thinking_level")
	}
	if slices.Contains(info.Required, "thinking_level") {
		t.Error("thinking_level must be optional")
	}
}
