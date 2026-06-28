package crypto

import (
	"errors"
	"strconv"
	"testing"
	"time"
)

// Scenario: sign-verify 往返。
func TestHMAC_SignVerifyRoundTrip(t *testing.T) {
	sk := "agent-secret-key"
	body := []byte(`{"prompt":"hello"}`)
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := "abc123"

	sig := SignRequest(sk, body, ts, nonce)
	if sig == "" {
		t.Fatal("signature is empty")
	}

	if err := VerifyRequest(sk, body, ts, nonce, sig); err != nil {
		t.Fatalf("VerifyRequest: %v", err)
	}
}

// Scenario: body 改动 → 验签失败。
func TestHMAC_BodyTamperFails(t *testing.T) {
	sk := "agent-secret-key"
	body := []byte(`{"prompt":"hello"}`)
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := "abc123"
	sig := SignRequest(sk, body, ts, nonce)

	tampered := []byte(`{"prompt":"evil"}`)
	if err := VerifyRequest(sk, tampered, ts, nonce, sig); !errors.Is(err, ErrHMACVerify) {
		t.Errorf("tampered body should fail with ErrHMACVerify, got: %v", err)
	}
}

// Scenario: nonce 改动 → 验签失败。
func TestHMAC_NonceTamperFails(t *testing.T) {
	sk := "k"
	body := []byte("b")
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	sig := SignRequest(sk, body, ts, "nonce1")

	if err := VerifyRequest(sk, body, ts, "nonce2", sig); !errors.Is(err, ErrHMACVerify) {
		t.Errorf("tampered nonce should fail, got: %v", err)
	}
}

// Scenario: 错误 secretKey → 验签失败。
func TestHMAC_WrongSecretFails(t *testing.T) {
	body := []byte("b")
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	sig := SignRequest("correct", body, ts, "n")

	if err := VerifyRequest("wrong", body, ts, "n", sig); !errors.Is(err, ErrHMACVerify) {
		t.Errorf("wrong secret should fail, got: %v", err)
	}
}

// Scenario: 时间戳过期（>5min）→ 失败。
func TestHMAC_StaleTimestampFails(t *testing.T) {
	body := []byte("b")
	staleTS := strconv.FormatInt(time.Now().Unix()-600, 10) // 10 min ago
	sig := SignRequest("k", body, staleTS, "n")

	if err := VerifyRequest("k", body, staleTS, "n", sig); !errors.Is(err, ErrHMACVerify) {
		t.Errorf("stale timestamp should fail, got: %v", err)
	}
}

// Scenario: 时间戳非数字 → 失败。
func TestHMAC_NonNumericTimestampFails(t *testing.T) {
	body := []byte("b")
	sig := SignRequest("k", body, "not-a-number", "n")

	if err := VerifyRequest("k", body, "not-a-number", "n", sig); !errors.Is(err, ErrHMACVerify) {
		t.Errorf("non-numeric timestamp should fail, got: %v", err)
	}
}

// Scenario: 签名非合法 base64 → 失败。
func TestHMAC_InvalidSignatureBase64Fails(t *testing.T) {
	body := []byte("b")
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	if err := VerifyRequest("k", body, ts, "n", "!!!not-base64!!!"); !errors.Is(err, ErrHMACVerify) {
		t.Errorf("invalid base64 signature should fail, got: %v", err)
	}
}

// Scenario: 签名串格式稳定（同输入同输出，便于外部接入方对照实现）。
func TestHMAC_DeterministicForSameInput(t *testing.T) {
	a := SignRequest("k", []byte("body"), "1000", "n")
	b := SignRequest("k", []byte("body"), "1000", "n")
	if a != b {
		t.Errorf("HMAC must be deterministic for identical input: %q vs %q", a, b)
	}
}
