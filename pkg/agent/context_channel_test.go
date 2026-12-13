package agent

import (
	"os"
	"strings"
	"testing"
)

// The telegram <button> guidance must reach the model on the cached
// (default) prompt path: the static prompt cache is shared across channels,
// so the channel-specific part has to be appended after the cache hit, not
// baked into it.
func TestBuildSystemPromptForRequest_TelegramButtonsOnCachedPath(t *testing.T) {
	tmpDir := setupWorkspace(t, map[string]string{
		"AGENT.md": "# Agent\nTest agent.",
	})
	defer os.RemoveAll(tmpDir)

	cb := NewContextBuilder(tmpDir)

	for i := 0; i < 2; i++ {
		staticPrompt, blocks := cb.buildSystemPromptForRequest(buildRequestWithChannel("telegram"))
		if !strings.Contains(staticPrompt, "# TELEGRAM BUTTONS") {
			t.Fatalf("call %d: cached static prompt must contain telegram buttons guidance", i+1)
		}
		if !strings.Contains(staticPrompt, `<button data="order_yes"`) {
			t.Fatalf("call %d: buttons syntax example missing", i+1)
		}
		foundBlock := false
		for _, b := range blocks {
			if strings.Contains(b.Text, "# TELEGRAM BUTTONS") {
				foundBlock = true
				break
			}
		}
		if !foundBlock {
			t.Fatalf("call %d: telegram buttons content block missing (blocks=%d)", i+1, len(blocks))
		}
	}

	// The cached baseline itself must stay channel-agnostic: a non-telegram
	// request served from the same cache must not see the buttons section.
	staticPrompt, _ := cb.buildSystemPromptForRequest(buildRequestWithChannel("pico"))
	if strings.Contains(staticPrompt, "# TELEGRAM BUTTONS") {
		t.Fatal("non-telegram request must not receive telegram buttons guidance")
	}
}

// Full message build (what the runtime actually sends) must carry the
// guidance in the single system message for telegram turns.
func TestBuildMessages_TelegramSystemMessageContainsButtonsGuidance(t *testing.T) {
	tmpDir := setupWorkspace(t, map[string]string{
		"AGENT.md": "# Agent\nTest agent.",
	})
	defer os.RemoveAll(tmpDir)

	cb := NewContextBuilder(tmpDir)
	msgs := cb.BuildMessages(nil, "", "привет", nil, "telegram", "chat1", "", "")
	if len(msgs) == 0 || msgs[0].Role != "system" {
		t.Fatal("expected a leading system message")
	}
	if !strings.Contains(msgs[0].Content, "# TELEGRAM BUTTONS") {
		t.Fatal("system message for telegram channel must contain buttons guidance")
	}

	msgs = cb.BuildMessages(nil, "", "привет", nil, "pico", "chat1", "", "")
	if strings.Contains(msgs[0].Content, "# TELEGRAM BUTTONS") {
		t.Fatal("system message for non-telegram channel must not contain buttons guidance")
	}
}

func buildRequestWithChannel(channel string) PromptBuildRequest {
	return PromptBuildRequest{
		CurrentMessage: "hello",
		Channel:        channel,
		ChatID:         "chat1",
	}
}
