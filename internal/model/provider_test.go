package model

import (
	"context"
	"errors"
	"testing"
)

// stubFactory returns a provider that satisfies LLMProvider (ErrNotImplemented
// on chat). Used for registry tests without pulling the providers package.
func stubFactory(cfg ProviderConfig) (LLMProvider, error) {
	return &noopProvider{}, nil
}

type noopProvider struct{}

func (noopProvider) Chat(context.Context, *ChatRequest) (*ChatResponse, error) {
	return nil, ErrNotImplemented
}
func (noopProvider) ChatStream(context.Context, *ChatRequest) (<-chan *TokenEvent, error) {
	return nil, ErrNotImplemented
}

// Scenario: 注册 → 取出 → 工厂调用正常。
func TestRegisterProviderAndGet(t *testing.T) {
	name := "test-provider-reg"
	defer unregister(name)

	RegisterProvider(name, stubFactory)
	f, ok := GetProvider(name)
	if !ok {
		t.Fatal("GetProvider returned false for registered provider")
	}
	p, err := f(ProviderConfig{ModelName: "x"})
	if err != nil {
		t.Fatalf("factory call: %v", err)
	}
	if p == nil {
		t.Fatal("factory returned nil provider")
	}
	if _, err := p.Chat(context.Background(), &ChatRequest{}); !errors.Is(err, ErrNotImplemented) {
		t.Fatalf("Chat err = %v, want ErrNotImplemented", err)
	}
}

// Scenario: 未注册返回 (nil, false)。
func TestGetProvider_Unregistered(t *testing.T) {
	if _, ok := GetProvider("definitely-not-registered"); ok {
		t.Fatal("GetProvider returned true for unregistered provider")
	}
}

// Scenario: 同一 name 重复注册 panic。
func TestRegisterProvider_DuplicatePanics(t *testing.T) {
	name := "test-provider-dup"
	defer unregister(name)
	RegisterProvider(name, stubFactory)
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("duplicate RegisterProvider did not panic")
		}
	}()
	RegisterProvider(name, stubFactory)
}

// Scenario: nil factory panic。
func TestRegisterProvider_NilFactoryPanics(t *testing.T) {
	name := "test-provider-nil"
	defer unregister(name)
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("nil-factory RegisterProvider did not panic")
		}
	}()
	RegisterProvider(name, nil)
}

// Scenario: RegisteredProviders 列出已注册项（至少含 builtin 三者）。
func TestRegisteredProviders_IncludesBuiltin(t *testing.T) {
	// builtin providers are registered by the providers package's init via
	// RegisterAllBuiltinProviders in main; in this package test we only assert
	// the snapshot API works. Register a known name and confirm it appears.
	name := "test-provider-snap"
	defer unregister(name)
	RegisterProvider(name, stubFactory)
	names := RegisteredProviders()
	found := false
	for _, n := range names {
		if n == name {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("RegisteredProviders() = %v, missing %s", names, name)
	}
}

// unregister removes a name from the registry; test-only cleanup so parallel
// tests do not collide on the global registry.
func unregister(name string) {
	registryMu.Lock()
	defer registryMu.Unlock()
	delete(registry, name)
}
