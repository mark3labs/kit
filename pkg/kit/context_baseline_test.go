package kit

import (
	"strings"
	"testing"

	"charm.land/fantasy"
)

// TestAdjustForRemovedMessages verifies how the provider-reported context
// count follows messages that leave the active branch.
func TestAdjustForRemovedMessages(t *testing.T) {
	tests := []struct {
		name         string
		reported     int
		estimateThen int
		estimateNow  int
		want         int
	}{
		{
			// /undo of a completed turn: the count included the turn, so the
			// estimate of the removed messages comes off. The 14k of overhead
			// that the estimate cannot see stays: 22k − (8k − 5k) = 19k.
			name:     "removed messages lower the count",
			reported: 22000, estimateThen: 8000, estimateNow: 5000,
			want: 19000,
		},
		{
			// Nothing changed since the report.
			name:     "same messages keep the count",
			reported: 22000, estimateThen: 8000, estimateNow: 8000,
			want: 22000,
		},
		{
			// A new prompt, or a failed turn, is not in the count. The
			// estimate does not add it: for an attached file it can be much
			// too large.
			name:     "added messages do not raise the count",
			reported: 22000, estimateThen: 8000, estimateNow: 400000,
			want: 22000,
		},
		{
			// The estimate of the removed messages is larger than the count
			// (an attached file). The result stays at the estimate of the
			// messages that remain.
			name:     "not below the estimate of the present messages",
			reported: 22000, estimateThen: 340000, estimateNow: 6000,
			want: 6000,
		},
		{
			// The estimate of the remaining messages is itself larger than
			// the count. A removal cannot raise the context.
			name:     "not above the reported count",
			reported: 22000, estimateThen: 340000, estimateNow: 300000,
			want: 22000,
		},
		{
			// No response has reported a count: callers use the estimate.
			name:     "no reported count",
			reported: 0, estimateThen: 0, estimateNow: 5000,
			want: 0,
		},
		{
			name:     "negative count treated as none",
			reported: -5, estimateThen: 100, estimateNow: 50,
			want: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := adjustForRemovedMessages(tt.reported, tt.estimateThen, tt.estimateNow); got != tt.want {
				t.Errorf("adjustForRemovedMessages(%d, %d, %d) = %d, want %d",
					tt.reported, tt.estimateThen, tt.estimateNow, got, tt.want)
			}
		})
	}
}

// TestContextStatsFollowBranchChanges verifies that GetContextStats follows
// the active branch between API responses. After /undo and /retry the count
// of the last response stayed, although the removed turn was no longer in
// the context.
func TestContextStatsFollowBranchChanges(t *testing.T) {
	rec := &recordingFactory{}
	k := newProviderTestKit(t, &Options{
		Model:     "local/tiny-1b",
		Providers: map[string]ProviderFactory{"local": rec.factory("local")},
	})
	tm := k.GetTreeSession()
	// appendText adds a user message of chars characters: chars/4 tokens for
	// the estimate.
	appendText := func(chars int) string {
		t.Helper()
		id, err := tm.AppendLLMMessage(fantasy.NewUserMessage(strings.Repeat("a", chars)))
		if err != nil {
			t.Fatalf("AppendLLMMessage: %v", err)
		}
		return id
	}
	tokens := func() int { return k.GetContextStats().EstimatedTokens }

	// Two messages of 1000 tokens each. A response then reports 22000
	// tokens: 20000 of them are overhead that the estimate cannot see.
	first := appendText(4000)
	second := appendText(4000)
	k.setContextBaseline(22000)
	if got := tokens(); got != 22000 {
		t.Fatalf("after the response: %d, want the reported 22000", got)
	}

	// A turn that fails adds its prompt. The count did not include it, and
	// the estimate must not add it.
	appendText(8000)
	if got := tokens(); got != 22000 {
		t.Fatalf("after a failed turn: %d, want 22000", got)
	}

	// /retry removes the failed turn. The count never included it, so the
	// count does not change.
	if err := k.Branch(second); err != nil {
		t.Fatalf("Branch: %v", err)
	}
	if got := tokens(); got != 22000 {
		t.Fatalf("after the failed turn is removed: %d, want 22000", got)
	}

	// /undo removes a message that the count included: 1000 tokens less.
	if err := k.Branch(first); err != nil {
		t.Fatalf("Branch: %v", err)
	}
	if got := tokens(); got != 21000 {
		t.Fatalf("after one message is removed: %d, want 21000", got)
	}

	// A compaction after the removal starts from the lowered count, not from
	// the 22000 of the response: 21000 − (1000 − 400) = 20400. The baseline
	// is recorded again, so the reduction is not subtracted a second time.
	if err := k.persistAndEmitCompaction("summary", "", 1000, 400, 1, nil, nil); err != nil {
		t.Fatalf("persistAndEmitCompaction: %v", err)
	}
	if got := tokens(); got != 20400 {
		t.Fatalf("after the compaction: %d, want 20400", got)
	}
}
