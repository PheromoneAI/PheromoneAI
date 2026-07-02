//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/storage"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

// Scenario: NewMinIOStore 启动期校验/创建 uploads bucket（与 skills bucket 同样的
// AutoCreate 逻辑）。WHEN AutoCreate=true 且 uploads bucket 不存在 THEN 系统 SHALL
// 创建它，且与 skills bucket 隔离（两个不同 bucket 名）。
func TestNewMinIOStore_AutoCreatesUploadsBucket(t *testing.T) {
	ctx := context.Background()
	minioH := dbtest.NewMinIO(ctx, t)

	// 用两个不同的 bucket 名，验证都被自动创建。
	const (
		skillsBucket  = "pheromoneai-skills-test"
		uploadsBucket = "pheromoneai-uploads-test"
	)
	store, err := storage.NewMinIOStore(ctx, config.ObjectStoreConfig{
		Endpoint:      minioH.Endpoint,
		AccessKey:     minioH.AccessKey,
		SecretKey:     minioH.SecretKey,
		Bucket:        skillsBucket,
		UploadsBucket: uploadsBucket,
		Region:        "us-east-1",
		AutoCreate:    true,
	})
	if err != nil {
		t.Fatalf("NewMinIOStore: %v", err)
	}

	// 两个 bucket 都应存在：通过 Put 验证可写——若 bucket 未创建，Put 会失败。
	for _, c := range []struct {
		name, bucket, key, ct string
	}{
		{"skills", skillsBucket, "skl-x/SKILL.md", "text/markdown"},
		{"uploads", uploadsBucket, "avatars/u-1.png", "image/png"},
	} {
		url, err := store.Put(ctx, c.bucket, c.key, []byte("payload"), c.ct)
		if err != nil {
			t.Fatalf("Put into %s bucket: %v", c.name, err)
		}
		if got := storeURLBucket(url); got != c.bucket {
			t.Fatalf("%s bucket isolation: url=%q want bucket %q got %q", c.name, url, c.bucket, got)
		}
	}
}

// Scenario: AutoCreate=false 且 uploads bucket 缺失 THEN NewMinIOStore SHALL 返回
// ErrBucketMissing（与 skills bucket 缺失同等）。
func TestNewMinIOStore_UploadsBucketMissing_NoAutoCreate(t *testing.T) {
	ctx := context.Background()
	minioH := dbtest.NewMinIO(ctx, t)

	// skills bucket 预先创建（用 AutoCreate 一次性建好），只让 uploads 缺失。
	if _, err := storage.NewMinIOStore(ctx, config.ObjectStoreConfig{
		Endpoint:      minioH.Endpoint,
		AccessKey:     minioH.AccessKey,
		SecretKey:     minioH.SecretKey,
		Bucket:        "pheromoneai-skills-prep",
		UploadsBucket: "pheromoneai-skills-prep", // 同名占位，确保 skills bucket 存在
		Region:        "us-east-1",
		AutoCreate:    true,
	}); err != nil {
		t.Fatalf("prep NewMinIOStore: %v", err)
	}

	// 现在 skills bucket 存在，uploads bucket 不存在，AutoCreate=false → 应报错。
	_, err := storage.NewMinIOStore(ctx, config.ObjectStoreConfig{
		Endpoint:      minioH.Endpoint,
		AccessKey:     minioH.AccessKey,
		SecretKey:     minioH.SecretKey,
		Bucket:        "pheromoneai-skills-prep",
		UploadsBucket: "pheromoneai-uploads-missing",
		Region:        "us-east-1",
		AutoCreate:    false,
	})
	if err == nil {
		t.Fatal("NewMinIOStore with missing uploads bucket and AutoCreate=false: err = nil, want error")
	}
}

// storeURLBucket 提取 s3://bucket/key 的 bucket 段，用于断言隔离性。
func storeURLBucket(u string) string {
	// 形如 s3://bucket/key...；去掉 scheme 后取第一个 "/" 之前的部分。
	const scheme = "s3://"
	if len(u) <= len(scheme) {
		return ""
	}
	rest := u[len(scheme):]
	for i := 0; i < len(rest); i++ {
		if rest[i] == '/' {
			return rest[:i]
		}
	}
	return rest
}
