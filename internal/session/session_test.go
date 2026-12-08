package session

import (
	"regexp"
	"testing"
)

var idPattern = regexp.MustCompile(`^ses_[0-9a-f]{12}[0-9A-Za-z]{14}$`)

func TestDeriveDeterministic(t *testing.T) {
	first := Derive([]byte(`{"messages":[{"role":"user","content":"hello"}]}`))
	second := Derive([]byte(`{"messages":[{"role":"user","content":"hello"}]}`))
	if first != second {
		t.Fatalf("Derive is not deterministic: %q != %q", first, second)
	}
	other := Derive([]byte(`{"messages":[{"role":"user","content":"goodbye"}]}`))
	if first == other {
		t.Fatalf("different prefixes produced the same ID: %q", first)
	}
}

func TestDeriveFormat(t *testing.T) {
	for _, input := range [][]byte{
		nil,
		[]byte(""),
		[]byte("x"),
		[]byte(`{"messages":[]}`),
		[]byte("a very long canonical conversation prefix that should still hash cleanly"),
	} {
		id := Derive(input)
		if !idPattern.MatchString(string(id)) {
			t.Fatalf("Derive(%q) = %q, want ses_<12 hex><14 base62>", input, id)
		}
	}
}

func TestFallbackID(t *testing.T) {
	if FallbackID != "ses_00000000000000000000000000" {
		t.Fatalf("FallbackID = %q", FallbackID)
	}
	if !idPattern.MatchString(string(FallbackID)) {
		t.Fatalf("FallbackID %q does not match the OpenCode shape", FallbackID)
	}
}

func TestGoldenIDs(t *testing.T) {
	cases := []struct {
		name      string
		canonical string
		want      ID
	}{
		{
			name:      "chat",
			canonical: `{"messages":[{"content":"You are a coding agent.","role":"system"},{"content":"Fix the failing test.","role":"user"}]}`,
			want:      "ses_452e7da8bfca1JwFxu9eME0XF1",
		},
		{
			name:      "anthropic",
			canonical: `{"system":"You are a coding agent.","messages":[{"content":"Fix the failing test.","role":"user"}]}`,
			want:      "ses_d58082dd8b0a5uGQpL9trnQP1k",
		},
		{
			name:      "responses",
			canonical: `{"instructions":"You are a coding agent.","messages":[{"content":"Fix the failing test.","role":"user"}]}`,
			want:      "ses_4eb7c1b0b69f31DlyjmKTFTqOH",
		},
		{
			name:      "gemini",
			canonical: `{"contents":[{"parts":[{"text":"Fix the failing test."}],"role":"user"}],"system_instruction":{"parts":[{"text":"You are a coding agent."}]}}`,
			want:      "ses_fc2df7c221e65tmm2QjnoFEsiZ",
		},
		{
			name:      "html and number",
			canonical: `{"messages":[{"content":"\u003cb\u003e\u0026 1e2","role":"user"}]}`,
			want:      "ses_498dc3d2abd62qhcVvuIrwtqpb",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Derive([]byte(tc.canonical)); got != tc.want {
				t.Fatalf("Derive(%s) = %s, want %s", tc.name, got, tc.want)
			}
		})
	}
}

func FuzzDerive(f *testing.F) {
	f.Add([]byte(nil))
	f.Add([]byte(""))
	f.Add([]byte("hello"))
	f.Add([]byte(`{"messages":[{"role":"user","content":"hello"}]}`))
	f.Add([]byte(`{"contents":[{"role":"model","parts":[]}],"system_instruction":null}`))

	f.Fuzz(func(t *testing.T, data []byte) {
		id := Derive(data)
		if !idPattern.MatchString(string(id)) {
			t.Fatalf("Derive(%q) = %q, want ses_<12 hex><14 base62>", data, id)
		}
		if again := Derive(data); again != id {
			t.Fatalf("Derive is not deterministic: %q != %q", id, again)
		}
	})
}
