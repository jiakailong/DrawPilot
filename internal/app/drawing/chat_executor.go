package drawing

import (
	"context"
	"encoding/xml"
	"fmt"
	"strings"

	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/routing"
)

// ReActRunService is the narrow application boundary required by the chat
// executor. Keeping it as an interface makes routing independent of the
// concrete canvas persistence implementation.
type ReActRunService interface {
	Run(context.Context, Command) (Result, error)
}

// ComplexRunService is the equivalent boundary for Plan-Execute-Replan.
type ComplexRunService interface {
	Run(context.Context, Command) (ComplexResult, error)
}

// ReActExecutor adapts the stateful canvas editor to the common chat executor
// contract. It returns only a validated draw.io document; traces remain in
// the drawing service result and are never sent to the canvas as XML.
type ReActExecutor struct {
	ref     routing.WorkflowRef
	service ReActRunService
}

func NewReActExecutor(ref routing.WorkflowRef, service ReActRunService) (*ReActExecutor, error) {
	if err := validateExecutorBinding(ref, "react"); err != nil {
		return nil, err
	}
	if service == nil {
		return nil, fmt.Errorf("ReAct drawing service is required")
	}
	return &ReActExecutor{ref: ref, service: service}, nil
}

func (e *ReActExecutor) Binding() routing.WorkflowRef {
	if e == nil {
		return routing.WorkflowRef{}
	}
	return e.ref
}

func (e *ReActExecutor) Stream(ctx context.Context, userID, sessionID string, content model.ChatContent) (<-chan string, <-chan error) {
	outputs := make(chan string, 1)
	errs := make(chan error, 1)
	defer close(outputs)
	defer close(errs)
	if e == nil || e.service == nil {
		errs <- fmt.Errorf("ReAct drawing executor is required")
		return outputs, errs
	}
	result, err := e.service.Run(ctx, drawingCommand(userID, sessionID, content))
	if err != nil {
		errs <- err
		return outputs, errs
	}
	xmlDocument, err := validatedDrawIOXML(result.XML)
	if err != nil {
		errs <- err
		return outputs, errs
	}
	outputs <- xmlDocument
	return outputs, errs
}

// ComplexExecutor adapts the audited Plan-Execute-Replan service to chat.
// The service has already rejected unaccepted drafts; this adapter performs a
// final transport-boundary XML validation before streaming the accepted XML.
type ComplexExecutor struct {
	ref     routing.WorkflowRef
	service ComplexRunService
}

func NewComplexExecutor(ref routing.WorkflowRef, service ComplexRunService) (*ComplexExecutor, error) {
	if err := validateExecutorBinding(ref, "plan_execute_replan"); err != nil {
		return nil, err
	}
	if service == nil {
		return nil, fmt.Errorf("complex drawing service is required")
	}
	return &ComplexExecutor{ref: ref, service: service}, nil
}

func (e *ComplexExecutor) Binding() routing.WorkflowRef {
	if e == nil {
		return routing.WorkflowRef{}
	}
	return e.ref
}

func (e *ComplexExecutor) Stream(ctx context.Context, userID, sessionID string, content model.ChatContent) (<-chan string, <-chan error) {
	outputs := make(chan string, 1)
	errs := make(chan error, 1)
	defer close(outputs)
	defer close(errs)
	if e == nil || e.service == nil {
		errs <- fmt.Errorf("complex drawing executor is required")
		return outputs, errs
	}
	result, err := e.service.Run(ctx, drawingCommand(userID, sessionID, content))
	if err != nil {
		errs <- err
		return outputs, errs
	}
	xmlDocument, err := validatedDrawIOXML(result.XML)
	if err != nil {
		errs <- err
		return outputs, errs
	}
	outputs <- xmlDocument
	return outputs, errs
}

func validateExecutorBinding(ref routing.WorkflowRef, executor string) error {
	if strings.TrimSpace(ref.ID) == "" || strings.TrimSpace(ref.Version) == "" {
		return fmt.Errorf("workflow id and version are required")
	}
	if strings.TrimSpace(ref.Executor) != executor {
		return fmt.Errorf("workflow %q must use executor %q", ref.ID, executor)
	}
	return nil
}

func drawingCommand(userID, sessionID string, content model.ChatContent) Command {
	return Command{
		UserID:    userID,
		SessionID: sessionID,
		Message:   chatContentText(content),
	}
}

func chatContentText(content model.ChatContent) string {
	for _, text := range content.Texts {
		if message := strings.TrimSpace(text.Message); message != "" {
			return message
		}
	}
	return ""
}

func validatedDrawIOXML(raw string) (string, error) {
	document := strings.TrimSpace(raw)
	if document == "" {
		return "", fmt.Errorf("drawing execution returned no draw.io XML")
	}
	var envelope struct {
		XMLName xml.Name `xml:"mxfile"`
	}
	if err := xml.Unmarshal([]byte(document), &envelope); err != nil {
		return "", fmt.Errorf("drawing execution returned invalid draw.io XML: %w", err)
	}
	if envelope.XMLName.Local != "mxfile" {
		return "", fmt.Errorf("drawing execution returned XML root %q; expected mxfile", envelope.XMLName.Local)
	}
	return document, nil
}
