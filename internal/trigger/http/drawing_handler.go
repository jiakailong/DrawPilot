package http

import (
	"context"
	"fmt"
	"net/http"

	"drawpilot/internal/api/dto"
	"drawpilot/internal/api/response"
	appdrawing "drawpilot/internal/app/drawing"
	"drawpilot/internal/domain/agent/model"
	"drawpilot/pkg/types"
	"github.com/gin-gonic/gin"
)

type DrawingContextEnricher interface {
	Enrich(context.Context, string, []string, string) (model.KnowledgeContext, error)
}

// RegisterDrawingRoutes exposes the stateful ReAct drawing turn separately
// from conversational ADK chat. This makes canvas edits inspectable and keeps
// structured DiagramSpec mutations out of the free-form chat contract.
func RegisterDrawingRoutes(router gin.IRouter, service *appdrawing.Service) {
	RegisterDrawingRoutesWithKnowledge(router, service, nil)
}

func RegisterDrawingRoutesWithKnowledge(router gin.IRouter, service *appdrawing.Service, enricher DrawingContextEnricher) {
	if router == nil || service == nil {
		return
	}
	router.POST("/api/v1/drawing/react", reactDrawing(service, enricher))
}

// RegisterComplexDrawingRoutes exposes the bounded Plan-Execute-Replan path
// for tasks that require requirement analysis and quality-gated regeneration.
func RegisterComplexDrawingRoutes(router gin.IRouter, service *appdrawing.ComplexService) {
	RegisterComplexDrawingRoutesWithKnowledge(router, service, nil)
}

func RegisterComplexDrawingRoutesWithKnowledge(router gin.IRouter, service *appdrawing.ComplexService, enricher DrawingContextEnricher) {
	if router == nil || service == nil {
		return
	}
	router.POST("/api/v1/drawing/plan", complexDrawing(service, enricher))
}

func reactDrawing(service *appdrawing.Service, enricher DrawingContextEnricher) gin.HandlerFunc {
	return func(c *gin.Context) {
		identity, ok := IdentityFromContext(c)
		if !ok {
			abortUnauthorized(c)
			return
		}
		var request dto.DrawingReactRequest
		if err := c.ShouldBindJSON(&request); err != nil {
			writeError(c, types.NewAppError(types.CodeIllegalParameter, err.Error()))
			return
		}
		knowledgeContext, err := enrichDrawingContext(c.Request.Context(), identity.UserID, request.KnowledgeBaseIDs, request.Message, enricher)
		if err != nil {
			writeError(c, err)
			return
		}
		result, err := service.Run(c.Request.Context(), appdrawing.Command{
			UserID: identity.UserID, SessionID: request.SessionID, InvocationID: request.InvocationID,
			Message: request.Message, Arguments: request.Arguments, Canvas: request.Canvas, Knowledge: knowledgeContext,
		})
		if err != nil {
			writeError(c, err)
			return
		}
		c.JSON(http.StatusOK, response.Success(toDrawingResponse(result)))
	}
}

func toDrawingResponse(result appdrawing.Result) dto.DrawingReactResponse {
	response := dto.DrawingReactResponse{
		Intent: string(result.Intent), Spec: result.Spec, XML: result.XML, Mutated: result.Mutated,
		Version: result.Version, CanvasRevision: result.CanvasRevision,
		Templates: make([]dto.DrawingTemplateResponse, 0, len(result.Templates)),
		Trace:     make([]dto.DrawingTraceResponse, 0, len(result.Trace)),
		Evidence:  toKnowledgeEvidenceResponse(result.Evidence),
	}
	for _, template := range result.Templates {
		response.Templates = append(response.Templates, dto.DrawingTemplateResponse{
			ID: template.ID, Name: template.Name, Keywords: append([]string(nil), template.Keywords...),
		})
	}
	for _, step := range result.Trace {
		response.Trace = append(response.Trace, dto.DrawingTraceResponse{Thought: step.Thought, Action: step.Action, Observation: step.Observation})
	}
	return response
}

func complexDrawing(service *appdrawing.ComplexService, enricher DrawingContextEnricher) gin.HandlerFunc {
	return func(c *gin.Context) {
		identity, ok := IdentityFromContext(c)
		if !ok {
			abortUnauthorized(c)
			return
		}
		var request dto.DrawingReactRequest
		if err := c.ShouldBindJSON(&request); err != nil {
			writeError(c, types.NewAppError(types.CodeIllegalParameter, err.Error()))
			return
		}
		knowledgeContext, err := enrichDrawingContext(c.Request.Context(), identity.UserID, request.KnowledgeBaseIDs, request.Message, enricher)
		if err != nil {
			writeError(c, err)
			return
		}
		result, err := service.Run(c.Request.Context(), appdrawing.Command{
			UserID: identity.UserID, SessionID: request.SessionID, InvocationID: request.InvocationID, Message: request.Message,
			Knowledge: knowledgeContext,
		})
		if err != nil {
			writeError(c, err)
			return
		}
		c.JSON(http.StatusOK, response.Success(dto.DrawingPlanResponse{
			Plan: result.Plan, Quality: result.Quality, Attempts: result.Attempts, Trace: result.Trace,
			Spec: result.Spec, XML: result.XML, Version: result.Version, CanvasRevision: result.CanvasRevision, Evidence: toKnowledgeEvidenceResponse(result.Evidence),
		}))
	}
}

func enrichDrawingContext(ctx context.Context, userID string, knowledgeBaseIDs []string, message string, enricher DrawingContextEnricher) (model.KnowledgeContext, error) {
	if len(knowledgeBaseIDs) == 0 {
		return model.KnowledgeContext{}, nil
	}
	if enricher == nil {
		return model.KnowledgeContext{}, fmt.Errorf("personal knowledge retrieval is not enabled")
	}
	return enricher.Enrich(ctx, userID, knowledgeBaseIDs, message)
}

func toKnowledgeEvidenceResponse(evidence []model.KnowledgeEvidence) []dto.KnowledgeEvidenceResponse {
	result := make([]dto.KnowledgeEvidenceResponse, 0, len(evidence))
	for _, item := range evidence {
		result = append(result, dto.KnowledgeEvidenceResponse{Citation: item.Citation, Content: item.Content, Score: item.Score})
	}
	return result
}
