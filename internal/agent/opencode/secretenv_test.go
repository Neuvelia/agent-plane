package opencode

import (
	"context"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// secretCandidates are every name a test expects from some model, and names no
// model gets: other logins, endpoints, loaders and adapter-owned names.
var secretCandidates = []string{
	"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "XAI_API_KEY", "OPENROUTER_API_KEY", "CURSOR_API_KEY", "CODEX_API_KEY",
	"GEMINI_API_KEY", "GOOGLE_API_KEY", "GOOGLE_GENERATIVE_AI_API_KEY", "DASHSCOPE_API_KEY", "AWS_BEARER_TOKEN_BEDROCK",
	"CLOUDFLARE_API_TOKEN", "CLOUDFLARE_API_KEY", "FIREWORKS_API_KEY", "HF_TOKEN", "MINIMAX_API_KEY", "MOONSHOT_API_KEY",
	"TOGETHER_API_KEY", "AI_GATEWAY_API_KEY", "ZHIPU_API_KEY", "MY_GATEWAY_API_KEY", "TAVILY_API_KEY", "COPILOT_GITHUB_TOKEN",
	"GH_TOKEN", "GITHUB_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "AWS_SECRET_ACCESS_KEY", "OPENCODE_API_KEY", "OPENCODE_GO_API_KEY",
	"XDG_API_KEY", "GITHUB_COPILOT_API_KEY", "GOOGLE_VERTEX_API_KEY", "ANTHROPIC_BASE_URL", "HOME", "PATH", "LD_PRELOAD", "NODE_OPTIONS", "HTTPS_PROXY", "API_KEY",
	"_API_KEY", "openai_API_KEY", "openai_api_key", "OPENAI_API_KEY ", "OPENAI_API_KEY_FILE", "",
}

func requireAccepted(t *testing.T, model string, want ...string) {
	t.Helper()
	got := map[string]bool{}
	for _, variable := range append(secretCandidates, want...) {
		if (Adapter{Model: model}).AcceptsSecret(variable) {
			got[variable] = true
		}
	}
	for _, variable := range want {
		if !got[variable] {
			t.Errorf("model %q refuses %s", model, variable)
		}
		delete(got, variable)
	}
	for variable := range got {
		t.Errorf("model %q accepts %q", model, variable)
	}
}

// Only the key variable of the model's provider is a login of this run.
//
// roadmap: F3.8-AC5
func TestAdapterAcceptsOnlyTheKeyOfTheModelProvider(t *testing.T) {
	for model, want := range map[string]string{
		"anthropic/model":               "ANTHROPIC_API_KEY",
		"openai/model":                  "OPENAI_API_KEY",
		"xai/model":                     "XAI_API_KEY",
		"openrouter/anthropic/model":    "OPENROUTER_API_KEY",
		"my-gateway/model":              "MY_GATEWAY_API_KEY",
		"alibaba/model":                 "DASHSCOPE_API_KEY",
		"alibaba-cn/model":              "DASHSCOPE_API_KEY",
		"amazon-bedrock/model":          "AWS_BEARER_TOKEN_BEDROCK",
		"cloudflare-ai-gateway/model":   "CLOUDFLARE_API_TOKEN",
		"cloudflare-workers-ai/model":   "CLOUDFLARE_API_KEY",
		"fireworks-ai/accounts/m/model": "FIREWORKS_API_KEY",
		"google/model":                  "GOOGLE_GENERATIVE_AI_API_KEY",
		"huggingface/org/model":         "HF_TOKEN",
		"minimax-cn/model":              "MINIMAX_API_KEY",
		"minimax-coding-plan/model":     "MINIMAX_API_KEY",
		"moonshotai/model":              "MOONSHOT_API_KEY",
		"moonshotai-cn/model":           "MOONSHOT_API_KEY",
		"togetherai/org/model":          "TOGETHER_API_KEY",
		"vercel/org/model":              "AI_GATEWAY_API_KEY",
		"zai/model":                     "ZHIPU_API_KEY",
		"zai-coding-plan/model":         "ZHIPU_API_KEY",
		"zhipuai/model":                 "ZHIPU_API_KEY",
		"zhipuai-coding-plan/model":     "ZHIPU_API_KEY",
	} {
		requireAccepted(t, model, want)
	}
}

// No model, a name without a provider, a provider with no key of its own, a
// name that is no variable and an adapter-owned name give nothing.
//
// roadmap: F3.8-AC5
func TestAdapterAcceptsNoKeyWithoutAUsableProvider(t *testing.T) {
	for _, model := range []string{
		"", "anthropic", "/model", "anthropic/", "Anthropic/model", "anthropic /model",
		"cursor/model", "gemini/model", "codex/model", "github-copilot/model", "google-vertex/model",
		"opencode/model", "opencode-go/model", "xdg/model", "x.ai/model", "302ai/model",
	} {
		requireAccepted(t, model)
	}
}

// The refusal of an adapter-owned reference names what the adapter owns.
func TestOwnedReferenceRefusalNamesTheOwnedVariables(t *testing.T) {
	_, err := environment([]string{"OPENCODE_CONFIG"}, secrets.Env{})
	if err == nil || !strings.Contains(err.Error(), "(HOME, OPENCODE_* and XDG_* are owned by the adapter)") {
		t.Fatalf("err = %v", err)
	}
}

// A rejected credential is reported under the field the key came from.
func TestRejectedKeyNamesTheFieldItCameFrom(t *testing.T) {
	granted := secrets.NewEnv([]secrets.Binding{{Variable: "ANTHROPIC_API_KEY", Secret: "login", Value: secrets.NewValue("sk-ant-fake")}})
	for field, env := range map[string]secrets.Env{"environment_refs": {}, "secret_env": granted} {
		in := agent.AgentExecutionInput{Workspace: repo(t), Task: "work", SecretEnv: env}
		_, err := newAdapter(t, fake(t, emit(recModelError))).Execute(context.Background(), in)
		want := "check --opencode-model and the provider key in " + field + "; details withheld"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v", field, err)
		}
	}
}
