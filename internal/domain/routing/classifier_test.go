package routing

import (
	"context"
	"errors"
	"testing"
)

func TestChainClassifierUsesKeywordForCanvasEdit(t *testing.T) {
	fallback := &classifierTestFake{assessment: Assessment{Intent: IntentComplexGenerate, Confidence: 0.99, Source: "llm"}}
	got, err := NewChainClassifier(KeywordClassifier{}, fallback).Classify(context.Background(), "把审批节点改成红色")
	if err != nil {
		t.Fatalf("Classify() error = %v", err)
	}
	if got.Intent != IntentCanvasEdit || got.Source != "keyword" || fallback.calls != 0 {
		t.Fatalf("assessment = %+v fallback calls = %d", got, fallback.calls)
	}
}

func TestChainClassifierUsesFallbackForUnclassifiedMessage(t *testing.T) {
	fallback := &classifierTestFake{assessment: Assessment{Intent: IntentComplexGenerate, Confidence: 0.91, Source: "llm"}}
	got, err := NewChainClassifier(KeywordClassifier{}, fallback).Classify(context.Background(), "请帮我梳理这个业务")
	if err != nil {
		t.Fatalf("Classify() error = %v", err)
	}
	if got.Intent != IntentComplexGenerate || got.Source != "llm" || fallback.calls != 1 {
		t.Fatalf("assessment = %+v fallback calls = %d", got, fallback.calls)
	}
}

func TestChainClassifierReturnsSafeUnknownWhenFallbackFails(t *testing.T) {
	fallback := &classifierTestFake{err: errors.New("upstream unavailable")}
	got, err := NewChainClassifier(KeywordClassifier{}, fallback).Classify(context.Background(), "请帮我梳理这个业务")
	if err != nil {
		t.Fatalf("Classify() error = %v, want safe fallback", err)
	}
	if got != (Assessment{Intent: IntentUnknown, Confidence: 0, Source: "fallback"}) {
		t.Fatalf("assessment = %+v", got)
	}
}

type classifierTestFake struct {
	assessment Assessment
	err        error
	calls      int
}

func (c *classifierTestFake) Classify(context.Context, string) (Assessment, error) {
	c.calls++
	return c.assessment, c.err
}
