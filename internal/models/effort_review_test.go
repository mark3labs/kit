package models

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/spf13/viper"
)

// TestAutoGoogleEffortUsesNativeNamespace checks effort serialization through a proxy ID.
func TestAutoGoogleEffortUsesNativeNamespace(t *testing.T) {
	captured := make(chan map[string]any, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		captured <- body
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`)
	}))
	defer server.Close()
	old := GetGlobalRegistry()
	defer globalRegistry.Store(old)
	globalRegistry.Store(&ModelsRegistry{providers: map[string]ProviderInfo{"fixture-google": {ID: "fixture-google", Wire: "google", Models: map[string]ModelInfo{"vendor-model": {Reasoning: true, ReasoningIsGraded: true, ReasoningLevels: []string{"Future"}}}}}})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := CreateProvider(ctx, &ProviderConfig{ModelString: "fixture-google/vendor-model", ProviderURL: server.URL, ProviderAPIKey: "fixture", ThinkingLevel: "Future", ConfigStore: viper.New()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := result.Model.Generate(ctx, fantasy.Call{Prompt: []fantasy.Message{fantasy.NewUserMessage("hello")}, ProviderOptions: result.ProviderOptions}); err != nil {
		t.Fatal(err)
	}
	select {
	case body := <-captured:
		generation, _ := body["generationConfig"].(map[string]any)
		thinking, _ := generation["thinkingConfig"].(map[string]any)
		if thinking["thinkingLevel"] != "Future" {
			t.Fatal(body)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

// TestInheritedUnsupportedEffortFallsBack distinguishes carryover from explicit requests.
func TestInheritedUnsupportedEffortFallsBack(t *testing.T) {
	for _, model := range []string{"ungraded", "non-reasoning", "graded"} {
		t.Run(model, func(t *testing.T) {
			old := GetGlobalRegistry()
			defer globalRegistry.Store(old)
			info := ModelInfo{}
			if model == "graded" {
				info.Reasoning = true
				info.ReasoningIsGraded = true
				info.ReasoningLevels = []string{"low"}
			}
			globalRegistry.Store(&ModelsRegistry{providers: map[string]ProviderInfo{"fixture": {ID: "fixture", Wire: "google", Models: map[string]ModelInfo{model: info}}}})
			for _, inherited := range []bool{false, true} {
				store := viper.New()
				store.Set("thinking-level", "Future")
				cfg := &ProviderConfig{ModelString: "fixture/" + model, ProviderURL: "http://127.0.0.1:1", ProviderAPIKey: "fixture", ThinkingLevel: "Future", ThinkingLevelInherited: inherited, ConfigStore: store}
				_, err := CreateProvider(context.Background(), cfg)
				if inherited {
					if err != nil || cfg.ThinkingLevel != ThinkingOff || store.GetString("thinking-level") != "off" {
						t.Fatalf("fallback: %+v, %v", cfg, err)
					}
				} else if err == nil {
					t.Fatal("explicit unsupported selection accepted")
				}
			}
		})
	}
}

// TestInheritedUnsupportedEffortUsesConfiguredDefault checks the order of the
// inherited fallback: the level that the configuration gives to the model,
// then no effort. It does not step to a near level (issue #290).
func TestInheritedUnsupportedEffortUsesConfiguredDefault(t *testing.T) {
	old := GetGlobalRegistry()
	defer globalRegistry.Store(old)
	graded := func(params *GenerationParams, levels ...string) ModelInfo {
		return ModelInfo{Reasoning: true, ReasoningIsGraded: true, ReasoningLevels: levels, Params: params}
	}
	globalRegistry.Store(&ModelsRegistry{providers: map[string]ProviderInfo{"fixture": {ID: "fixture", Wire: "google", Models: map[string]ModelInfo{
		"plain":         graded(nil, "low", "high"),
		"own-default":   graded(&GenerationParams{ThinkingLevel: "low"}, "low", "high"),
		"wrong-default": graded(&GenerationParams{ThinkingLevel: "medium"}, "low", "high"),
	}}}})

	for _, tc := range []struct {
		name, model, level, settings string
		inherited                    bool
		want                         ThinkingLevel // "" means that creation fails
	}{
		{name: "no default omits the effort", model: "plain", level: "medium", inherited: true, want: ThinkingOff},
		{name: "model settings default", model: "plain", level: "medium", settings: "high", inherited: true, want: "high"},
		{name: "custom model default", model: "own-default", level: "medium", inherited: true, want: "low"},
		{name: "model settings come before the custom model default", model: "own-default", level: "medium", settings: "high", inherited: true, want: "high"},
		{name: "unsupported default omits the effort", model: "wrong-default", level: "xhigh", inherited: true, want: ThinkingOff},
		{name: "default equal to the inherited level", model: "wrong-default", level: "medium", inherited: true, want: ThinkingOff},
		{name: "supported inherited level stays", model: "own-default", level: "high", inherited: true, want: "high"},
		{name: "explicit level stays strict", model: "own-default", level: "medium"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := viper.New()
			store.Set("thinking-level", tc.level)
			if tc.settings != "" {
				store.Set("modelSettings", map[string]any{"fixture/" + tc.model: map[string]any{"thinkingLevel": tc.settings}})
			}
			cfg := &ProviderConfig{
				ModelString: "fixture/" + tc.model, ProviderURL: "http://127.0.0.1:1", ProviderAPIKey: "fixture",
				ThinkingLevel: ThinkingLevel(tc.level), ThinkingLevelInherited: tc.inherited, ConfigStore: store,
			}
			_, err := CreateProvider(context.Background(), cfg)
			if tc.want == "" {
				if err == nil {
					t.Fatalf("explicit unsupported level accepted: %+v", cfg)
				}
				if got := store.GetString("thinking-level"); got != tc.level {
					t.Errorf("a rejected explicit level changed the store to %q", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.ThinkingLevel != tc.want {
				t.Errorf("level = %q, want %q", cfg.ThinkingLevel, tc.want)
			}
			if got := store.GetString("thinking-level"); got != string(tc.want) {
				t.Errorf("store level = %q, want %q", got, tc.want)
			}
		})
	}
}
