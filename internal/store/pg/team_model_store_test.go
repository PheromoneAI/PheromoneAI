//go:build integration

package pg_test

import (
	"context"
	"errors"
	"testing"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
	"github.com/PheromoneAI/pheromoneai/internal/model"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
)

// modelTestCipher builds a 32-byte AES-256 cipher for integration tests.
func modelTestCipher(t *testing.T) *crypto.Cipher {
	t.Helper()
	c, err := crypto.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	return c
}

// seedTeamForModels inserts a team + creator so team_models.team_id / created_by
// have valid FK targets. Reuses the t1/u_owner rows if a prior test seeded them.
func seedTeamForModels(t *testing.T, c *pg.Client) {
	t.Helper()
	ctx := context.Background()
	_, err := c.Pool.Exec(ctx, `
		INSERT INTO users (user_id) VALUES ('u_owner') ON CONFLICT DO NOTHING;
		INSERT INTO teams (team_id, name, created_by) VALUES ('t1','Team1','u_owner') ON CONFLICT DO NOTHING;
	`)
	if err != nil {
		t.Fatalf("seed team: %v", err)
	}
}

// Scenario: 完整 CRUD 流程——create → get → list → update → delete，密钥加解密往返。
func TestTeamModelStore_CRUDRoundTrip(t *testing.T) {
	c := newMigratedClient(t)
	seedTeamForModels(t, c)
	store := pg.NewTeamModelStore(c.Pool)
	km := model.NewKeyManager(modelTestCipher(t))
	ctx := context.Background()

	// Create with an encrypted key.
	enc, err := km.EncryptAPIKey("sk-ant-api03-roundtrip")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	row, err := store.CreateModel(ctx, model.CreateModelParams{
		ID: "tm-rt", TeamID: "t1", Name: "Claude", Provider: "anthropic",
		ModelName: "claude-sonnet-4-6", APIKeyEncrypted: enc,
		DefaultMaxTokens: 4096, DefaultTemperature: 0.7, DefaultTopP: 1.0,
		Enabled: true, CreatedBy: "u_owner",
	})
	if err != nil {
		t.Fatalf("CreateModel: %v", err)
	}
	if row.ID != "tm-rt" || row.Provider != "anthropic" {
		t.Fatalf("created row = %+v", row)
	}

	// Get.
	got, err := store.GetModel(ctx, "t1", "tm-rt")
	if err != nil {
		t.Fatalf("GetModel: %v", err)
	}
	// Decrypt the stored ciphertext and confirm it round-trips.
	plain, err := km.DecryptAPIKey(got.APIKeyEncrypted)
	if err != nil {
		t.Fatalf("DecryptAPIKey: %v", err)
	}
	if plain != "sk-ant-api03-roundtrip" {
		t.Fatalf("decrypted = %q, want sk-ant-api03-roundtrip", plain)
	}

	// List.
	list, err := store.ListModels(ctx, "t1")
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("list len = %d, want 1", len(list))
	}

	// Update (rotate key + disable).
	newEnc, _ := km.EncryptAPIKey("sk-rotated-9999")
	enabled := false
	updated, err := store.UpdateModel(ctx, "t1", "tm-rt", model.UpdateModelParams{
		APIKeyEncrypted: &newEnc,
		Enabled:         &enabled,
	})
	if err != nil {
		t.Fatalf("UpdateModel: %v", err)
	}
	if updated.Enabled {
		t.Fatal("updated row still enabled")
	}
	rotated, _ := km.DecryptAPIKey(updated.APIKeyEncrypted)
	if rotated != "sk-rotated-9999" {
		t.Fatalf("rotated = %q, want sk-rotated-9999", rotated)
	}

	// Delete.
	if err := store.DeleteModel(ctx, "t1", "tm-rt"); err != nil {
		t.Fatalf("DeleteModel: %v", err)
	}
	if _, err := store.GetModel(ctx, "t1", "tm-rt"); !errors.Is(err, model.ErrModelNotFound) {
		t.Fatalf("after delete, GetModel err = %v, want ErrModelNotFound", err)
	}
}

// Scenario: 密钥旋转后旧数据解密失败（用另一把密钥的 store 解不开旧密文）。
func TestTeamModelStore_KeyRotationBreaksOldCiphertext(t *testing.T) {
	c := newMigratedClient(t)
	seedTeamForModels(t, c)
	store := pg.NewTeamModelStore(c.Pool)
	ctx := context.Background()

	oldKey, _ := crypto.NewCipher(bytesFilled(32, 1)) // key A
	oldKM := model.NewKeyManager(oldKey)
	enc, _ := oldKM.EncryptAPIKey("sk-original")
	if _, err := store.CreateModel(ctx, model.CreateModelParams{
		ID: "tm-rot", TeamID: "t1", Name: "Old", Provider: "openai",
		ModelName: "gpt-4o", APIKeyEncrypted: enc,
		DefaultMaxTokens: 4096, DefaultTemperature: 0.7, DefaultTopP: 1.0,
		Enabled: true, CreatedBy: "u_owner",
	}); err != nil {
		t.Fatalf("CreateModel: %v", err)
	}

	// A new key (key B) cannot decrypt the old ciphertext.
	newKey, _ := crypto.NewCipher(bytesFilled(32, 2))
	newKM := model.NewKeyManager(newKey)
	row, _ := store.GetModel(ctx, "t1", "tm-rot")
	if _, err := newKM.DecryptAPIKey(row.APIKeyEncrypted); !errors.Is(err, model.ErrDecryptionFailed) {
		t.Fatalf("err = %v, want ErrDecryptionFailed", err)
	}
	// The original key still can.
	if plain, err := oldKM.DecryptAPIKey(row.APIKeyEncrypted); err != nil || plain != "sk-original" {
		t.Fatalf("old key decrypt: plain=%q err=%v", plain, err)
	}
}

// Scenario: CountAgentsUsingModel / ListAgentsUsingModel——有 Agent 引用模型时计数>0。
func TestTeamModelStore_AgentsUsingModel(t *testing.T) {
	c := newMigratedClient(t)
	seedTeamForModels(t, c)
	store := pg.NewTeamModelStore(c.Pool)
	km := model.NewKeyManager(modelTestCipher(t))
	ctx := context.Background()

	enc, _ := km.EncryptAPIKey("sk-x")
	if _, err := store.CreateModel(ctx, model.CreateModelParams{
		ID: "tm-use", TeamID: "t1", Name: "Used", Provider: "qwen",
		ModelName: "qwen-max", APIKeyEncrypted: enc,
		DefaultMaxTokens: 4096, DefaultTemperature: 0.7, DefaultTopP: 1.0,
		Enabled: true, CreatedBy: "u_owner",
	}); err != nil {
		t.Fatalf("CreateModel: %v", err)
	}
	// Insert an agent whose model_name references the model id (the 0008 FK).
	if _, err := c.Pool.Exec(ctx, `
		INSERT INTO agents (agent_id, name, team_id, model_name, created_by)
		VALUES ('agent_use', 'writer', 't1', 'tm-use', 'u_owner')
	`); err != nil {
		t.Fatalf("seed agent: %v", err)
	}

	count, err := store.CountAgentsUsingModel(ctx, "tm-use")
	if err != nil {
		t.Fatalf("CountAgentsUsingModel: %v", err)
	}
	if count != 1 {
		t.Fatalf("count = %d, want 1", count)
	}
	refs, err := store.ListAgentsUsingModel(ctx, "tm-use")
	if err != nil {
		t.Fatalf("ListAgentsUsingModel: %v", err)
	}
	if len(refs) != 1 || refs[0].Name != "writer" {
		t.Fatalf("refs = %+v, want [{writer}]", refs)
	}
}

// Scenario: 软删 Agent 不计入引用（CountAgentsUsingModel 过滤 deleted_at）。
func TestTeamModelStore_SoftDeletedAgentNotCounted(t *testing.T) {
	c := newMigratedClient(t)
	seedTeamForModels(t, c)
	store := pg.NewTeamModelStore(c.Pool)
	km := model.NewKeyManager(modelTestCipher(t))
	ctx := context.Background()

	enc, _ := km.EncryptAPIKey("sk-y")
	store.CreateModel(ctx, model.CreateModelParams{
		ID: "tm-sd", TeamID: "t1", Name: "SD", Provider: "openai",
		ModelName: "gpt-4o", APIKeyEncrypted: enc,
		DefaultMaxTokens: 4096, DefaultTemperature: 0.7, DefaultTopP: 1.0,
		Enabled: true, CreatedBy: "u_owner",
	})
	c.Pool.Exec(ctx, `INSERT INTO agents (agent_id, name, team_id, model_name, created_by) VALUES ('a_sd','gone','t1','tm-sd','u_owner')`)
	c.Pool.Exec(ctx, `UPDATE agents SET deleted_at = NOW() WHERE agent_id = 'a_sd'`)

	count, _ := store.CountAgentsUsingModel(ctx, "tm-sd")
	if count != 0 {
		t.Fatalf("soft-deleted agent counted: %d, want 0", count)
	}
}

// bytesFilled returns an n-byte slice filled with v (distinct test keys).
func bytesFilled(n int, v byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = v
	}
	return b
}
