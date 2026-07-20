package armory

import (
	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/shared/tree"
)

type Handler = tree.Handler[model.ArmoryCommand, *DynamicContext, model.RegisteredAgent]
