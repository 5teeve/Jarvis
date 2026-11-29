// Package fail carries errors that the HTTP API can show to the operator.
package fail

import "errors"

// Error is a known, user-facing failure. Message is French and safe to return
// as-is. Err, when set, is the underlying cause and must not be shown raw.
type Error struct {
	Status  int
	Code    string
	Message string
	Err     error
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Err != nil {
		return e.Message + ": " + e.Err.Error()
	}
	return e.Message
}

func (e *Error) Unwrap() error { return e.Err }

// New builds an error with no underlying cause.
func New(status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

// Wrap builds an error that keeps a cause for the logs.
func Wrap(status int, code, message string, err error) *Error {
	return &Error{Status: status, Code: code, Message: message, Err: err}
}

// As finds a *Error in the chain.
func As(err error) (*Error, bool) {
	var fe *Error
	if errors.As(err, &fe) {
		return fe, true
	}
	return nil, false
}

// Public returns the message meant for the operator.
func Public(err error) string {
	if fe, ok := As(err); ok {
		return fe.Message
	}
	return "Erreur interne."
}
