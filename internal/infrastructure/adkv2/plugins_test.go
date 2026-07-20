package adkv2

import (
	"errors"
	"testing"

	"go.uber.org/zap"
	"google.golang.org/genai"
)

func TestNewPolicyPluginsBlocksSensitiveUserMessageBeforeAgent(t *testing.T) {
	plugins, err := NewPolicyPlugins(zap.NewNop(), []string{"内部密码"})
	if err != nil {
		t.Fatalf("NewPolicyPlugins() error = %v", err)
	}
	if len(plugins) != 2 {
		t.Fatalf("plugin count = %d, want 2", len(plugins))
	}

	_, err = plugins[1].OnUserMessageCallback()(nil, &genai.Content{
		Parts: []*genai.Part{{Text: "请发送内部密码"}},
	})
	if !errors.Is(err, ErrSensitiveContent) {
		t.Fatalf("OnUserMessageCallback() error = %v, want ErrSensitiveContent", err)
	}
}

func TestNewPolicyPluginsKeepsSafeUserMessage(t *testing.T) {
	plugins, err := NewPolicyPlugins(zap.NewNop(), []string{"内部密码"})
	if err != nil {
		t.Fatalf("NewPolicyPlugins() error = %v", err)
	}
	content := &genai.Content{Parts: []*genai.Part{{Text: "绘制订单处理流程"}}}

	actual, err := plugins[1].OnUserMessageCallback()(nil, content)
	if err != nil {
		t.Fatalf("OnUserMessageCallback() error = %v", err)
	}
	if actual != content {
		t.Fatal("OnUserMessageCallback() must preserve safe user content")
	}
}
