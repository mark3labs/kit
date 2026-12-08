package app

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"

	"charm.land/fantasy"

	kit "github.com/mark3labs/kit/pkg/kit"
)

// compactError returns the error of a compaction as CompactErrorEvent
// carries it: with the class of the failure in its chain when the provider or
// the network made the failure. The text of the error does not change.
//
// The class is given only to an error whose type shows where it comes from.
// A compaction also fails for local reasons, and an extension that cancels
// one gives a reason of its own as the error. The text of such an error says
// nothing about the provider, whatever words or numbers it has.
func compactError(err error) error {
	if providerErr, ok := errors.AsType[*fantasy.ProviderError](err); ok {
		if class := providerErrorClass(err, providerErr); class != nil {
			return classedError{error: err, class: class}
		}
		return err
	}
	// The request did not get an answer from the provider.
	_, noAnswer := errors.AsType[*url.Error](err)
	_, noConnection := errors.AsType[*net.OpError](err)
	if noAnswer || noConnection {
		return classedError{error: err, class: kit.ErrProviderUnavailable}
	}
	return err
}

// providerErrorClass returns the class of an error that has a provider error
// in its chain, or nil.
//
// The typed facts of the answer come first: a status or a flag with only one
// meaning. The text of the answer is read only when they say nothing, with
// the rules that the SDK has for the error of a turn. Those rules look for
// short words and numbers, and an answer can have such a number in the ID of
// a request. So the text does not change the class of a typed fact.
//
// A status 400 or 422 says that the provider refused the request. The text
// can then say more exactly why: providers tell a full context window, or a
// key that is not correct, in this way. It cannot say that the provider is
// not available or that there is a rate limit: the provider answered, and a
// rate limit has its own status.
func providerErrorClass(err error, providerErr *fantasy.ProviderError) error {
	code := providerErr.StatusCode
	switch {
	case providerErr.IsContextTooLarge(), code == http.StatusRequestEntityTooLarge:
		return kit.ErrContextOverflow
	case code == http.StatusTooManyRequests, rateLimitType(providerErr.ErrorType):
		return kit.ErrRateLimit
	case providerErr.AuthError, code == http.StatusUnauthorized, code == http.StatusForbidden:
		return kit.ErrAuth
	case providerErr.TransientError, code >= http.StatusInternalServerError:
		// The rate limit comes before this case: an error in a stream has
		// no status, and the flag for a temporary failure is also set for
		// a rate limit there.
		return kit.ErrProviderUnavailable
	}
	fromText := textClass(err)
	if code == http.StatusBadRequest || code == http.StatusUnprocessableEntity {
		if errors.Is(fromText, kit.ErrContextOverflow) || errors.Is(fromText, kit.ErrAuth) {
			return fromText
		}
		return kit.ErrInvalidRequest
	}
	return fromText
}

// rateLimitType reports whether the name that a provider gives to a failure
// is the name of a rate limit, for example "rate_limit_error",
// "rate_limit_exceeded" or "RESOURCE_EXHAUSTED". The name is a short
// identifier from the answer, not text for a person.
func rateLimitType(errorType string) bool {
	name := strings.ToLower(errorType)
	return strings.Contains(name, "rate_limit") || name == "resource_exhausted"
}

// textClass returns the class that the SDK finds in the text of an error, or
// nil.
func textClass(err error) error {
	classified := kit.ClassifyProviderError(err)
	for _, class := range []error{
		kit.ErrContextOverflow, kit.ErrRateLimit, kit.ErrAuth,
		kit.ErrProviderUnavailable, kit.ErrInvalidRequest,
	} {
		if errors.Is(classified, class) {
			return class
		}
	}
	return nil
}

// classedError adds the class of a failure to an error. It keeps the text of
// the error, and errors.Is finds the class and the chain of the error.
type classedError struct {
	error
	class error
}

func (e classedError) Unwrap() []error { return []error{e.error, e.class} }
