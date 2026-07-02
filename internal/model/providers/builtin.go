package providers

import "github.com/PheromoneAI/pheromoneai/internal/model"

// RegisterAllBuiltinProviders registers the v0.1 built-in LLM providers
// (anthropic / openai / qwen) with the model registry. It is called explicitly
// at admin/worker startup (not via init) so binary build order stays visible
// and a binary can opt out of a provider by skipping the call.
//
// This lives in the providers package (not model) to keep the dependency
// direction one-way: providers → model. model cannot import providers without
// creating a cycle.
//
// RegisterProvider panics on a duplicate name, so do not call this twice in the
// same process.
func RegisterAllBuiltinProviders() {
	model.RegisterProvider(model.ProviderAnthropic, NewAnthropicProvider)
	model.RegisterProvider(model.ProviderOpenAI, NewOpenAIProvider)
	model.RegisterProvider(model.ProviderQwen, NewQwenProvider)
}

// RegisterAllBuiltinEinoProviders registers the eino-backed ChatModel factories
// (anthropic → claude adapter / openai / qwen) so the worker's LoadEinoModel
// can build a real eino BaseChatModel for adk. Only the worker calls this: the
// admin/gateway binaries validate provider names via the legacy
// RegisterAllBuiltinProviders registry and never construct a chat model.
// RegisterEinoProvider panics on a duplicate name.
func RegisterAllBuiltinEinoProviders() {
	model.RegisterEinoProvider(model.ProviderAnthropic, NewEinoClaudeProvider)
	model.RegisterEinoProvider(model.ProviderOpenAI, NewEinoOpenAIProvider)
	model.RegisterEinoProvider(model.ProviderQwen, NewEinoQwenProvider)
}
