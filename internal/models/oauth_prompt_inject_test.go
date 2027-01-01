package models

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOAuthTransport_InjectClaudeCodePromptPreservesOtherFields(t *testing.T) {
	t.Parallel()

	tr := &oauthTransport{}
	cases := []struct {
		name string
		body string
		want func(t *testing.T, out map[string]json.RawMessage)
	}{
		{
			name: "no system field",
			body: `{"model":"claude","messages":[{"role":"user","content":"hi"}]}`,
			want: func(t *testing.T, out map[string]json.RawMessage) {
				var sys string
				if err := json.Unmarshal(out["system"], &sys); err != nil || sys != ClaudeCodePrompt {
					t.Fatalf("system = %s (%v), want %q", out["system"], err, ClaudeCodePrompt)
				}
				if string(out["messages"]) != `[{"role":"user","content":"hi"}]` {
					t.Fatalf("messages mutated: %s", out["messages"])
				}
			},
		},
		{
			name: "string system field",
			body: `{"system":"Be helpful","messages":[{"role":"user","content":"hi"}]}`,
			want: func(t *testing.T, out map[string]json.RawMessage) {
				var blocks []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				}
				if err := json.Unmarshal(out["system"], &blocks); err != nil {
					t.Fatalf("unmarshal system: %v", err)
				}
				if len(blocks) != 2 || blocks[0].Text != ClaudeCodePrompt || blocks[1].Text != "Be helpful" {
					t.Fatalf("blocks = %+v", blocks)
				}
			},
		},
		{
			name: "array system field preserves cache_control",
			body: `{"system":[{"type":"text","text":"Be helpful","cache_control":{"type":"ephemeral"}}],"tools":[{"name":"read"}]}`,
			want: func(t *testing.T, out map[string]json.RawMessage) {
				if !strings.Contains(string(out["system"]), `"cache_control":{"type":"ephemeral"}`) {
					t.Fatalf("cache_control lost: %s", out["system"])
				}
				if !strings.Contains(string(out["system"]), ClaudeCodePrompt) {
					t.Fatalf("ClaudeCodePrompt missing: %s", out["system"])
				}
				if string(out["tools"]) != `[{"name":"read"}]` {
					t.Fatalf("tools mutated: %s", out["tools"])
				}
			},
		},
		{
			name: "already injected array is no-op",
			body: `{"system":[{"type":"text","text":"` + ClaudeCodePrompt + `"},{"type":"text","text":"Be helpful"}]}`,
			want: func(t *testing.T, out map[string]json.RawMessage) {
				var blocks []map[string]any
				if err := json.Unmarshal(out["system"], &blocks); err != nil || len(blocks) != 2 {
					t.Fatalf("expected 2 blocks, got %s (%v)", out["system"], err)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tr.injectClaudeCodePrompt([]byte(tc.body))
			if err != nil {
				t.Fatalf("injectClaudeCodePrompt: %v", err)
			}
			var parsed map[string]json.RawMessage
			if err := json.Unmarshal(got, &parsed); err != nil {
				t.Fatalf("output invalid json: %v (%s)", err, got)
			}
			tc.want(t, parsed)
		})
	}
}
