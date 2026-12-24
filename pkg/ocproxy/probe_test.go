package ocproxy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"opencode2api/internal/httpx"
)

var (
	probeSessionPattern = regexp.MustCompile(`^ses_[0-9a-f]{12}[0-9A-Za-z]{14}$`)
	probeProjectPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func readProbePayload(t *testing.T, req *http.Request) map[string]any {
	t.Helper()
	body, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	return payload
}

func TestAnonymousProbeRequestUsesAnonymousShape(t *testing.T) {
	req, err := AnonymousProbeRequest(context.Background(), "https://opencode.ai/inference", "big-pickle")
	if err != nil {
		t.Fatalf("AnonymousProbeRequest: %v", err)
	}
	if req.Method != http.MethodPost {
		t.Errorf("method = %s, want POST", req.Method)
	}
	if got := req.URL.String(); got != "https://opencode.ai/inference/openai/v1/chat/completions" {
		t.Errorf("url = %s", got)
	}
	if got := req.Header.Get("Authorization"); got != "Bearer public" {
		t.Errorf("authorization = %q", got)
	}
	if got := req.Header.Get("User-Agent"); got != httpx.V2UserAgent() {
		t.Errorf("user-agent = %q, want %q", got, httpx.V2UserAgent())
	}
	if got := req.Header.Get("x-opencode-client"); got != "cli" {
		t.Errorf("x-opencode-client = %q", got)
	}
	session := req.Header.Get("x-opencode-session")
	if !probeSessionPattern.MatchString(session) {
		t.Errorf("x-opencode-session = %q, want canonical ses_ shape", session)
	}
	for _, key := range []string{"x-opencode-session-id", "x-session-affinity", "X-Session-Id"} {
		if got := req.Header.Get(key); got != session {
			t.Errorf("%s = %q, want %q", key, got, session)
		}
	}
	if got := req.Header.Get("x-opencode-project"); !probeProjectPattern.MatchString(got) {
		t.Errorf("x-opencode-project = %q, want 40 hex characters", got)
	}
	if got := req.Header.Get("x-opencode-request"); got != "" {
		t.Errorf("x-opencode-request = %q, want none on the v2 lane", got)
	}

	payload := readProbePayload(t, req)
	if payload["model"] != "big-pickle" || payload["stream"] != true {
		t.Errorf("model/stream = %v/%v", payload["model"], payload["stream"])
	}
	if payload["max_tokens"] == nil && payload["max_completion_tokens"] == nil {
		t.Error("probe body carries no completion limit")
	}
	if tools, ok := payload["tools"].([]any); !ok || len(tools) == 0 {
		t.Errorf("tools = %v, want the official tool set appended", payload["tools"])
	}
	options, _ := payload["stream_options"].(map[string]any)
	if usage, _ := options["include_usage"].(bool); !usage {
		t.Errorf("stream_options = %v, want include_usage", payload["stream_options"])
	}
	messages, _ := payload["messages"].([]any)
	if len(messages) < 2 {
		t.Fatalf("messages = %v, want system prompt + user message", payload["messages"])
	}
	first, _ := messages[0].(map[string]any)
	if role, _ := first["role"].(string); role != "system" {
		t.Errorf("first message role = %v, want system", first["role"])
	}
	if content, _ := first["content"].(string); !strings.Contains(content, "You are opencode, an interactive CLI tool") {
		t.Errorf("first message content = %q, want the official prompt", content)
	}
	last, _ := messages[len(messages)-1].(map[string]any)
	if last["role"] != "user" || last["content"] != "Reply with OK." {
		t.Errorf("last message = %v", last)
	}
}

func TestAnonymousProbeRequestBuildsFreshIdentityPerCall(t *testing.T) {
	first, err := AnonymousProbeRequest(context.Background(), "https://opencode.ai/inference", "big-pickle")
	if err != nil {
		t.Fatalf("first AnonymousProbeRequest: %v", err)
	}
	second, err := AnonymousProbeRequest(context.Background(), "https://opencode.ai/inference", "big-pickle")
	if err != nil {
		t.Fatalf("second AnonymousProbeRequest: %v", err)
	}
	if first.Header.Get("x-opencode-session") == second.Header.Get("x-opencode-session") {
		t.Error("two probes reused the same session id")
	}
	if first.Header.Get("x-opencode-project") == second.Header.Get("x-opencode-project") {
		t.Error("two probes reused the same project id")
	}
}

func TestAnonymousProbeRequestKeepsFlatV1Route(t *testing.T) {
	req, err := AnonymousProbeRequest(context.Background(), "https://opencode.ai/zen", "big-pickle")
	if err != nil {
		t.Fatalf("AnonymousProbeRequest: %v", err)
	}
	if got := req.URL.String(); got != "https://opencode.ai/zen/v1/chat/completions" {
		t.Errorf("url = %s", got)
	}
	if got := req.Header.Get("User-Agent"); got != httpx.V1ModelUserAgent(httpx.V1ChatSDK) {
		t.Errorf("user-agent = %q, want the v1 model UA", got)
	}
}
