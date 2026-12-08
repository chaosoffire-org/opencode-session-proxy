// Package resolve decides which session ID a request should carry.
//
// It is pure policy: no HTTP, no body reading of its own. A client-supplied
// session always wins without touching the body; otherwise the policy derives
// from a stateless conversation or falls back to a fixed ID.
package resolve

import (
	"fmt"
	"strings"

	"github.com/chaosoffire-org/opencode-session-proxy/internal/conversation"
	"github.com/chaosoffire-org/opencode-session-proxy/internal/session"
)

// Mode selects how aggressively the proxy resolves a session.
type Mode uint8

const (
	// ModeAuto uses the client session, then a derived ID, then the fallback.
	ModeAuto Mode = iota
	// ModeClient never derives from the body. It uses the client session,
	// then the fallback.
	ModeClient
)

// String returns the configuration name of the mode.
func (m Mode) String() string {
	switch m {
	case ModeAuto:
		return "auto"
	case ModeClient:
		return "client"
	default:
		return "unknown"
	}
}

// ParseMode parses SESSION_SOURCE-style values. Only "auto" and "client" are
// accepted; the historical aliases are gone.
func ParseMode(value string) (Mode, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "auto":
		return ModeAuto, nil
	case "client":
		return ModeClient, nil
	default:
		return 0, fmt.Errorf("invalid session source %q (want auto or client)", value)
	}
}

// Source describes where a decision's ID came from. It is also the value
// logged as session_source.
type Source string

const (
	// SourceClient means the client sent a non-empty session header.
	SourceClient Source = "client_header"
	// SourceDerived means the ID was derived from a conversation prefix.
	SourceDerived Source = "derived"
	// SourceFallback means no client session and no derivable body.
	SourceFallback Source = "fallback"
)

// Decision is the resolved session policy for one request.
type Decision struct {
	ID                 session.ID
	Source             Source
	Inject             bool
	NormalizeUserAgent bool
}

// BodyReader returns the request body if it may be inspected. It must be
// called at most once. ok=false means the body is unavailable (too large,
// encoded, unreadable, or absent) and the body must not be derived from.
type BodyReader func() ([]byte, bool)

// Decide resolves a session. A non-empty client ID always wins and the body
// reader is not called. ModeClient never derives. Otherwise the reader is
// called once and the body either yields a derived ID or the fixed fallback.
func Decide(mode Mode, clientID session.ID, readBody BodyReader) Decision {
	if clientID != "" {
		return Decision{ID: clientID, Source: SourceClient}
	}
	if mode != ModeClient && readBody != nil {
		if body, ok := readBody(); ok {
			if prefix, ok := conversation.Extract(body); ok {
				return Decision{
					ID:                 session.Derive(prefix.Canonical),
					Source:             SourceDerived,
					Inject:             true,
					NormalizeUserAgent: true,
				}
			}
		}
	}
	return Decision{
		ID:     session.FallbackID,
		Source: SourceFallback,
		Inject: true,
	}
}
