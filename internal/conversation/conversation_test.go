package conversation

import (
	"encoding/json"
	"testing"
)

func mustExtract(t *testing.T, body string) Prefix {
	t.Helper()
	prefix, ok := Extract([]byte(body))
	if !ok {
		t.Fatalf("Extract(%s) failed", body)
	}
	return prefix
}

func TestExtractGoldenCanonical(t *testing.T) {
	cases := []struct {
		name      string
		body      string
		protocol  Protocol
		canonical string
	}{
		{
			name:      "chat",
			body:      `{"model":"gpt-4o","messages":[{"role":"system","content":"You are a coding agent."},{"role":"user","content":"Fix the failing test."}]}`,
			protocol:  ProtocolOpenAIChat,
			canonical: `{"messages":[{"content":"You are a coding agent.","role":"system"},{"content":"Fix the failing test.","role":"user"}]}`,
		},
		{
			name:      "chat turn 2",
			body:      `{"model":"gpt-4o","messages":[{"role":"system","content":"You are a coding agent."},{"role":"user","content":"Fix the failing test."},{"role":"assistant","content":"Working."},{"role":"user","content":"Continue."}]}`,
			protocol:  ProtocolOpenAIChat,
			canonical: `{"messages":[{"content":"You are a coding agent.","role":"system"},{"content":"Fix the failing test.","role":"user"}]}`,
		},
		{
			name:      "anthropic",
			body:      `{"model":"claude-sonnet-4-5","max_tokens":1024,"system":"You are a coding agent.","messages":[{"role":"user","content":"Fix the failing test."}]}`,
			protocol:  ProtocolAnthropic,
			canonical: `{"system":"You are a coding agent.","messages":[{"content":"Fix the failing test.","role":"user"}]}`,
		},
		{
			name:      "responses string",
			body:      `{"model":"gpt-5","instructions":"You are a coding agent.","input":"Fix the failing test."}`,
			protocol:  ProtocolOpenAIResponses,
			canonical: `{"instructions":"You are a coding agent.","messages":[{"content":"Fix the failing test.","role":"user"}]}`,
		},
		{
			name:      "responses array",
			body:      `{"model":"gpt-5","instructions":"You are a coding agent.","input":[{"role":"user","content":"Fix the failing test."}]}`,
			protocol:  ProtocolOpenAIResponses,
			canonical: `{"instructions":"You are a coding agent.","messages":[{"content":"Fix the failing test.","role":"user"}]}`,
		},
		{
			name:      "gemini",
			body:      `{"model":"gemini-4-argon","systemInstruction":{"parts":[{"text":"You are a coding agent."}]},"contents":[{"role":"user","parts":[{"text":"Fix the failing test."}]}]}`,
			protocol:  ProtocolGemini,
			canonical: `{"contents":[{"parts":[{"text":"Fix the failing test."}],"role":"user"}],"system_instruction":{"parts":[{"text":"You are a coding agent."}]}}`,
		},
		{
			name:      "gemini turn 2",
			body:      `{"model":"gemini-4-argon","systemInstruction":{"parts":[{"text":"You are a coding agent."}]},"contents":[{"role":"user","parts":[{"text":"Fix the failing test."}]},{"role":"model","parts":[{"text":"Working."}]},{"role":"user","parts":[{"text":"Continue."}]}]}`,
			protocol:  ProtocolGemini,
			canonical: `{"contents":[{"parts":[{"text":"Fix the failing test."}],"role":"user"}],"system_instruction":{"parts":[{"text":"You are a coding agent."}]}}`,
		},
		{
			name:      "html and number",
			body:      `{"messages":[{"role":"user","content":"<b>& 1e2"}]}`,
			protocol:  ProtocolOpenAIChat,
			canonical: `{"messages":[{"content":"\u003cb\u003e\u0026 1e2","role":"user"}]}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prefix := mustExtract(t, tc.body)
			if prefix.Protocol != tc.protocol {
				t.Fatalf("protocol = %q, want %q", prefix.Protocol, tc.protocol)
			}
			if got := string(prefix.Canonical); got != tc.canonical {
				t.Fatalf("canonical:\n got: %s\nwant: %s", got, tc.canonical)
			}
		})
	}
}

func TestExtractCanonicalizesMapKeyOrder(t *testing.T) {
	first := mustExtract(t, `{"messages":[{"content":"hello","role":"user"}]}`)
	second := mustExtract(t, `{"messages":[{"role":"user","content":"hello"}]}`)
	if string(first.Canonical) != string(second.Canonical) {
		t.Fatalf("key order changed canonical bytes:\n%s\n%s", first.Canonical, second.Canonical)
	}
}

func TestExtractStableAcrossTurns(t *testing.T) {
	cases := []struct {
		name   string
		first  string
		second string
	}{
		{
			name:   "messages",
			first:  `{"messages":[{"role":"user","content":"hello"}]}`,
			second: `{"messages":[{"role":"user","content":"hello"},{"role":"assistant","content":"hi"},{"role":"user","content":"again"}]}`,
		},
		{
			name:   "responses",
			first:  `{"input":[{"role":"user","content":"hello"}]}`,
			second: `{"input":[{"role":"user","content":"hello"},{"role":"assistant","content":"hi"},{"role":"user","content":"again"}]}`,
		},
		{
			name:   "gemini",
			first:  `{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`,
			second: `{"contents":[{"role":"user","parts":[{"text":"hello"}]},{"role":"model","parts":[{"text":"hi"}]},{"role":"user","parts":[{"text":"again"}]}]}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			first := mustExtract(t, tc.first)
			second := mustExtract(t, tc.second)
			if string(first.Canonical) != string(second.Canonical) {
				t.Fatalf("later turns changed the prefix:\n%s\n%s", first.Canonical, second.Canonical)
			}
		})
	}
}

func TestExtractAssistantContentDoesNotChangePrefix(t *testing.T) {
	first := mustExtract(t, `{"messages":[{"role":"user","content":"hello"},{"role":"assistant","content":"one"}]}`)
	second := mustExtract(t, `{"messages":[{"role":"user","content":"hello"},{"role":"assistant","content":"two"},{"role":"user","content":"follow up"}]}`)
	if string(first.Canonical) != string(second.Canonical) {
		t.Fatalf("assistant content changed the prefix:\n%s\n%s", first.Canonical, second.Canonical)
	}
}

func TestExtractPrefixChanges(t *testing.T) {
	base := mustExtract(t, `{"system":"sys","messages":[{"role":"user","content":"hello"}]}`)
	cases := []string{
		`{"system":"other","messages":[{"role":"user","content":"hello"}]}`,
		`{"system":"sys","messages":[{"role":"user","content":"goodbye"}]}`,
		`{"system":"sys","messages":[{"role":"user","content":[{"type":"text","text":"hello"}]}]}`,
	}
	for _, body := range cases {
		if got := mustExtract(t, body); string(got.Canonical) == string(base.Canonical) {
			t.Fatalf("prefix did not change for %s", body)
		}
	}
}

func TestExtractAnthropicContentBlocks(t *testing.T) {
	first := mustExtract(t, `{"system":[{"type":"text","text":"sys a"}],"messages":[{"role":"user","content":"hello"}]}`)
	if got, want := string(first.Canonical), `{"system":[{"text":"sys a","type":"text"}],"messages":[{"content":"hello","role":"user"}]}`; got != want {
		t.Fatalf("canonical = %s, want %s", got, want)
	}
	second := mustExtract(t, `{"system":[{"type":"text","text":"sys b"}],"messages":[{"role":"user","content":"hello"}]}`)
	if string(first.Canonical) == string(second.Canonical) {
		t.Fatal("different Anthropic system blocks produced the same prefix")
	}

	turnOne := mustExtract(t, `{"system":"sys","messages":[{"role":"user","content":[{"type":"text","text":"hello"}]}]}`)
	turnTwo := mustExtract(t, `{"system":"sys","messages":[{"role":"user","content":[{"type":"text","text":"hello"}]},{"role":"assistant","content":[{"type":"text","text":"working"}]},{"role":"user","content":[{"type":"text","text":"continue"}]}]}`)
	if string(turnOne.Canonical) != string(turnTwo.Canonical) {
		t.Fatalf("Anthropic turns changed the prefix:\n%s\n%s", turnOne.Canonical, turnTwo.Canonical)
	}
}

func TestExtractIncludesSystemAndInstructionsInOrder(t *testing.T) {
	prefix := mustExtract(t, `{"system":"sys","instructions":"inst","messages":[{"role":"user","content":"hello"}]}`)
	want := `{"system":"sys","instructions":"inst","messages":[{"content":"hello","role":"user"}]}`
	if got := string(prefix.Canonical); got != want {
		t.Fatalf("canonical = %s, want %s", got, want)
	}
}

func TestExtractIgnoresTopLevelUnknownFields(t *testing.T) {
	first := mustExtract(t, `{"model":"a","temperature":0.5,"messages":[{"role":"user","content":"hello"}]}`)
	second := mustExtract(t, `{"messages":[{"role":"user","content":"hello"}]}`)
	if string(first.Canonical) != string(second.Canonical) {
		t.Fatalf("top-level unknown fields changed the prefix:\n%s\n%s", first.Canonical, second.Canonical)
	}
}

func TestExtractPreservesNestedUnknownFields(t *testing.T) {
	prefix := mustExtract(t, `{"messages":[{"role":"user","content":"hello","name":"alice"}]}`)
	want := `{"messages":[{"content":"hello","name":"alice","role":"user"}]}`
	if got := string(prefix.Canonical); got != want {
		t.Fatalf("canonical = %s, want %s", got, want)
	}
}

func TestExtractMessagesWinOverInput(t *testing.T) {
	prefix := mustExtract(t, `{"messages":[{"role":"user","content":"from messages"}],"input":"from input"}`)
	if prefix.Protocol != ProtocolOpenAIChat {
		t.Fatalf("protocol = %q, want %q", prefix.Protocol, ProtocolOpenAIChat)
	}
	if got, want := string(prefix.Canonical), `{"messages":[{"content":"from messages","role":"user"}]}`; got != want {
		t.Fatalf("canonical = %s, want %s", got, want)
	}
}

func TestExtractEmptyMessagesFallsToInput(t *testing.T) {
	prefix := mustExtract(t, `{"messages":[],"input":"hello"}`)
	if prefix.Protocol != ProtocolOpenAIResponses {
		t.Fatalf("protocol = %q, want %q", prefix.Protocol, ProtocolOpenAIResponses)
	}
	if got, want := string(prefix.Canonical), `{"messages":[{"content":"hello","role":"user"}]}`; got != want {
		t.Fatalf("canonical = %s, want %s", got, want)
	}
}

func TestExtractGeminiRequiresContents(t *testing.T) {
	if prefix, ok := Extract([]byte(`{"systemInstruction":{"parts":[{"text":"sys"}]}}`)); ok {
		t.Fatalf("Gemini body without contents produced %s", prefix.Canonical)
	}
}

func TestExtractGeminiSnakeCaseAndPrecedence(t *testing.T) {
	camel := mustExtract(t, `{"systemInstruction":"camel","contents":[{"role":"user","parts":[{"text":"hello"}]}]}`)
	snake := mustExtract(t, `{"system_instruction":"camel","contents":[{"role":"user","parts":[{"text":"hello"}]}]}`)
	if string(camel.Canonical) != string(snake.Canonical) {
		t.Fatalf("snake case changed the prefix:\n%s\n%s", camel.Canonical, snake.Canonical)
	}

	both := mustExtract(t, `{"systemInstruction":"camel","system_instruction":"snake","contents":[{"role":"user","parts":[{"text":"hello"}]}]}`)
	if got, want := string(both.Canonical), `{"contents":[{"parts":[{"text":"hello"}],"role":"user"}],"system_instruction":"camel"}`; got != want {
		t.Fatalf("camelCase did not win: %s", got)
	}

	nullCamel := mustExtract(t, `{"systemInstruction":null,"system_instruction":"snake","contents":[{"role":"user","parts":[{"text":"hello"}]}]}`)
	if got, want := string(nullCamel.Canonical), `{"contents":[{"parts":[{"text":"hello"}],"role":"user"}],"system_instruction":"snake"}`; got != want {
		t.Fatalf("snake fallback = %s, want %s", got, want)
	}
}

func TestExtractGeminiRoles(t *testing.T) {
	for _, role := range []string{"model", "assistant", "MODEL", "Assistant"} {
		body := `{"contents":[{"role":"user","parts":[{"text":"hello"}]},{"role":"` + role + `","parts":[{"text":"hi"}]},{"role":"user","parts":[{"text":"again"}]}]}`
		prefix := mustExtract(t, body)
		if got, want := string(prefix.Canonical), `{"contents":[{"parts":[{"text":"hello"}],"role":"user"}]}`; got != want {
			t.Fatalf("role %q: canonical = %s, want %s", role, got, want)
		}
	}
}

func TestExtractGeminiMissingRoleIsIncluded(t *testing.T) {
	prefix := mustExtract(t, `{"contents":[{"parts":[{"text":"hello"}]}]}`)
	if got, want := string(prefix.Canonical), `{"contents":[{"parts":[{"text":"hello"}]}]}`; got != want {
		t.Fatalf("canonical = %s, want %s", got, want)
	}
}

func TestExtractNullMessageIsPreserved(t *testing.T) {
	prefix := mustExtract(t, `{"messages":[null]}`)
	if got, want := string(prefix.Canonical), `{"messages":[null]}`; got != want {
		t.Fatalf("canonical = %s, want %s", got, want)
	}
}

func TestExtractServerStateTruthTable(t *testing.T) {
	base := `"messages":[{"role":"user","content":"hi"}]`
	cases := []struct {
		name    string
		body    string
		derived bool
	}{
		{"no marker", `{` + base + `}`, true},
		{"store true", `{` + base + `,"store":true}`, false},
		{"store false", `{` + base + `,"store":false}`, true},
		{"store null", `{` + base + `,"store":null}`, true},
		{"store zero", `{` + base + `,"store":0}`, false},
		{"store empty string", `{` + base + `,"store":""}`, true},
		{"store empty array", `{` + base + `,"store":[]}`, true},
		{"store empty object", `{` + base + `,"store":{}}`, true},
		{"previous response id", `{` + base + `,"previous_response_id":"resp_x"}`, false},
		{"previous response id empty", `{` + base + `,"previous_response_id":""}`, true},
		{"previous response id null", `{` + base + `,"previous_response_id":null}`, true},
		{"conversation string", `{` + base + `,"conversation":"conv_x"}`, false},
		{"conversation empty object", `{` + base + `,"conversation":{}}`, true},
		{"conversation empty array", `{` + base + `,"conversation":[]}`, true},
		{"conversation non-empty array", `{` + base + `,"conversation":["x"]}`, false},
		{"cached content", `{` + base + `,"cachedContent":"cachedContents/x"}`, false},
		{"cached content snake", `{` + base + `,"cached_content":"cachedContents/x"}`, false},
		{"cached content empty", `{` + base + `,"cachedContent":""}`, true},
		{
			"gemini cached content",
			`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"cachedContent":"x"}`,
			false,
		},
		{
			"gemini store",
			`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"store":true}`,
			false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, ok := Extract([]byte(tc.body))
			if ok != tc.derived {
				t.Fatalf("Extract derived = %v, want %v", ok, tc.derived)
			}
		})
	}
}

func TestExtractUnsupportedBodies(t *testing.T) {
	bodies := []string{
		``,
		`not json`,
		`[]`,
		`"string"`,
		`123`,
		`null`,
		`{}`,
		`{"model":"gpt-4o"}`,
		`{"messages":[]}`,
		`{"messages":null}`,
		`{"messages":[{"role":"assistant","content":"hello"}]}`,
		`{"messages":"not an array"}`,
		`{"messages":[1]}`,
		`{"messages":[{"role":1}]}`,
		`{"input":""}`,
		`{"input":"   "}`,
		`{"input":[]}`,
		`{"input":[{"role":"assistant","content":"hi"}]}`,
		`{"system":"sys"}`,
		`{"instructions":"inst"}`,
		`{"contents":[]}`,
		`{"contents":null}`,
		`{"contents":[{"role":"model","parts":[]}]}`,
		`{"system":1e999,"messages":[{"role":"user","content":"hi"}]}`,
		`{"instructions":1e999,"input":"hi"}`,
	}
	for _, body := range bodies {
		if prefix, ok := Extract([]byte(body)); ok {
			t.Fatalf("Extract(%q) unexpectedly produced %s", body, prefix.Canonical)
		}
	}
}

func TestExtractNullAndEmptySystem(t *testing.T) {
	nullSystem := mustExtract(t, `{"system":null,"messages":[{"role":"user","content":"hi"}]}`)
	if got, want := string(nullSystem.Canonical), `{"messages":[{"content":"hi","role":"user"}]}`; got != want {
		t.Fatalf("null system canonical = %s, want %s", got, want)
	}
	emptySystem := mustExtract(t, `{"system":"","messages":[{"role":"user","content":"hi"}]}`)
	if got, want := string(emptySystem.Canonical), `{"system":"","messages":[{"content":"hi","role":"user"}]}`; got != want {
		t.Fatalf("empty system canonical = %s, want %s", got, want)
	}
}

func FuzzExtract(f *testing.F) {
	seeds := []string{
		``,
		`{}`,
		`null`,
		`{"messages":[{"role":"user","content":"hello"}]}`,
		`{"system":"sys","messages":[{"role":"assistant","content":"hi"}]}`,
		`{"instructions":"sys","input":"hello"}`,
		`{"instructions":"sys","input":[{"role":"user","content":"hello"}]}`,
		`{"systemInstruction":{"parts":[{"text":"sys"}]},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
		`{"contents":[{"role":"model","parts":[]}]}`,
		`{"store":true,"messages":[{"role":"user","content":"hi"}]}`,
		`{"messages":[null,{"role":"user","content":"<b>& 1e2"}]}`,
	}
	for _, seed := range seeds {
		f.Add([]byte(seed))
	}

	f.Fuzz(func(t *testing.T, body []byte) {
		prefix, ok := Extract(body)
		if !ok {
			return
		}
		if len(prefix.Canonical) == 0 {
			t.Fatalf("Extract(%q) returned an empty canonical prefix", body)
		}
		if !json.Valid(prefix.Canonical) {
			t.Fatalf("Extract(%q) returned invalid JSON: %s", body, prefix.Canonical)
		}
		switch prefix.Protocol {
		case ProtocolOpenAIChat, ProtocolOpenAIResponses, ProtocolAnthropic, ProtocolGemini:
		default:
			t.Fatalf("Extract(%q) returned unknown protocol %q", body, prefix.Protocol)
		}
		again, ok := Extract(body)
		if !ok || string(again.Canonical) != string(prefix.Canonical) {
			t.Fatalf("Extract is not deterministic for %q", body)
		}
	})
}

func TestExtractGeminiSystemChangesPrefix(t *testing.T) {
	first := mustExtract(t, `{"systemInstruction":{"parts":[{"text":"sys a"}]},"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`)
	second := mustExtract(t, `{"systemInstruction":{"parts":[{"text":"sys b"}]},"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`)
	if string(first.Canonical) == string(second.Canonical) {
		t.Fatalf("different Gemini system instructions produced the same prefix: %s", first.Canonical)
	}
}
