package app

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"testing"

	"charm.land/fantasy"

	kit "github.com/mark3labs/kit/pkg/kit"
)

// A compaction that the provider failed gets the class of the failure, so
// that the UI can tell the user the general cause. A compaction also fails
// for local reasons, and an extension that cancels one gives any text as the
// reason. Such an error must get no class, whatever its text says.
func TestCompactErrorHasAClassOnlyForAProviderFailure(t *testing.T) {
	classes := []error{
		kit.ErrContextOverflow, kit.ErrRateLimit, kit.ErrAuth,
		kit.ErrProviderUnavailable, kit.ErrInvalidRequest,
	}
	wrap := func(cause error) error { return fmt.Errorf("compaction summarisation failed: %w", cause) }
	tests := []struct {
		name string
		err  error
		want error
	}{
		{name: "rate limit by status", err: wrap(&fantasy.ProviderError{StatusCode: 429, Message: "slow down"}), want: kit.ErrRateLimit},
		{name: "authentication by status", err: wrap(&fantasy.ProviderError{StatusCode: 401, Message: "no"}), want: kit.ErrAuth},
		{name: "server failure by status", err: wrap(&fantasy.ProviderError{StatusCode: 503, Message: "later"}), want: kit.ErrProviderUnavailable},
		{name: "request refused by status", err: wrap(&fantasy.ProviderError{StatusCode: 400, Message: "no"}), want: kit.ErrInvalidRequest},
		{name: "request too large", err: wrap(&fantasy.ProviderError{StatusCode: 413, Message: "too large"}), want: kit.ErrContextOverflow},
		{name: "context too large", err: wrap(&fantasy.ProviderError{ContextTooLargeErr: true, Message: "too long"}), want: kit.ErrContextOverflow},
		{name: "context too large with a general status", err: wrap(&fantasy.ProviderError{StatusCode: 400, Message: "maximum context length is 8192 tokens"}), want: kit.ErrContextOverflow},
		{name: "authentication with no status", err: wrap(&fantasy.ProviderError{AuthError: true, Message: "log in again"}), want: kit.ErrAuth},
		{name: "a temporary failure with no status", err: wrap(&fantasy.ProviderError{TransientError: true, Message: "try again"}), want: kit.ErrProviderUnavailable},
		// An error in a stream has no status. The flag for a temporary
		// failure is set for a rate limit too, so the name of the failure
		// comes first.
		{name: "rate limit in a stream", err: wrap(&fantasy.ProviderError{ErrorType: "rate_limit_error", TransientError: true, Title: "rate limit exceeded", Message: "slow down"}), want: kit.ErrRateLimit},
		{name: "rate limit by the name of the failure", err: wrap(&fantasy.ProviderError{ErrorType: "RESOURCE_EXHAUSTED", Message: "quota"}), want: kit.ErrRateLimit},
		{name: "overload in a stream", err: wrap(&fantasy.ProviderError{ErrorType: "overloaded_error", TransientError: true, Title: "provider overloaded", Message: "request req_4291"}), want: kit.ErrProviderUnavailable},
		{name: "a provider error with no status", err: wrap(&fantasy.ProviderError{Message: "rate limit reached"}), want: kit.ErrRateLimit},
		{name: "a provider error that says nothing", err: wrap(&fantasy.ProviderError{StatusCode: 418, Message: "teapot"})},
		// The text has a number or a word that a different class has. The
		// status says what the failure is.
		{name: "server failure with a number in the request ID", err: wrap(&fantasy.ProviderError{StatusCode: 503, Message: "upstream failed, request req_4291"}), want: kit.ErrProviderUnavailable},
		{name: "server failure with a status in the text", err: wrap(&fantasy.ProviderError{StatusCode: 500, Message: "the worker got status 401 from storage"}), want: kit.ErrProviderUnavailable},
		{name: "rate limit with a word of a different class", err: wrap(&fantasy.ProviderError{StatusCode: 429, Message: "authentication service is slow"}), want: kit.ErrRateLimit},
		{name: "request refused with a word of a different class", err: wrap(&fantasy.ProviderError{StatusCode: 400, Message: "the field timeout is not correct"}), want: kit.ErrInvalidRequest},
		{name: "request refused with a number of a different class", err: wrap(&fantasy.ProviderError{StatusCode: 422, Message: "max_tokens must be less than 4290"}), want: kit.ErrInvalidRequest},
		{name: "a key that is not correct with a general status", err: wrap(&fantasy.ProviderError{StatusCode: 400, Message: "invalid api key"}), want: kit.ErrAuth},
		{name: "no answer from the provider", err: wrap(&url.Error{Op: "Post", URL: "https://api.example.com/v1", Err: errors.New("connection refused")}), want: kit.ErrProviderUnavailable},
		{name: "no connection", err: wrap(&net.OpError{Op: "dial", Net: "tcp", Err: errors.New("no route to host")}), want: kit.ErrProviderUnavailable},

		// Local errors. Each text has words that a provider error can have.
		{name: "cancelled by an extension", err: errors.New("waiting for job 429")},
		{name: "local text with a timeout", err: errors.New("timeout of the review, status 401, unexpected eof")},
		{name: "nothing to compact", err: errors.New("cannot compact: need at least 2 messages")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := compactError(tt.err)
			for _, class := range classes {
				if has, want := errors.Is(got, class), class == tt.want; has != want {
					t.Errorf("errors.Is(%v) = %v, want %v", class, has, want)
				}
			}
			// The transcript shows the error: its text must not change,
			// and its chain must stay.
			if got.Error() != tt.err.Error() {
				t.Errorf("text = %q, want %q", got.Error(), tt.err.Error())
			}
			if !errors.Is(got, tt.err) {
				t.Errorf("the chain of the error is lost")
			}
		})
	}
	if compactError(nil) != nil {
		t.Errorf("no error got a class")
	}
}
