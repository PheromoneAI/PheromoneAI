package worker

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/PheromoneAI/pheromoneai/internal/agent/callback"
	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

func testWorkerRefSigner() *callback.RefTokenSigner {
	return callback.NewRefTokenSigner(crypto.SignerConfig{
		Secret:   []byte("0123456789abcdef0123456789abcdef"),
		Issuer:   "pheromoneai",
		Audience: "pheromoneai-web",
	})
}

// Scenario: BuildCallbackURL 产出 design 模板，ref_token 被 URL-encode。
func TestBuildCallbackURL_Template(t *testing.T) {
	got, err := BuildCallbackURL("https://api.example.com", "th-1", "run-1", "abc.def.ghi")
	if err != nil {
		t.Fatalf("BuildCallbackURL: %v", err)
	}
	want := "https://api.example.com/api/v1/callbacks/mcp/th-1/run-1?ref_token=" + url.QueryEscape("abc.def.ghi")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Scenario: 末尾斜杠被规整（不双斜杠）。
func TestBuildCallbackURL_TrailingSlash(t *testing.T) {
	got, _ := BuildCallbackURL("http://localhost:8081/", "th", "run", "tok")
	if !strings.HasPrefix(got, "http://localhost:8081/api/v1/callbacks/mcp/th/run") {
		t.Errorf("trailing slash not trimmed: %q", got)
	}
	if strings.Contains(got, "//api/v1") {
		t.Errorf("double slash present: %q", got)
	}
}

// Scenario: 空 baseURL → errCallbackBaseURLNotConfigured。
func TestBuildCallbackURL_EmptyBase(t *testing.T) {
	_, err := BuildCallbackURL("", "th", "run", "tok")
	if !errors.Is(err, errCallbackBaseURLNotConfigured) {
		t.Errorf("err = %v, want errCallbackBaseURLNotConfigured", err)
	}
}

// Scenario: InjectCallbackArg 加 key，原 map 不变，空名 → 默认 callback_url。
func TestInjectCallbackArg(t *testing.T) {
	args := map[string]any{"query": "x"}
	out := InjectCallbackArg(args, "", "https://cb/x")
	if out["callback_url"] != "https://cb/x" {
		t.Errorf("default key missing: %v", out)
	}
	if out["query"] != "x" {
		t.Errorf("existing key lost: %v", out)
	}
	if args["callback_url"] != nil {
		t.Errorf("original map mutated: %v", args)
	}

	out2 := InjectCallbackArg(args, "cb_endpoint", "https://cb/y")
	if out2["cb_endpoint"] != "https://cb/y" {
		t.Errorf("named key missing: %v", out2)
	}
	if _, ok := out2["callback_url"]; ok {
		t.Errorf("default key should not be set when name given: %v", out2)
	}
}

// Scenario: InjectCallbackArg 处理 nil args。
func TestInjectCallbackArg_NilArgs(t *testing.T) {
	out := InjectCallbackArg(nil, "", "https://cb")
	if out["callback_url"] != "https://cb" {
		t.Errorf("nil args not handled: %v", out)
	}
}

// Scenario: SignRefToken 往返 Parse，绑定字段保留。
func TestSignRefToken_RoundTrip(t *testing.T) {
	s := testWorkerRefSigner()
	tok, err := SignRefToken(s, "th-1", "run-1", "tc-1", "audit-svc", "audit_publish")
	if err != nil {
		t.Fatalf("SignRefToken: %v", err)
	}
	claims, err := s.Parse(tok)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if claims.ThreadID != "th-1" || claims.RunID != "run-1" || claims.ToolCallID != "tc-1" {
		t.Errorf("claims mismatch: %+v", claims)
	}
	if claims.MCPServer != "audit-svc" || claims.ToolName != "audit_publish" {
		t.Errorf("mcp fields mismatch: %+v", claims)
	}
}

// Scenario: PrepareMCPCallback 构造 carrier（今日纯构造，buildTools 未消费）。
func TestPrepareMCPCallback(t *testing.T) {
	s := testWorkerRefSigner()
	ctx := PrepareMCPCallback(s, "https://api.example.com", Run{RunID: "run-1", ThreadID: "th-1"})
	if ctx.Signer != s {
		t.Error("signer not carried")
	}
	if ctx.BaseURL != "https://api.example.com" {
		t.Errorf("base url = %q", ctx.BaseURL)
	}
}
