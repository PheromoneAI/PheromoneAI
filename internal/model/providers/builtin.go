package providers

import "github.com/agentmesh/agentmesh/internal/model"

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
