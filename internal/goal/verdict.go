package goal

import (
	"encoding/json"
	"strings"
)

// Verdict is the reviewer's one-line JSON answer about a goal round.
type Verdict struct {
	Verdict string `json:"verdict"`
	Reason  string `json:"reason"`
	// NextStep is the reviewer's suggested next concrete step, offered with
	// a "continue" verdict.
	NextStep string `json:"next_step,omitempty"`
}

// Verdict values.
const (
	VerdictDone     = "done"
	VerdictContinue = "continue"
	VerdictBlocked  = "blocked"
	VerdictPaused   = "paused"
	VerdictWait     = "wait"
)

// ParseVerdict extracts the verdict JSON from reviewer text. Reviewers
// sometimes wrap the JSON in a code fence or add a sentence around it, so
// the first "{" through the last "}" is decoded and everything outside is
// ignored. It returns false when no decodable verdict is present.
func ParseVerdict(text string) (Verdict, bool) {
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return Verdict{}, false
	}
	var v Verdict
	if err := json.Unmarshal([]byte(text[start:end+1]), &v); err != nil {
		return Verdict{}, false
	}
	switch v.Verdict {
	case VerdictDone, VerdictContinue, VerdictBlocked, VerdictPaused, VerdictWait:
		return v, true
	}
	return Verdict{}, false
}

// JSONStrings renders strings as a compact JSON array, for embedding user
// data into a prompt as data rather than prose.
func JSONStrings(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	data, err := json.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(data)
}
