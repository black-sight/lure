// Package fault contains public error codes. Internal errors and submitted values
// must never be rendered in responses, logs, or command output.
package fault

import "errors"

type Error string

func (e Error) Error() string { return string(e) }

const (
	Invalid       Error = "invalid_request"
	Unauthorized  Error = "authentication_required"
	Forbidden     Error = "access_denied"
	NotFound      Error = "not_found"
	Unavailable   Error = "service_unavailable"
	Configuration Error = "invalid_local_configuration"
	Conflict      Error = "state_changed"
)

func Code(err error) Error {
	var public Error
	if errors.As(err, &public) {
		return public
	}
	return Unavailable
}
