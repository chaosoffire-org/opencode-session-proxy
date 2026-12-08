package resolve

import (
	"testing"

	"github.com/chaosoffire-org/opencode-session-proxy/internal/session"
)

func TestParseMode(t *testing.T) {
	cases := map[string]Mode{
		"auto":   ModeAuto,
		"AUTO":   ModeAuto,
		" auto ": ModeAuto,
		"client": ModeClient,
		"Client": ModeClient,
	}
	for input, want := range cases {
		got, err := ParseMode(input)
		if err != nil {
			t.Fatalf("ParseMode(%q): %v", input, err)
		}
		if got != want {
			t.Fatalf("ParseMode(%q) = %d, want %d", input, got, want)
		}
	}
	for _, input := range []string{"", "prompt", "header", "header-only", "magic"} {
		if _, err := ParseMode(input); err == nil {
			t.Fatalf("ParseMode(%q) expected an error", input)
		}
	}
}

func TestModeString(t *testing.T) {
	if got := ModeAuto.String(); got != "auto" {
		t.Fatalf("ModeAuto.String() = %q", got)
	}
	if got := ModeClient.String(); got != "client" {
		t.Fatalf("ModeClient.String() = %q", got)
	}
	if got := Mode(99).String(); got != "unknown" {
		t.Fatalf("Mode(99).String() = %q", got)
	}
}

func TestDecideClientWinsWithoutBodyRead(t *testing.T) {
	calls := 0
	readBody := func() ([]byte, bool) {
		calls++
		return []byte(`{"messages":[{"role":"user","content":"hello"}]}`), true
	}
	decision := Decide(ModeAuto, session.ID("client-session"), readBody)
	if calls != 0 {
		t.Fatalf("body reader called %d times, want 0", calls)
	}
	if decision.ID != "client-session" {
		t.Fatalf("ID = %q, want client-session", decision.ID)
	}
	if decision.Source != SourceClient {
		t.Fatalf("Source = %q, want %q", decision.Source, SourceClient)
	}
	if decision.Inject || decision.NormalizeUserAgent {
		t.Fatalf("client decision = %+v, want no injection or UA rewrite", decision)
	}
}

func TestDecideClientWinsInClientMode(t *testing.T) {
	calls := 0
	readBody := func() ([]byte, bool) {
		calls++
		return []byte(`{"messages":[{"role":"user","content":"hello"}]}`), true
	}
	decision := Decide(ModeClient, session.ID("native"), readBody)
	if calls != 0 {
		t.Fatalf("body reader called %d times, want 0", calls)
	}
	if decision.ID != "native" || decision.Source != SourceClient {
		t.Fatalf("decision = %+v, want native client session", decision)
	}
}

func TestDecideClientModeNeverDerives(t *testing.T) {
	calls := 0
	readBody := func() ([]byte, bool) {
		calls++
		return []byte(`{"messages":[{"role":"user","content":"hello"}]}`), true
	}
	decision := Decide(ModeClient, "", readBody)
	if calls != 0 {
		t.Fatalf("body reader called %d times, want 0", calls)
	}
	if decision.ID != session.FallbackID {
		t.Fatalf("ID = %q, want fallback", decision.ID)
	}
	if decision.Source != SourceFallback {
		t.Fatalf("Source = %q, want %q", decision.Source, SourceFallback)
	}
	if !decision.Inject || decision.NormalizeUserAgent {
		t.Fatalf("fallback decision = %+v, want inject without UA rewrite", decision)
	}
}

func TestDecideDerived(t *testing.T) {
	calls := 0
	readBody := func() ([]byte, bool) {
		calls++
		return []byte(`{"model":"gpt-4o","messages":[{"role":"system","content":"You are a coding agent."},{"role":"user","content":"Fix the failing test."}]}`), true
	}
	decision := Decide(ModeAuto, "", readBody)
	if calls != 1 {
		t.Fatalf("body reader called %d times, want 1", calls)
	}
	if decision.ID != "ses_452e7da8bfca1JwFxu9eME0XF1" {
		t.Fatalf("ID = %q, want the chat golden ID", decision.ID)
	}
	if decision.Source != SourceDerived {
		t.Fatalf("Source = %q, want %q", decision.Source, SourceDerived)
	}
	if !decision.Inject || !decision.NormalizeUserAgent {
		t.Fatalf("derived decision = %+v, want injection and UA rewrite", decision)
	}
}

func TestDecideFallbackOnUnrecognisedBody(t *testing.T) {
	decision := Decide(ModeAuto, "", func() ([]byte, bool) {
		return []byte(`{"foo":"bar"}`), true
	})
	if decision.ID != session.FallbackID {
		t.Fatalf("ID = %q, want fallback", decision.ID)
	}
	if decision.Source != SourceFallback || !decision.Inject || decision.NormalizeUserAgent {
		t.Fatalf("decision = %+v, want fallback injection without UA rewrite", decision)
	}
}

func TestDecideFallbackWhenReaderFails(t *testing.T) {
	calls := 0
	decision := Decide(ModeAuto, "", func() ([]byte, bool) {
		calls++
		return nil, false
	})
	if calls != 1 {
		t.Fatalf("body reader called %d times, want 1", calls)
	}
	if decision.ID != session.FallbackID || decision.Source != SourceFallback {
		t.Fatalf("decision = %+v, want fallback", decision)
	}
}

func TestDecideNilReader(t *testing.T) {
	decision := Decide(ModeAuto, "", nil)
	if decision.ID != session.FallbackID || decision.Source != SourceFallback {
		t.Fatalf("decision = %+v, want fallback", decision)
	}
}

func TestDecideAcceptsArbitraryClientValue(t *testing.T) {
	decision := Decide(ModeAuto, session.ID("not-a-ses-shaped-id"), nil)
	if decision.ID != "not-a-ses-shaped-id" || decision.Source != SourceClient {
		t.Fatalf("decision = %+v, want arbitrary client value preserved", decision)
	}
}
