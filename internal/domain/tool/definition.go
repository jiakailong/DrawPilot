// Package tool defines the governed boundary through which an agent invokes
// local, MCP, or Eino-backed capabilities.
package tool

import "context"

// Call is one auditable tool request. Arguments are copied by Gateway before
// storage so an invoker cannot retain mutable caller-owned data.
type Call struct {
	ToolID         string
	IdempotencyKey string
	UserID         string
	TenantID       string
	SessionID      string
	Arguments      map[string]any
}

type Result struct {
	Output    map[string]any
	FromCache bool
}

type Authorizer func(context.Context, Call) error
type Validator func(Call) error
type Invoker func(context.Context, Call) (Result, error)

// Definition is a stable tool publication. Disabled definitions remain
// visible to operational health checks but cannot be invoked by an agent.
type Definition struct {
	ID          string
	Origin      string
	Description string
	Disabled    bool
	Authorize   Authorizer
	Validate    Validator
	Invoke      Invoker
}
