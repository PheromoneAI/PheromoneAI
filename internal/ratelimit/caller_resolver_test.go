package ratelimit

import (
	"errors"
	"testing"

	"github.com/gin-gonic/gin"

	a2ahandler "github.com/PheromoneAI/pheromoneai/internal/a2a/handler"
	"github.com/PheromoneAI/pheromoneai/internal/agent/credentials"
	httpservermw "github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
)

func ginCtxWith(vals map[string]string) *gin.Context {
	c, _ := gin.CreateTestContext(nil)
	for k, v := range vals {
		c.Set(k, v)
	}
	return c
}

func TestResolveCaller_APITokenFirst(t *testing.T) {
	c := ginCtxWith(map[string]string{
		credentials.CtxAPITokenID:      "tok_123",
		httpservermw.CtxUserID:         "u_1",
		a2ahandler.CtxA2ACallerAgentID: "agent-X",
	})
	got, err := ResolveCaller(c)
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if got != "token:tok_123" {
		t.Errorf("caller = %q, want token:tok_123", got)
	}
}

func TestResolveCaller_JWTUser(t *testing.T) {
	c := ginCtxWith(map[string]string{
		httpservermw.CtxUserID:         "u_42",
		a2ahandler.CtxA2ACallerAgentID: "agent-X",
	})
	got, err := ResolveCaller(c)
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if got != "user:u_42" {
		t.Errorf("caller = %q, want user:u_42", got)
	}
}

func TestResolveCaller_A2AAgent(t *testing.T) {
	c := ginCtxWith(map[string]string{
		a2ahandler.CtxA2ACallerAgentID: "agent-B",
	})
	got, err := ResolveCaller(c)
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if got != "agent:agent-B" {
		t.Errorf("caller = %q, want agent:agent-B", got)
	}
}

func TestResolveCaller_BearerEmptyFallsThrough(t *testing.T) {
	// Bearer/HMAC path sets CtxAPITokenID="" for HMAC; must fall through to user.
	c := ginCtxWith(map[string]string{
		credentials.CtxAPITokenID: "",
		httpservermw.CtxUserID:    "u_7",
	})
	got, err := ResolveCaller(c)
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if got != "user:u_7" {
		t.Errorf("caller = %q, want user:u_7", got)
	}
}

func TestResolveCaller_Unknown(t *testing.T) {
	c := ginCtxWith(map[string]string{})
	_, err := ResolveCaller(c)
	if !errors.Is(err, ErrCallerUnknown) {
		t.Errorf("err = %v, want ErrCallerUnknown", err)
	}
}
