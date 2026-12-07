package kit

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mark3labs/kit/internal/models"
	"github.com/spf13/viper"
)

// effortServer is a chat completion endpoint that records the reasoning
// effort of each request, by model.
type effortServer struct {
	*httptest.Server
	mu      sync.Mutex
	efforts map[string][]string
}

// newEffortServer starts the endpoint and registers the custom models of the
// subagent thinking-level tests against it.
func newEffortServer(t *testing.T) *effortServer {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KIT_THINKING_LEVEL", "")
	s := &effortServer{efforts: map[string][]string{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Model           string `json:"model"`
			ReasoningEffort string `json:"reasoning_effort"`
		}
		_ = json.Unmarshal(raw, &body)
		s.mu.Lock()
		s.efforts[body.Model] = append(s.efforts[body.Model], body.ReasoningEffort)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"id\":\"c\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"ready\"}}]}\n\ndata: {\"id\":\"c\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(s.Close)

	model := func(levels []string, defaultLevel string) map[string]any {
		m := map[string]any{
			"baseUrl": s.URL + "/v1", "apiKey": "fake",
			"limit": map[string]any{"context": 32768, "output": 4096},
		}
		if len(levels) > 0 {
			m["reasoning"] = true
			m["reasoningLevels"] = levels
		}
		if defaultLevel != "" {
			m["params"] = map[string]any{"thinkingLevel": defaultLevel}
		}
		return m
	}
	viper.Set("customModels", map[string]any{
		"parent":        model([]string{"low", "medium", "high"}, ""),
		"same-levels":   model([]string{"low", "medium", "high"}, ""),
		"no-medium":     model([]string{"low", "high", "max"}, ""),
		"default-low":   model([]string{"low", "high", "max"}, "low"),
		"default-wrong": model([]string{"low", "max"}, "medium"),
		"no-reasoning":  model(nil, ""),
	})
	models.ReloadGlobalRegistry()
	t.Cleanup(func() { viper.Reset(); models.ReloadGlobalRegistry() })
	return s
}

// lastEffort returns the reasoning effort of the last request for model, and
// whether the model got a request at all.
func (s *effortServer) lastEffort(model string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sent := s.efforts[model]
	if len(sent) == 0 {
		return "", false
	}
	return sent[len(sent)-1], true
}

// newThinkingParent builds a parent on custom/parent with the given level.
func newThinkingParent(t *testing.T, level string) *Kit {
	t.Helper()
	k, err := New(context.Background(), &Options{
		Model: "custom/parent", ThinkingLevel: level, Quiet: true, NoSession: true,
		NoExtensions: true, NoSkills: true, NoContextFiles: true, DisableCoreTools: true, SkipConfig: true,
	})
	if err != nil {
		t.Fatalf("kit.New: %v", err)
	}
	t.Cleanup(func() { _ = k.Close() })
	return k
}

// TestSubagent_ThinkingLevelResolution checks how a subagent resolves its
// thinking level against its model. The "inherited level is not supported"
// cases are the regression test for issue #290: such a subagent failed in
// provider creation and did not start.
func TestSubagent_ThinkingLevelResolution(t *testing.T) {
	for _, tc := range []struct {
		name            string
		parentLevel     string
		model           string // "" runs the subagent on the parent's model
		explicit        string
		wantLevel       string
		wantUnsupported string
		wantEffort      string // reasoning effort on the wire, "" for none
	}{
		{name: "inherited level is supported", parentLevel: "medium", model: "custom/same-levels",
			wantLevel: "medium", wantEffort: "medium"},
		{name: "inherited level is not supported", parentLevel: "medium", model: "custom/no-medium",
			wantLevel: "off", wantUnsupported: "medium"},
		{name: "inherited level is not supported, model has a default", parentLevel: "medium", model: "custom/default-low",
			wantLevel: "low", wantUnsupported: "medium", wantEffort: "low"},
		{name: "inherited level and model default are not supported", parentLevel: "high", model: "custom/default-wrong",
			wantLevel: "off", wantUnsupported: "high"},
		{name: "inherited off", parentLevel: "off", model: "custom/default-low",
			wantLevel: "off"},
		{name: "model without thinking support", parentLevel: "medium", model: "custom/no-reasoning",
			wantLevel: "off", wantUnsupported: "medium"},
		{name: "same model as the parent", parentLevel: "medium",
			wantLevel: "medium", wantEffort: "medium"},
		{name: "explicit level", parentLevel: "medium", model: "custom/no-medium", explicit: "high",
			wantLevel: "high", wantEffort: "high"},
		{name: "explicit level on the parent's model", parentLevel: "medium", explicit: "low",
			wantLevel: "low", wantEffort: "low"},
		{name: "explicit off", parentLevel: "medium", model: "custom/same-levels", explicit: "off",
			wantLevel: "off"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := newEffortServer(t)
			parent := newThinkingParent(t, tc.parentLevel)

			res, err := parent.Subagent(t.Context(), SubagentConfig{
				Prompt: "Confirm that you are ready.", Model: tc.model, ThinkingLevel: tc.explicit,
				Tools: []Tool{}, NoSession: true,
			})
			if err != nil {
				t.Fatalf("Subagent: %v", err)
			}
			wantModel := tc.model
			if wantModel == "" {
				wantModel = "custom/parent"
			}
			if res.Model != wantModel {
				t.Errorf("Model = %q, want %q", res.Model, wantModel)
			}
			if res.ThinkingLevel != tc.wantLevel {
				t.Errorf("ThinkingLevel = %q, want %q", res.ThinkingLevel, tc.wantLevel)
			}
			if res.UnsupportedThinkingLevel != tc.wantUnsupported {
				t.Errorf("UnsupportedThinkingLevel = %q, want %q", res.UnsupportedThinkingLevel, tc.wantUnsupported)
			}
			_, modelName, _ := ParseModelString(wantModel)
			effort, called := server.lastEffort(modelName)
			if !called {
				t.Fatalf("model %s got no request", modelName)
			}
			if effort != tc.wantEffort {
				t.Errorf("reasoning effort on the wire = %q, want %q", effort, tc.wantEffort)
			}
			// The parent keeps its own level.
			if got := parent.GetThinkingLevel(); got != tc.parentLevel {
				t.Errorf("parent thinking level = %q, want %q", got, tc.parentLevel)
			}
		})
	}
}

// TestSubagent_ExplicitThinkingLevelUnsupported checks that an explicit level
// is not replaced: the call fails before the subagent starts, and the error
// gives the supported values.
func TestSubagent_ExplicitThinkingLevelUnsupported(t *testing.T) {
	server := newEffortServer(t)
	parent := newThinkingParent(t, "low")

	for _, tc := range []struct{ name, model, modelName string }{
		{"other model", "custom/no-medium", "no-medium"},
		{"model with a default", "custom/default-low", "default-low"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := parent.Subagent(t.Context(), SubagentConfig{
				Prompt: "Confirm that you are ready.", Model: tc.model, ThinkingLevel: "medium",
				Tools: []Tool{}, NoSession: true,
			})
			if err == nil {
				t.Fatalf("Subagent accepted an unsupported explicit level: %+v", res)
			}
			for _, want := range []string{tc.model, `does not support thinking level "medium"`, "supported: [off low high max]"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
			if _, called := server.lastEffort(tc.modelName); called {
				t.Error("the subagent started with an unsupported explicit level")
			}
			if runs := parent.SubagentRuns(); len(runs) != 0 {
				t.Errorf("a rejected call registered %d runs", len(runs))
			}
		})
	}
}

// TestSubagent_ExplicitThinkingLevelLeftToProviderFactory checks that the
// early check of an explicit level leaves a model from a provider factory to
// that factory, as provider creation does. This must hold for a factory on
// the instance and for a process-wide one, also when the model catalog has an
// entry with the same name that does not list the level.
func TestSubagent_ExplicitThinkingLevelLeftToProviderFactory(t *testing.T) {
	for _, scope := range []string{"instance", "process-wide"} {
		t.Run(scope, func(t *testing.T) {
			server := newEffortServer(t)
			rec := &recordingFactory{}
			opts := &Options{
				Model: "custom/parent", Quiet: true, NoSession: true, NoExtensions: true,
				NoSkills: true, NoContextFiles: true, DisableCoreTools: true, SkipConfig: true,
			}
			if scope == "instance" {
				opts.Providers = map[string]ProviderFactory{"custom": rec.factory("custom")}
			} else {
				if err := RegisterProvider("custom", rec.factory("custom")); err != nil {
					t.Fatalf("RegisterProvider: %v", err)
				}
				t.Cleanup(func() { UnregisterProvider("custom") })
			}
			parent, err := New(context.Background(), opts)
			if err != nil {
				t.Fatalf("kit.New: %v", err)
			}
			t.Cleanup(func() { _ = parent.Close() })

			// The catalog entry custom/no-medium does not list "medium".
			res, err := parent.Subagent(t.Context(), SubagentConfig{
				Prompt: "Confirm that you are ready.", Model: "custom/no-medium", ThinkingLevel: "medium",
				Tools: []Tool{}, NoSession: true,
			})
			if err != nil {
				t.Fatalf("Subagent: %v", err)
			}
			if !strings.Contains(res.Response, "reply from no-medium") {
				t.Errorf("response = %q, want the reply of the factory model", res.Response)
			}
			if res.ThinkingLevel != "medium" {
				t.Errorf("ThinkingLevel = %q, want medium", res.ThinkingLevel)
			}
			if _, called := server.lastEffort("no-medium"); called {
				t.Error("the catalog endpoint got a request for a model that the factory serves")
			}
		})
	}
}

// TestSubagent_ResumeResolvesThinkingLevelAgain checks that a resumed
// subagent session gets the same resolution as a new one, each time from the
// level that the parent has at that moment.
func TestSubagent_ResumeResolvesThinkingLevelAgain(t *testing.T) {
	server := newEffortServer(t)
	parent, err := New(context.Background(), &Options{
		Model: "custom/parent", ThinkingLevel: "medium", SessionDir: t.TempDir(), Quiet: true,
		NoExtensions: true, NoSkills: true, NoContextFiles: true, DisableCoreTools: true, SkipConfig: true,
	})
	if err != nil {
		t.Fatalf("kit.New: %v", err)
	}
	t.Cleanup(func() { _ = parent.Close() })

	first, err := parent.Subagent(t.Context(), SubagentConfig{
		Prompt: "Confirm that you are ready.", Model: "custom/no-medium", Tools: []Tool{},
	})
	if err != nil {
		t.Fatalf("Subagent: %v", err)
	}
	if first.SessionID == "" {
		t.Fatal("the subagent has no session to resume")
	}
	if first.ThinkingLevel != "off" || first.UnsupportedThinkingLevel != "medium" {
		t.Fatalf("first run: level %q, unsupported %q", first.ThinkingLevel, first.UnsupportedThinkingLevel)
	}

	resumed, err := parent.Subagent(t.Context(), SubagentConfig{
		Prompt: "Confirm again.", Model: "custom/no-medium", SessionID: first.SessionID, Tools: []Tool{},
	})
	if err != nil {
		t.Fatalf("resumed Subagent: %v", err)
	}
	if resumed.SessionID != first.SessionID {
		t.Errorf("resumed session = %q, want %q", resumed.SessionID, first.SessionID)
	}
	if resumed.ThinkingLevel != "off" || resumed.UnsupportedThinkingLevel != "medium" {
		t.Errorf("resumed run: level %q, unsupported %q", resumed.ThinkingLevel, resumed.UnsupportedThinkingLevel)
	}

	// A level that the model supports is inherited on the next resume.
	if err := parent.SetThinkingLevel(t.Context(), "high"); err != nil {
		t.Fatalf("SetThinkingLevel: %v", err)
	}
	again, err := parent.Subagent(t.Context(), SubagentConfig{
		Prompt: "Confirm once more.", Model: "custom/no-medium", SessionID: first.SessionID, Tools: []Tool{},
	})
	if err != nil {
		t.Fatalf("second resumed Subagent: %v", err)
	}
	if again.ThinkingLevel != "high" || again.UnsupportedThinkingLevel != "" {
		t.Errorf("second resumed run: level %q, unsupported %q", again.ThinkingLevel, again.UnsupportedThinkingLevel)
	}
	if effort, _ := server.lastEffort("no-medium"); effort != "high" {
		t.Errorf("reasoning effort on the wire = %q, want high", effort)
	}
}

// TestSubagent_FailedRunReportsModel checks that a run that cannot start
// still tells the caller which model it resolved.
func TestSubagent_FailedRunReportsModel(t *testing.T) {
	newEffortServer(t)
	parent := newThinkingParent(t, "medium")
	parent.maxSubagents = 1
	release, err := parent.acquireSubagentSlot(t.Context())
	if err != nil {
		t.Fatalf("acquireSubagentSlot: %v", err)
	}
	defer release()

	// The subagent's own timeout bounds the wait for the slot. A deadline on
	// the caller's context does not: Subagent replaces a context that is
	// already done on entry, and then waits for its default five minutes.
	res, err := parent.Subagent(t.Context(), SubagentConfig{
		Prompt: "Confirm that you are ready.", Model: "custom/no-medium", Tools: []Tool{}, NoSession: true,
		Timeout: 50 * time.Millisecond,
	})
	if err == nil {
		t.Fatal("Subagent started without a free slot")
	}
	if res == nil || res.Model != "custom/no-medium" || res.ThinkingLevel != "" {
		t.Errorf("failed result = %+v, want the model and no thinking level", res)
	}
}
