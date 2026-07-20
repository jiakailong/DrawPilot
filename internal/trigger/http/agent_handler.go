package http

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"drawpilot/internal/api/dto"
	"drawpilot/internal/api/response"
	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/agent/service/chat"
	"drawpilot/pkg/types"
	"github.com/gin-gonic/gin"
)

const streamPingInterval = 15 * time.Second

type streamMessage struct {
	Content string `json:"content"`
}

func RegisterAgentRoutes(router gin.IRouter, service *chat.Service) {
	group := router.Group("/api/v1")
	group.GET("/query_ai_agent_config_list", queryAgentConfigList(service))
	group.POST("/create_session", createSession(service))
	group.POST("/chat", chatMessage(service))
	group.POST("/chat_stream", chatStream(service))
}

func queryAgentConfigList(service *chat.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		agents := service.QueryAgentConfigList()
		responses := make([]dto.AiAgentConfigResponse, 0, len(agents))
		for _, agent := range agents {
			responses = append(responses, dto.AiAgentConfigResponse{
				AgentID:   agent.AgentID,
				AgentName: agent.AgentName,
				AgentDesc: agent.AgentDesc,
			})
		}
		c.JSON(http.StatusOK, response.Success(responses))
	}
}

func createSession(service *chat.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		identity, ok := IdentityFromContext(c)
		if !ok {
			abortUnauthorized(c)
			return
		}
		var request dto.CreateSessionRequest
		if err := c.ShouldBindJSON(&request); err != nil {
			writeError(c, types.NewAppError(types.CodeIllegalParameter, err.Error()))
			return
		}
		sessionID, err := service.CreateSession(request.AgentID, identity.UserID)
		if err != nil {
			writeError(c, err)
			return
		}
		c.JSON(http.StatusOK, response.Success(dto.CreateSessionResponse{SessionID: sessionID}))
	}
}

func chatMessage(service *chat.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		identity, ok := IdentityFromContext(c)
		if !ok {
			abortUnauthorized(c)
			return
		}
		var request dto.ChatRequest
		if err := c.ShouldBindJSON(&request); err != nil {
			writeError(c, types.NewAppError(types.CodeIllegalParameter, err.Error()))
			return
		}
		result, err := service.HandleCommandResult(model.ChatCommand{
			AgentID: request.AgentID, UserID: identity.UserID, SessionID: request.SessionID, Message: request.Message,
			KnowledgeBaseIDs: request.KnowledgeBaseIDs,
			Content:          model.ChatContent{Texts: []model.TextPart{{Message: request.Message}}},
		})
		if err != nil {
			writeError(c, err)
			return
		}
		c.JSON(http.StatusOK, response.Success(dto.ChatResponse{Content: strings.Join(result.Outputs, "\n"), Evidence: toKnowledgeEvidenceResponse(result.Evidence), NoEvidence: result.NoEvidence}))
	}
}

func chatStream(service *chat.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		identity, ok := IdentityFromContext(c)
		if !ok {
			abortUnauthorized(c)
			return
		}
		var request dto.ChatRequest
		if err := c.ShouldBindJSON(&request); err != nil {
			writeError(c, types.NewAppError(types.CodeIllegalParameter, err.Error()))
			return
		}

		ctx := c.Request.Context()
		command, err := service.PrepareCommand(ctx, model.ChatCommand{
			AgentID: request.AgentID, UserID: identity.UserID, SessionID: request.SessionID, Message: request.Message,
			KnowledgeBaseIDs: request.KnowledgeBaseIDs,
			Content:          model.ChatContent{Texts: []model.TextPart{{Message: request.Message}}},
		})
		if err != nil {
			writeError(c, err)
			return
		}
		c.Header("Content-Type", "text/event-stream;charset=utf-8")
		c.Header("Cache-Control", "no-cache, no-transform")
		c.Header("X-Accel-Buffering", "no")
		c.Status(http.StatusOK)
		c.SSEvent("ready", "ready")
		if len(command.Content.Evidence) > 0 || command.Content.NoEvidence {
			c.SSEvent("sources", dto.ChatSources{Evidence: toKnowledgeEvidenceResponse(command.Content.Evidence), NoEvidence: command.Content.NoEvidence})
		}
		c.Writer.Flush()

		outputs, errs := service.HandlePreparedCommandStream(ctx, command)
		ping := time.NewTicker(streamPingInterval)
		defer ping.Stop()

		var streamErr error
		for outputs != nil || errs != nil {
			select {
			case <-ctx.Done():
				return
			case output, ok := <-outputs:
				if !ok {
					outputs = nil
					continue
				}
				c.SSEvent("message", streamMessage{Content: output})
				c.Writer.Flush()
			case err, ok := <-errs:
				if !ok {
					errs = nil
					continue
				}
				if err != nil && streamErr == nil {
					streamErr = err
				}
			case <-ping.C:
				c.SSEvent("ping", "ping")
				c.Writer.Flush()
			}
		}

		if ctx.Err() != nil {
			return
		}
		if streamErr != nil {
			c.SSEvent("error", streamErr.Error())
		} else {
			c.SSEvent("done", "done")
		}
		c.Writer.Flush()
	}
}

func writeError(c *gin.Context, err error) {
	var appErr *types.AppError
	if errors.As(err, &appErr) {
		c.JSON(http.StatusOK, response.Failure(appErr.Code, appErr.Info))
		return
	}
	c.JSON(http.StatusOK, response.Failure(types.CodeUnknownError, err.Error()))
}
