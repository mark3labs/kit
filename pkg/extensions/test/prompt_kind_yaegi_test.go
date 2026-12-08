package test

import (
	"testing"

	"github.com/mark3labs/kit/pkg/extensions"
)

// TestPromptKindInAnExtension checks that an interpreted extension can set
// the kind of each prompt type. The kind is a type of its own, so the
// interpreter must know the type and its three values (see
// internal/extensions/symbols.go).
func TestPromptKindInAnExtension(t *testing.T) {
	src := `package main

import "kit/ext"

func Init(api ext.API) {
	api.OnToolCall(func(tc ext.ToolCallEvent, ctx ext.Context) *ext.ToolCallResult {
		confirm := ext.PromptConfirmConfig{Message: "Allow?", Kind: ext.PromptKindPermission}
		choice := ext.PromptSelectConfig{Message: "Which?", Options: []string{"a"}, Kind: ext.PromptKindQuestion}
		token := ext.PromptInputConfig{Message: "Token?", Kind: ext.PromptKindAuth}
		checks := ext.PromptMultiSelectConfig{Message: "Checks?", Options: []string{"a"}}
		ctx.PromptConfirm(confirm)
		ctx.PromptSelect(choice)
		ctx.PromptInput(token)
		ctx.PromptMultiSelect(checks)

		var kind ext.PromptKind = confirm.Kind
		return &ext.ToolCallResult{
			Block:  true,
			Reason: string(kind) + "/" + string(choice.Kind) + "/" + string(token.Kind) + "/" + string(checks.Kind),
		}
	})
}
`
	harness := New(t)
	harness.LoadString(src, "prompt-kind.go")

	result, err := harness.Emit(extensions.ToolCallEvent{ToolName: "bash", Input: `{}`})
	if err != nil {
		t.Fatal(err)
	}
	// The kind of a prompt that sets none is empty: Kit reads that as a
	// question.
	AssertBlocked(t, result, "permission/question/auth/")

	if extensions.PromptKindPermission != "permission" || extensions.PromptKindQuestion != "question" || extensions.PromptKindAuth != "auth" {
		t.Error("the prompt kinds are not the kind values of the Program Status Protocol")
	}
}
