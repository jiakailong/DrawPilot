package routing

import (
	"context"
	"strings"
)

// Classifier produces an advisory task assessment before a Run starts. The
// Selector remains the authority that chooses an allow-listed workflow.
type Classifier interface {
	Classify(context.Context, string) (Assessment, error)
}

type ChainClassifier struct {
	keyword  Classifier
	fallback Classifier
}

func NewChainClassifier(keyword, fallback Classifier) ChainClassifier {
	return ChainClassifier{keyword: keyword, fallback: fallback}
}

func (c ChainClassifier) Classify(ctx context.Context, message string) (Assessment, error) {
	if c.keyword != nil {
		assessment, err := c.keyword.Classify(ctx, message)
		if err == nil && assessment.Intent != IntentUnknown && validConfidence(assessment.Confidence) && assessment.Confidence > 0 {
			return assessment, nil
		}
	}
	if c.fallback == nil {
		return safeUnknownAssessment(), nil
	}
	assessment, err := c.fallback.Classify(ctx, message)
	if err != nil || assessment.Intent == IntentUnknown || !validConfidence(assessment.Confidence) {
		return safeUnknownAssessment(), nil
	}
	if strings.TrimSpace(assessment.Source) == "" {
		assessment.Source = "llm"
	}
	return assessment, nil
}

func safeUnknownAssessment() Assessment {
	return Assessment{Intent: IntentUnknown, Confidence: 0, Source: "fallback"}
}

// KeywordClassifier recognizes only unambiguous DrawPilot task shapes. It
// deliberately returns unknown for vague messages so the structured model
// classifier can be used as a bounded fallback.
type KeywordClassifier struct{}

func (KeywordClassifier) Classify(_ context.Context, message string) (Assessment, error) {
	value := strings.ToLower(strings.TrimSpace(message))
	if value == "" {
		return safeUnknownAssessment(), nil
	}
	switch {
	case containsAny(value, "删除", "移除", "remove", "delete", "添加", "新增", "增加", " add ", "insert", "改成", "修改", "调整", "样式", "颜色", "连线", "节点"):
		return Assessment{Intent: IntentCanvasEdit, Confidence: 0.99, Source: "keyword"}, nil
	case containsAny(value, "检索", "规范", "查资料", "搜索", "research", "search"):
		return Assessment{Intent: IntentResearchGenerate, Confidence: 0.95, Source: "keyword"}, nil
	case containsAny(value, "复杂", "跨部门", "审批", "异常分支", "泳道", "complex"):
		return Assessment{Intent: IntentComplexGenerate, Confidence: 0.92, Source: "keyword"}, nil
	case containsAny(value, "生成", "绘制", "画图", "流程图", "diagram"):
		return Assessment{Intent: IntentSimpleGenerate, Confidence: 0.85, Source: "keyword"}, nil
	default:
		return safeUnknownAssessment(), nil
	}
}

func containsAny(value string, keywords ...string) bool {
	for _, keyword := range keywords {
		if strings.Contains(value, keyword) {
			return true
		}
	}
	return false
}
