package acpserver

import (
	"context"
	"encoding/json"
	"fmt"

	acp "github.com/coder/acp-go-sdk"
)

const steerMethod = "_kit/steer"

type steerTurn struct {
	ctx  context.Context
	done chan struct{}
	ids  []string
}

type steerReceipt struct {
	Accepted   bool   `json:"accepted"`
	SteeringID string `json:"steeringId"`
}

type steerDelivery struct {
	Consumed  []string `json:"consumed"`
	Discarded []string `json:"discarded"`
}

var _ acp.ExtensionMethodHandler = (*Agent)(nil)

// HandleExtensionMethod implements Kit's turn-scoped steering extension.
func (a *Agent) HandleExtensionMethod(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	if method != steerMethod {
		return nil, acp.NewMethodNotFound(method)
	}
	var params acp.PromptRequest
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, acp.NewInvalidParams(err.Error())
	}
	if err := params.Validate(); err != nil {
		return nil, acp.NewInvalidParams(err.Error())
	}
	if params.SessionId == "" {
		return nil, acp.NewInvalidParams("sessionId is required")
	}
	sess, ok := a.registry.get(string(params.SessionId))
	if !ok {
		return nil, resourceNotFound("unknown steering session")
	}
	// Capture the turn before reading attachments. Never redirect a slow
	// request into a replacement turn.
	sess.turnMu.Lock()
	turn := sess.turn
	sess.turnMu.Unlock()
	if turn == nil || turn.ctx.Err() != nil {
		return nil, steerIdle()
	}
	text, files := extractPromptContent(params.Prompt)
	if text == "" && len(files) == 0 {
		return nil, acp.NewInvalidParams("empty prompt")
	}
	sess.turnMu.Lock()
	defer sess.turnMu.Unlock()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if sess.turn != turn || turn.ctx.Err() != nil {
		return nil, steerIdle()
	}
	// Stay within the native channel capacity, so consumed messages form
	// a prefix of accepted IDs even when requests race with step boundaries.
	if len(turn.ids) >= 16 {
		return nil, acp.NewRequestError(-32005, "Steering limit reached", "at most 16 steering messages per turn")
	}
	sess.steerSeq++
	id := fmt.Sprintf("%s:%d", sess.sessionID, sess.steerSeq)
	sess.kit.InjectSteerWithFiles(text, files)
	turn.ids = append(turn.ids, id)
	return steerReceipt{Accepted: true, SteeringID: id}, nil
}

func steerIdle() *acp.RequestError {
	return acp.NewRequestError(-32003, "No active turn", "steering requires an active, non-cancelled turn")
}

// finishSteering closes admission before draining the native queue. The queue
// is private to this ACP session; messages left at turn end must not carry over.
func (s *acpSession) finishSteering(resp *acp.PromptResponse) {
	s.turnMu.Lock()
	defer s.turnMu.Unlock()
	ids := s.turn.ids
	pending := s.kit.DrainSteer()
	close(s.turn.done)
	s.turn = nil
	if len(ids) == 0 {
		return
	}
	consumed := len(ids) - len(pending)
	delivery := steerDelivery{
		Consumed:  append([]string{}, ids[:consumed]...),
		Discarded: append([]string{}, ids[consumed:]...),
	}
	data, _ := json.Marshal(delivery)
	resp.Meta = acp.Meta{steerMethod: data}
}
