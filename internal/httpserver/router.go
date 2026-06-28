package httpserver

import "github.com/gin-gonic/gin"

// Business routes are injected via the MountFunc passed to New. This file
// documents the assembly contract that later proposals MUST follow; it lives
// here so the rules sit next to the router they govern.
//
// Route ownership (see openspec/ARCHITECTURE.md §2):
//
//	admin instance (port 8080, JWT domain):
//	  /api/auth/*          OIDC login/callback/me
//	  /api/teams/*         Team CRUD + members + models
//	  /api/agents/:name/*  Agent CRUD + lifecycle + credentials + eval + sandbox
//	  /api/admin/*         platform-admin cross-team views
//	  /api/skills/*        Skill registry
//	  /api/mcp-servers/*   MCP registry
//	  /api/eval/*          eval template marketplace
//	  /share/eval/:token   public eval report (no ProLayout)
//
//	gateway instance (port 8081, Bearer/HMAC/Service-Token/ref_token domain):
//	  /api/v1/agents/:id/runs/*   external run stream/wait/get/cancel
//	  /api/v1/callbacks/mcp/*     async MCP callback (ref_token)
//	  /a2a/*                      A2A protocol
//	  /agents/:id/.well-known/*   public Agent Card
//
// Common probes mounted by mountCommon (NOT business routes):
//
//	/health   liveness  (always 200)
//	/ready    readiness (PG + Redis ping)
//	/metrics  Prometheus scrape (private registry)
//
// A business route MUST NOT be mounted on the wrong instance: anything JWT+RBAC
// goes to admin; anything Bearer/HMAC/Service-Token or public (/share,
// /.well-known) goes to gateway.

// BusinessGroup returns the root RouterGroup business routes mount onto. It is
// the same group New passes to the MountFunc; exposing it lets a caller attach
// routes after construction (rare — prefer the MountFunc).
func (s *Server) BusinessGroup() *gin.RouterGroup {
	return s.engine.Group("")
}
