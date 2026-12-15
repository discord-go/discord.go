package gateway

import "errors"

var (
	ErrReconnectRequested = errors.New("reconnect requested by gateway")
	// ErrInvalidSession means the current session cannot be resumed and the
	// client must reset its session state and identify again.
	ErrInvalidSession = errors.New("invalid session")
	// ErrInvalidSessionResumable is returned for an INVALID_SESSION dispatch
	// whose data flag reports that the session is still resumable. The client
	// keeps its session state and reconnects with RESUME.
	ErrInvalidSessionResumable = errors.New("invalid session (resumable)")
	ErrFatalClose              = errors.New("fatal close code received")
)
