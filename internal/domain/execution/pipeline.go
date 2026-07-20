package execution

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

var (
	ErrInputContract             = errors.New("execution input contract failed")
	ErrInvalidPatch              = errors.New("execution state patch is invalid")
	ErrStateVersionConflict      = errors.New("canvas session state version conflict")
	ErrCanonicalPatchFromBranch  = errors.New("parallel branch cannot propose canonical state patch")
	ErrBranchPatchFromCanonical  = errors.New("canonical execution cannot propose branch state patch")
	ErrUnsupportedPatchNamespace = errors.New("execution state patch namespace is unsupported")
)

// Next advances an envelope through the remaining responsibility-chain
// handlers. Handlers must call it exactly once for normal pass-through.
type Next func(context.Context, *Envelope) error

type Handler interface {
	Handle(context.Context, *Envelope, Next) error
}

// Pipeline owns handler ordering. It does not persist any output, so it is
// safe to run independently for every workflow node invocation.
type Pipeline struct {
	handlers []Handler
}

func NewPipeline(handlers ...Handler) Pipeline {
	return Pipeline{handlers: append([]Handler(nil), handlers...)}
}

func (p Pipeline) Run(ctx context.Context, envelope *Envelope) error {
	if envelope == nil {
		return fmt.Errorf("%w: envelope is required", ErrInputContract)
	}
	return p.call(0, ctx, envelope)
}

func (p Pipeline) call(index int, ctx context.Context, envelope *Envelope) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if index == len(p.handlers) {
		return nil
	}
	handler := p.handlers[index]
	if handler == nil {
		return fmt.Errorf("pipeline handler %d is nil", index)
	}
	return handler.Handle(ctx, envelope, func(nextContext context.Context, nextEnvelope *Envelope) error {
		return p.call(index+1, nextContext, nextEnvelope)
	})
}

// SessionSnapshotHandler establishes the explicit session-snapshot boundary.
// Copying is performed by NewEnvelope; this handler exists in the chain so
// adapters can later resolve artifact references at a predictable point.
type SessionSnapshotHandler struct{}

func (SessionSnapshotHandler) Handle(ctx context.Context, envelope *Envelope, next Next) error {
	if envelope == nil {
		return fmt.Errorf("%w: envelope is required", ErrInputContract)
	}
	return next(ctx, envelope)
}

// InputContractHandler checks that declared input keys exist before a node
// action receives the envelope.
type InputContractHandler struct {
	Required []string
}

func (h InputContractHandler) Handle(ctx context.Context, envelope *Envelope, next Next) error {
	for _, key := range h.Required {
		key = strings.TrimSpace(key)
		if key == "" {
			return fmt.Errorf("%w: required key cannot be empty", ErrInputContract)
		}
		value, ok := envelope.InputValue(key)
		if !ok || value == nil {
			return fmt.Errorf("%w: missing %q", ErrInputContract, key)
		}
	}
	return next(ctx, envelope)
}

// StatePatchHandler validates proposed changes after downstream execution has
// completed. It intentionally records nothing in external state.
type StatePatchHandler struct{}

func (StatePatchHandler) Handle(ctx context.Context, envelope *Envelope, next Next) error {
	if err := next(ctx, envelope); err != nil {
		return err
	}
	identity := envelope.Identity()
	for _, patch := range envelope.Patches() {
		if err := validatePatch(identity, patch); err != nil {
			return err
		}
	}
	return nil
}

func validatePatch(identity Identity, patch StatePatch) error {
	if len(patch.Values) == 0 {
		return fmt.Errorf("%w: values are required", ErrInvalidPatch)
	}
	switch patch.Namespace {
	case NamespaceCanonical:
		if !isCanonicalBranch(identity) {
			return fmt.Errorf("%w: node %q branch %q", ErrCanonicalPatchFromBranch, identity.NodeID, identity.BranchPath)
		}
	case NamespaceBranch:
		if isCanonicalBranch(identity) {
			return fmt.Errorf("%w: node %q", ErrBranchPatchFromCanonical, identity.NodeID)
		}
	case NamespaceUser:
		if !isCanonicalBranch(identity) {
			return fmt.Errorf("%w: node %q branch %q", ErrCanonicalPatchFromBranch, identity.NodeID, identity.BranchPath)
		}
	default:
		return fmt.Errorf("%w: %q", ErrUnsupportedPatchNamespace, patch.Namespace)
	}
	return nil
}
