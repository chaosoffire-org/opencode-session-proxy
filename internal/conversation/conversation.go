// Package conversation extracts the conversation prefix that identifies a
// stateless inference request.
//
// It is pure JSON handling: no HTTP, no hashing, no logging. The canonical
// bytes it returns are hashed by the session package. The contract is
// intentionally frozen: the ordering of the canonical fields and the use of
// encoding/json round-trips of any values (float64 numbers, HTML escaping,
// sorted map keys) must never change, or every derived session ID drifts.
package conversation

import (
	"encoding/json"
	"strings"
)

// Protocol names a supported request-body shape.
type Protocol string

const (
	// ProtocolOpenAIChat is an OpenAI Chat Completions body with top-level
	// messages.
	ProtocolOpenAIChat Protocol = "openai-chat-completions"
	// ProtocolOpenAIResponses is an OpenAI Responses body with instructions
	// and input.
	ProtocolOpenAIResponses Protocol = "openai-responses"
	// ProtocolAnthropic is an Anthropic Messages body with top-level system
	// and messages.
	ProtocolAnthropic Protocol = "anthropic-messages"
	// ProtocolGemini is a Gemini generateContent body with contents.
	ProtocolGemini Protocol = "gemini-generate-content"
)

// Prefix is the canonical conversation prefix and the shape it came from.
type Prefix struct {
	Protocol  Protocol
	Canonical []byte
}

// document is the raw envelope of a request body. Unknown top-level fields are
// ignored; nested values are preserved inside the message raw messages so they
// are hashed exactly as the client sent them (after the encoding/json
// round-trip that canonicalizes map key order).
type document struct {
	System                 json.RawMessage `json:"system"`
	Instructions           json.RawMessage `json:"instructions"`
	Messages               json.RawMessage `json:"messages"`
	Input                  json.RawMessage `json:"input"`
	Contents               json.RawMessage `json:"contents"`
	SystemInstruction      json.RawMessage `json:"systemInstruction"`
	SystemInstructionSnake json.RawMessage `json:"system_instruction"`
	Store                  json.RawMessage `json:"store"`
	PreviousResponseID     json.RawMessage `json:"previous_response_id"`
	Conversation           json.RawMessage `json:"conversation"`
	CachedContent          json.RawMessage `json:"cachedContent"`
	CachedContentSnake     json.RawMessage `json:"cached_content"`
}

// messagesShape is the frozen canonical form for messages-style bodies
// (OpenAI Chat Completions, OpenAI Responses input, Anthropic Messages). Field
// order is part of the hash contract.
type messagesShape struct {
	System       any   `json:"system,omitempty"`
	Instructions any   `json:"instructions,omitempty"`
	Messages     []any `json:"messages,omitempty"`
}

// geminiShape is the frozen canonical form for Gemini bodies. The
// system_instruction tag and the Contents-before-SystemInstruction order are
// part of the hash contract.
type geminiShape struct {
	Contents          []any `json:"contents,omitempty"`
	SystemInstruction any   `json:"system_instruction,omitempty"`
}

// extractor is the single polymorphic seam in the proxy: the ordered table of
// body shapes below. Each extractor returns false when the shape does not
// match so the next one can be tried.
type extractor func(*document) (Prefix, bool)

// extractors is ordered. Messages-style bodies win over Responses input, which
// wins over Gemini contents, matching the historical resolution order.
var extractors = [...]extractor{
	extractMessages,
	extractResponsesInput,
	extractGeminiContents,
}

// Extract returns the canonical conversation prefix of a stateless request
// body. It returns false for invalid JSON, non-object top-level values, bodies
// that refer to server-side state, and bodies without a non-empty conversation
// prefix.
func Extract(body []byte) (Prefix, bool) {
	var doc document
	if err := json.Unmarshal(body, &doc); err != nil {
		return Prefix{}, false
	}
	if doc.hasServerState() {
		return Prefix{}, false
	}
	// Preserve the historical contract: an undecodable system or instructions
	// value makes the body unusable even if another shape could parse it.
	if _, ok := decodeOptional(doc.System); !ok {
		return Prefix{}, false
	}
	if _, ok := decodeOptional(doc.Instructions); !ok {
		return Prefix{}, false
	}
	for _, extract := range extractors {
		if prefix, ok := extract(&doc); ok {
			return prefix, true
		}
	}
	return Prefix{}, false
}

func extractMessages(doc *document) (Prefix, bool) {
	messages := messagePrefix(doc.Messages)
	if len(messages) == 0 {
		return Prefix{}, false
	}
	system, _ := decodeOptional(doc.System)
	instructions, _ := decodeOptional(doc.Instructions)
	canonical, err := json.Marshal(messagesShape{
		System:       system,
		Instructions: instructions,
		Messages:     messages,
	})
	if err != nil {
		return Prefix{}, false
	}
	protocol := ProtocolOpenAIChat
	if rawPresent(doc.System) {
		// A top-level system is the Anthropic Messages shape; OpenAI Chat
		// carries its system prompt as a message instead.
		protocol = ProtocolAnthropic
	}
	return Prefix{Protocol: protocol, Canonical: canonical}, true
}

func extractResponsesInput(doc *document) (Prefix, bool) {
	messages := messagePrefix(doc.Input)
	if len(messages) == 0 {
		if input, ok := inputString(doc.Input); ok {
			messages = []any{map[string]any{"role": "user", "content": input}}
		}
	}
	if len(messages) == 0 {
		return Prefix{}, false
	}
	system, _ := decodeOptional(doc.System)
	instructions, _ := decodeOptional(doc.Instructions)
	canonical, err := json.Marshal(messagesShape{
		System:       system,
		Instructions: instructions,
		Messages:     messages,
	})
	if err != nil {
		return Prefix{}, false
	}
	return Prefix{Protocol: ProtocolOpenAIResponses, Canonical: canonical}, true
}

func extractGeminiContents(doc *document) (Prefix, bool) {
	rawSystem := doc.SystemInstruction
	if len(rawSystem) == 0 || string(rawSystem) == "null" {
		rawSystem = doc.SystemInstructionSnake
	}
	system, ok := decodeOptional(rawSystem)
	if !ok {
		return Prefix{}, false
	}
	contents := messagePrefix(doc.Contents)
	if len(contents) == 0 {
		return Prefix{}, false
	}
	canonical, err := json.Marshal(geminiShape{
		Contents:          contents,
		SystemInstruction: system,
	})
	if err != nil {
		return Prefix{}, false
	}
	return Prefix{Protocol: ProtocolGemini, Canonical: canonical}, true
}

// hasServerState reports whether the body refers to state stored by the
// upstream. OpenCode does not store conversations: it rejects these requests,
// and the proxy must not invent a derived session for them.
func (doc *document) hasServerState() bool {
	return rawNonEmpty(doc.Store) ||
		rawNonEmpty(doc.PreviousResponseID) ||
		rawNonEmpty(doc.Conversation) ||
		rawNonEmpty(doc.CachedContent) ||
		rawNonEmpty(doc.CachedContentSnake)
}

func rawNonEmpty(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return false
	}
	switch v := value.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(v) != ""
	case bool:
		return v
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	default:
		return true
	}
}

func rawPresent(raw json.RawMessage) bool {
	return len(raw) > 0 && string(raw) != "null"
}

func decodeOptional(raw json.RawMessage) (any, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, true
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, false
	}
	return value, true
}

// messagePrefix returns every message before the first assistant turn. Gemini
// names that turn "model"; the OpenAI and Anthropic shapes use "assistant".
func messagePrefix(raw json.RawMessage) []any {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}

	var rawMessages []json.RawMessage
	if err := json.Unmarshal(raw, &rawMessages); err != nil {
		return nil
	}

	prefix := make([]any, 0, len(rawMessages))
	for _, rawMessage := range rawMessages {
		var meta struct {
			Role string `json:"role"`
		}
		if err := json.Unmarshal(rawMessage, &meta); err != nil {
			return nil
		}
		if strings.EqualFold(meta.Role, "assistant") || strings.EqualFold(meta.Role, "model") {
			break
		}
		var message any
		if err := json.Unmarshal(rawMessage, &message); err != nil {
			return nil
		}
		prefix = append(prefix, message)
	}
	return prefix
}

func inputString(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", false
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", false
	}
	if strings.TrimSpace(value) == "" {
		return "", false
	}
	return value, true
}
