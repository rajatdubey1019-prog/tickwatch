// Package apierr carries an HTTP status with an error message meant for API clients.
package apierr

import (
	"errors"
	"fmt"
	"net/http"
)

// Error is an error whose message is safe and useful to show to API clients.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

// BadRequest is a 400: the message says exactly what to fix.
func BadRequest(format string, a ...any) error {
	return &Error{Status: http.StatusBadRequest, Message: fmt.Sprintf(format, a...)}
}

// NotFound is a 404.
func NotFound(format string, a ...any) error {
	return &Error{Status: http.StatusNotFound, Message: fmt.Sprintf(format, a...)}
}

// Upstream is a 502: the market data API failed.
func Upstream(format string, a ...any) error {
	return &Error{Status: http.StatusBadGateway, Message: fmt.Sprintf(format, a...)}
}

// Status maps err to an HTTP status and a client message.
func Status(err error) (int, string) {
	var e *Error
	if errors.As(err, &e) {
		return e.Status, e.Message
	}
	return http.StatusInternalServerError, "internal error"
}
