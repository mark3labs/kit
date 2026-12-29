package acpserver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"charm.land/fantasy"
	acp "github.com/coder/acp-go-sdk"
)

func TestSteering(t *testing.T) {
	for _, mode := range []string{"consumed", "completed", "cancelled", "full"} {
		t.Run(mode, func(t *testing.T) {
			var script []scriptStep
			if mode == "consumed" {
				script = []scriptStep{{tool: "update_plan", input: `{"plan":[]}`}}
			}
			h := newHarness(t, script, acp.ClientCapabilities{})
			sid := h.newSession(t)
			other := h.newSession(t)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			initialized, err := h.conn.Initialize(ctx, acp.InitializeRequest{ProtocolVersion: 1})
			if err != nil || len(initialized.AgentCapabilities.Meta[steerMethod]) == 0 {
				t.Fatalf("capability: %v %v", initialized, err)
			}
			steer := func(id acp.SessionId) (steerReceipt, error) {
				raw, err := h.conn.CallExtension(ctx, steerMethod, acp.PromptRequest{SessionId: id, Prompt: []acp.ContentBlock{
					acp.TextBlock("correction-321"),
					acp.ImageBlock("aGk=", "image/png"),
				}})
				var receipt steerReceipt
				if err == nil {
					err = json.Unmarshal(raw, &receipt)
				}
				return receipt, err
			}
			assertCode := func(id acp.SessionId, code int) {
				t.Helper()
				_, err := steer(id)
				var re *acp.RequestError
				if !errors.As(err, &re) || re.Code != code {
					t.Fatalf("error for %s: %v, want %d", id, err, code)
				}
			}
			assertCode("unknown", -32002)
			assertCode(sid, -32003)
			entered := make(chan struct{})
			release := make(chan struct{})
			calls := make(chan fantasy.Call, 10)
			h.model.beforeStream = func(ctx context.Context, i int, call fantasy.Call) {
				calls <- call
				if i == 0 {
					close(entered)
					select {
					case <-release:
					case <-ctx.Done():
					}
				}
			}
			type outcome struct {
				resp acp.PromptResponse
				err  error
			}
			done := make(chan outcome, 1)
			go func() {
				r, e := h.conn.Prompt(ctx, acp.PromptRequest{SessionId: sid, Prompt: []acp.ContentBlock{acp.TextBlock("start")}})
				done <- outcome{r, e}
			}()
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			receipt, err := steer(sid)
			if err != nil || !receipt.Accepted || receipt.SteeringID == "" {
				t.Fatalf("steer: %+v %v", receipt, err)
			}
			// The independent acknowledgement arrives while the prompt is blocked.
			select {
			case r := <-done:
				t.Fatalf("prompt ended early: %+v", r)
			default:
			}
			if mode == "full" {
				for range 15 {
					if _, err := steer(sid); err != nil {
						t.Fatal(err)
					}
				}
				assertCode(sid, -32005)
			}
			assertCode(other, -32003)
			// A concurrent session must not see the correction.
			if _, err := h.conn.Prompt(ctx, acp.PromptRequest{SessionId: other, Prompt: []acp.ContentBlock{acp.TextBlock("other")}}); err != nil {
				t.Fatal(err)
			}
			if mode == "cancelled" {
				if err := h.conn.Cancel(ctx, acp.CancelNotification{SessionId: sid}); err != nil {
					t.Fatal(err)
				}
			} else {
				close(release)
			}
			var result outcome
			select {
			case result = <-done:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if result.err != nil {
				t.Fatal(result.err)
			}
			wantStop := acp.StopReasonEndTurn
			if mode == "cancelled" {
				wantStop = acp.StopReasonCancelled
			}
			if result.resp.StopReason != wantStop {
				t.Fatalf("stop: %s", result.resp.StopReason)
			}
			var delivery steerDelivery
			if err := json.Unmarshal(result.resp.Meta[steerMethod], &delivery); err != nil {
				t.Fatal(err)
			}
			ids := delivery.Discarded
			if mode == "consumed" {
				ids = delivery.Consumed
			}
			wantIDs := 1
			if mode == "full" {
				wantIDs = 16
			}
			if len(ids) != wantIDs || ids[0] != receipt.SteeringID {
				t.Fatalf("delivery: %+v", delivery)
			}
			assertCode(sid, -32003)
			// Discarded steering cannot enter the next turn.
			if _, err := h.conn.Prompt(ctx, acp.PromptRequest{SessionId: sid, Prompt: []acp.ContentBlock{acp.TextBlock("next")}}); err != nil {
				t.Fatal(err)
			}
			close(calls)
			seen := 0
			for call := range calls {
				count, fileCount := 0, 0
				for _, msg := range call.Prompt {
					for _, part := range msg.Content {
						if p, ok := part.(fantasy.TextPart); ok {
							count += strings.Count(p.Text, "correction-321")
						}
						if _, ok := part.(fantasy.FilePart); ok {
							fileCount++
						}
					}
				}
				if count > 0 {
					seen++
					if count != 1 || fileCount != 1 {
						t.Fatalf("correction count=%d files=%d", count, fileCount)
					}
				}
			}
			// Consumed steering remains in its session history on the next turn.
			wantSeen := 0
			if mode == "consumed" {
				wantSeen = 2
			}
			if seen != wantSeen {
				t.Fatalf("calls with correction: %d want %d", seen, wantSeen)
			}
		})
	}
}

// Replacement prompts must wait until the cancelled turn drops pending steer.
func TestSteeringReplacementPrompt(t *testing.T) {
	h := newHarness(t, nil, acp.ClientCapabilities{})
	sid := h.newSession(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	entered, cancelled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	h.model.beforeStream = func(ctx context.Context, i int, call fantasy.Call) {
		if i == 0 {
			close(entered)
			<-ctx.Done()
			close(cancelled)
			select {
			case <-release:
			case <-time.After(10 * time.Second):
			}
		} else {
			for _, msg := range call.Prompt {
				for _, part := range msg.Content {
					if p, ok := part.(fantasy.TextPart); ok && strings.Contains(p.Text, "discard-me") {
						t.Error("steer leaked to replacement")
					}
				}
			}
		}
	}
	type outcome struct {
		resp acp.PromptResponse
		err  error
	}
	first, second := make(chan outcome, 1), make(chan outcome, 1)
	prompt := func(text string, out chan outcome) {
		r, e := h.conn.Prompt(ctx, acp.PromptRequest{SessionId: sid, Prompt: []acp.ContentBlock{acp.TextBlock(text)}})
		out <- outcome{r, e}
	}
	go prompt("first", first)
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := h.conn.CallExtension(ctx, steerMethod, acp.PromptRequest{SessionId: sid, Prompt: []acp.ContentBlock{acp.TextBlock("discard-me")}}); err != nil {
		t.Fatal(err)
	}
	go prompt("replacement", second)
	select {
	case <-cancelled:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// A barrier request makes sure the replacement handler has a chance to wait.
	if _, err := h.conn.CallExtension(ctx, steerMethod, acp.PromptRequest{SessionId: sid, Prompt: []acp.ContentBlock{acp.TextBlock("late")}}); err == nil {
		t.Fatal("steer accepted after cancellation")
	}
	select {
	case r := <-second:
		t.Fatalf("replacement returned before cleanup: %+v", r)
	default:
	}
	close(release)
	for i, ch := range []chan outcome{first, second} {
		select {
		case r := <-ch:
			if r.err != nil {
				t.Fatal(r.err)
			}
			want := acp.StopReasonCancelled
			if i == 1 {
				want = acp.StopReasonEndTurn
			}
			if r.resp.StopReason != want {
				t.Fatalf("prompt %d: %s", i, r.resp.StopReason)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}
