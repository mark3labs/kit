package app

import (
	"errors"
	"net"
	"net/http"
	"net/url"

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
// meaning. Then comes the class that the SDK finds for the same error in a
// turn: a provider can tell a full context window with a status 400 and a
// text. A general status comes last.
func providerErrorClass(err error, providerErr *fantasy.ProviderError) error {
	switch code := providerErr.StatusCode; {
	case providerErr.IsContextTooLarge(), code == http.StatusRequestEntityTooLarge:
		return kit.ErrContextOverflow
	case code == http.StatusTooManyRequests:
		return kit.ErrRateLimit
	case providerErr.AuthError, code == http.StatusUnauthorized, code == http.StatusForbidden:
		return kit.ErrAuth
	}
	classified := kit.ClassifyProviderError(err)
	for _, class := range []error{
		kit.ErrContextOverflow, kit.ErrRateLimit, kit.ErrAuth,
		kit.ErrProviderUnavailable, kit.ErrInvalidRequest,
	} {
		if errors.Is(classified, class) {
			return class
		}
	}
	switch code := providerErr.StatusCode; {
	case providerErr.TransientError, code >= http.StatusInternalServerError:
		return kit.ErrProviderUnavailable
	case code == http.StatusBadRequest, code == http.StatusUnprocessableEntity:
		return kit.ErrInvalidRequest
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
