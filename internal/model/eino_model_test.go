package model

import (
	"context"
	"errors"
	"testing"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// fakeEinoModel is a stand-in EinoChatModel for loader tests. The real eino
// ChatModel needs a live API; tests only exercise the load/decrypt/cache path,
// so a sentinel that satisfies model.BaseChatModel (Generate + Stream) suffices
// and lets the test assert identity on cache hit. Generate/Stream are unused —
// the loader never calls them — but the interface must be satisfied for the
// factory return type.
type fakeEinoModel struct{ tag string }

func (f *fakeEinoModel) Generate(_ context.Context, _ []*schema.Message, _ ...einomodel.Option) (*schema.Message, error) {
	return &schema.Message{Role: schema.Assistant, Content: f.tag}, nil
}

func (f *fakeEinoModel) Stream(_ context.Context, _ []*schema.Message, _ ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	return schema.StreamReaderFromArray([]*schema.Message{{Role: schema.Assistant, Content: f.tag}}), nil
}

// registerEinoStub registers a fake eino factory under name for one test and
// schedules cleanup. The factory records the decrypted APIKey it received so a
// test can assert the plaintext flows through, not the ciphertext.
func registerEinoStub(t *testing.T, name string, got *string) {
	t.Helper()
	RegisterEinoProvider(name, func(_ context.Context, cfg ProviderConfig) (EinoChatModel, error) {
		*got = cfg.APIKey
		return &fakeEinoModel{tag: name}, nil
	})
	t.Cleanup(func() { unregisterEino(name) })
}

// Scenario: 找不到 → ErrModelNotFound（与 LoadModel 同路径）。
func TestLoadEinoModel_NotFound(t *testing.T) {
	l := NewLoader(newFakeLoaderStore(), NewKeyManager(testCipher(t)))
	_, _, err := l.LoadEinoModel(context.Background(), "tm-missing")
	if !errors.Is(err, ErrModelNotFound) {
		t.Fatalf("err = %v, want ErrModelNotFound", err)
	}
}

// Scenario: enabled=false → ErrModelDisabled。
func TestLoadEinoModel_Disabled(t *testing.T) {
	store := newFakeLoaderStore()
	km := NewKeyManager(testCipher(t))
	ct, _ := km.EncryptAPIKey("sk-x")
	store.models["tm-1"] = ModelRow{ID: "tm-1", Provider: "eino-stub", APIKeyEncrypted: ct, Enabled: false}
	l := NewLoader(store, km)
	_, _, err := l.LoadEinoModel(context.Background(), "tm-1")
	if !errors.Is(err, ErrModelDisabled) {
		t.Fatalf("err = %v, want ErrModelDisabled", err)
	}
}

// Scenario: eino Provider 未注册 → ErrEinoProviderNotRegistered（区别于 legacy
// ErrProviderNotRegistered，让 worker 识别"eino 适配未装配"）。
func TestLoadEinoModel_ProviderNotRegistered(t *testing.T) {
	store := newFakeLoaderStore()
	km := NewKeyManager(testCipher(t))
	ct, _ := km.EncryptAPIKey("sk-x")
	store.models["tm-2"] = ModelRow{ID: "tm-2", Provider: "no-eino", APIKeyEncrypted: ct, Enabled: true}
	l := NewLoader(store, km)
	_, _, err := l.LoadEinoModel(context.Background(), "tm-2")
	if !errors.Is(err, ErrEinoProviderNotRegistered) {
		t.Fatalf("err = %v, want ErrEinoProviderNotRegistered", err)
	}
}

// Scenario: 解密后的明文 APIKey 流入 factory（不是密文）；返回 provider 名做
// metrics 标签。
func TestLoadEinoModel_BuildsWithPlaintextKey(t *testing.T) {
	store := newFakeLoaderStore()
	km := NewKeyManager(testCipher(t))
	ct, _ := km.EncryptAPIKey("sk-plaintext")
	store.models["tm-3"] = ModelRow{
		ID: "tm-3", Provider: "eino-key", ModelName: "gpt-4o",
		APIKeyEncrypted: ct, Enabled: true,
		DefaultMaxTokens: 1234, DefaultTemperature: 0.5,
	}
	var got string
	registerEinoStub(t, "eino-key", &got)
	l := NewLoader(store, km)

	m, provider, err := l.LoadEinoModel(context.Background(), "tm-3")
	if err != nil {
		t.Fatalf("LoadEinoModel: %v", err)
	}
	if got != "sk-plaintext" {
		t.Fatalf("factory received APIKey %q, want plaintext sk-plaintext", got)
	}
	if provider != "eino-key" {
		t.Fatalf("provider = %q, want eino-key", provider)
	}
	if m == nil {
		t.Fatal("model is nil")
	}
}

// Scenario: 缓存命中——第二次不重新解密/重建，返回同一实例。
func TestLoadEinoModel_CacheHit(t *testing.T) {
	store := newFakeLoaderStore()
	km := NewKeyManager(testCipher(t))
	ct, _ := km.EncryptAPIKey("sk-real")
	store.models["tm-4"] = ModelRow{ID: "tm-4", Provider: "eino-cache", APIKeyEncrypted: ct, Enabled: true}
	calls := 0
	RegisterEinoProvider("eino-cache", func(_ context.Context, _ ProviderConfig) (EinoChatModel, error) {
		calls++
		return &fakeEinoModel{tag: "eino-cache"}, nil
	})
	defer unregisterEino("eino-cache")
	l := NewLoader(store, km)

	m1, _, err := l.LoadEinoModel(context.Background(), "tm-4")
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	m2, _, err := l.LoadEinoModel(context.Background(), "tm-4")
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if m1 != m2 {
		t.Fatal("cache miss: second LoadEinoModel rebuilt the model")
	}
	if calls != 1 {
		t.Fatalf("factory called %d times, want 1 (cache hit)", calls)
	}
}

// Scenario: InvalidateEino → 下一次重新加载。
func TestLoadEinoModel_Invalidate(t *testing.T) {
	store := newFakeLoaderStore()
	km := NewKeyManager(testCipher(t))
	ct, _ := km.EncryptAPIKey("sk-real")
	store.models["tm-5"] = ModelRow{ID: "tm-5", Provider: "eino-inv", APIKeyEncrypted: ct, Enabled: true}
	calls := 0
	RegisterEinoProvider("eino-inv", func(_ context.Context, _ ProviderConfig) (EinoChatModel, error) {
		calls++
		return &fakeEinoModel{tag: "eino-inv"}, nil
	})
	defer unregisterEino("eino-inv")
	l := NewLoader(store, km)

	if _, _, err := l.LoadEinoModel(context.Background(), "tm-5"); err != nil {
		t.Fatalf("first: %v", err)
	}
	l.InvalidateEino("tm-5")
	if _, _, err := l.LoadEinoModel(context.Background(), "tm-5"); err != nil {
		t.Fatalf("second: %v", err)
	}
	if calls != 2 {
		t.Fatalf("factory called %d times, want 2 (invalidate forced rebuild)", calls)
	}
}

// unregisterEino removes a test-registered eino factory (mirrors unregister for
// the legacy registry).
func unregisterEino(name string) {
	einoRegistryMu.Lock()
	defer einoRegistryMu.Unlock()
	delete(einoRegistry, name)
}
