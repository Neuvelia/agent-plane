package opencode

import "strings"

// zhipuKey is the one variable of all four Z.AI and Zhipu AI providers.
const zhipuKey = "ZHIPU_API_KEY"

// documentedKeys lists the providers whose documented key variable differs from
// the derived PROVIDER_API_KEY, or that get none from secret_env (ADR-0101).
//
// Source, read on 2026-12-30: the env lists of the Models.dev provider catalogue
// that OpenCode takes its providers from, one
// providers/<id>/provider.toml per provider in the dev branch of
// github.com/sst/models.dev; https://opencode.ai/docs/models/ names that
// catalogue and https://opencode.ai/docs/providers/ the Copilot sign-in.
// ASSUMED(spike): the installed CLI reads these names.
//
// Every provider has one variable, so a run never holds two keys: the catalogue
// lists three for google, and GEMINI_API_KEY is the login of the Gemini CLI.
// An empty entry means none: github-copilot signs in with a device code and its
// catalogue name is the login of the Copilot CLI; google-vertex lists no key;
// cursor, gemini and codex are no provider read there, and the derived name
// would be the login of another agent program.
var documentedKeys = map[string]string{
	"alibaba":               "DASHSCOPE_API_KEY",
	"alibaba-cn":            "DASHSCOPE_API_KEY",
	"amazon-bedrock":        "AWS_BEARER_TOKEN_BEDROCK",
	"cloudflare-ai-gateway": "CLOUDFLARE_API_TOKEN",
	"cloudflare-workers-ai": "CLOUDFLARE_API_KEY",
	"codex":                 "",
	"cursor":                "",
	"fireworks-ai":          "FIREWORKS_API_KEY",
	"gemini":                "",
	"github-copilot":        "",
	"google":                "GOOGLE_GENERATIVE_AI_API_KEY",
	"google-vertex":         "",
	"huggingface":           "HF_TOKEN",
	"minimax-cn":            "MINIMAX_API_KEY",
	"minimax-coding-plan":   "MINIMAX_API_KEY",
	"moonshotai":            "MOONSHOT_API_KEY",
	"moonshotai-cn":         "MOONSHOT_API_KEY",
	"togetherai":            "TOGETHER_API_KEY",
	"vercel":                "AI_GATEWAY_API_KEY",
	"zai":                   zhipuKey,
	"zai-coding-plan":       zhipuKey,
	"zhipuai":               zhipuKey,
	"zhipuai-coding-plan":   zhipuKey,
}

// loginVariable is the variable that carries the key of model's provider, the
// part before the first "/". It is empty for a model that is not PROVIDER/MODEL.
func loginVariable(model string) string {
	if ValidateModel(model) != nil {
		return ""
	}
	provider, _, _ := strings.Cut(model, "/")
	if name, listed := documentedKeys[provider]; listed {
		return name
	}
	return strings.ToUpper(strings.ReplaceAll(provider, "-", "_")) + "_API_KEY"
}
