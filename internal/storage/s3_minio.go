package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/PheromoneAI/pheromoneai/internal/config"
)

// storageScheme is the URL prefix ObjectStore implementations recognize.
const storageScheme = "s3"

// ErrBucketMissing signals the configured bucket does not exist and AutoCreate
// is false, so the store cannot start.
var ErrBucketMissing = errors.New("object store bucket does not exist")

// MinIOStore is the S3/MinIO ObjectStore implementation. minio-go speaks the
// S3 protocol, so it works against AWS S3, MinIO, Tencent COS, and Aliyun OSS
// alike. A single client + bucket serve all Skill content; the bucket is
// verified (or created) once at construction.
type MinIOStore struct {
	client *minio.Client
	bucket string
}

// Compile-time check: *MinIOStore satisfies ObjectStore.
var _ ObjectStore = (*MinIOStore)(nil)

// NewMinIOStore builds a MinIOStore against cfg. It pings the endpoint, then
// verifies the Skill content bucket (cfg.Bucket) and the avatar uploads bucket
// (cfg.UploadsBucket) both exist; when AutoCreate is true a missing bucket is
// created, otherwise a missing bucket returns ErrBucketMissing (so the caller
// can fail-fast at startup). The two buckets are isolated so a misconfigured
// upload cannot overwrite Skill content; if they happen to be the same name the
// second BucketExists check is a no-op.
func NewMinIOStore(ctx context.Context, cfg config.ObjectStoreConfig) (*MinIOStore, error) {
	cli, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure: cfg.UseSSL,
		Region: cfg.Region,
	})
	if err != nil {
		return nil, fmt.Errorf("build minio client for %s: %w", cfg.Endpoint, err)
	}

	if err := ensureBucket(ctx, cli, cfg.Bucket, cfg); err != nil {
		return nil, err
	}
	// UploadsBucket may be empty when the caller does not need avatar uploads
	// (e.g. tests or callers that don't need avatar uploads); only verify it
	// when configured. In production admin/worker this field is filled by
	// requireObjectStore / SetDefault, so the branch is a safety net for
	// callers that genuinely opt out of uploads.
	if cfg.UploadsBucket != "" {
		if err := ensureBucket(ctx, cli, cfg.UploadsBucket, cfg); err != nil {
			return nil, err
		}
	}

	return &MinIOStore{client: cli, bucket: cfg.Bucket}, nil
}

// ensureBucket verifies that name exists on the endpoint, creating it when
// AutoCreate is true. A missing bucket with AutoCreate=false yields
// ErrBucketMissing so the caller can fail-fast at startup. It is shared between
// the Skill content bucket and the uploads bucket so both get identical
// verify-or-create semantics.
func ensureBucket(ctx context.Context, cli *minio.Client, name string, cfg config.ObjectStoreConfig) error {
	exists, err := cli.BucketExists(ctx, name)
	if err != nil {
		return fmt.Errorf("check bucket %s on %s: %w", name, cfg.Endpoint, err)
	}
	if exists {
		return nil
	}
	if !cfg.AutoCreate {
		return fmt.Errorf("%w: %s (set object_store.auto_create to create it)", ErrBucketMissing, name)
	}
	if err := cli.MakeBucket(ctx, name, minio.MakeBucketOptions{Region: cfg.Region}); err != nil {
		return fmt.Errorf("create bucket %s on %s: %w", name, cfg.Endpoint, err)
	}
	slog.Info("object store bucket auto-created", "bucket", name, "endpoint", cfg.Endpoint)
	return nil
}

// Put uploads data under {bucket}/{key} and returns "s3://{bucket}/{key}".
func (s *MinIOStore) Put(ctx context.Context, bucket, key string, data []byte, contentType string) (string, error) {
	if bucket == "" {
		bucket = s.bucket
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	if _, err := s.client.PutObject(ctx, bucket, key, bytes.NewReader(data), int64(len(data)), minio.PutObjectOptions{
		ContentType: contentType,
	}); err != nil {
		return "", fmt.Errorf("put s3://%s/%s: %w", bucket, key, err)
	}
	return storageURL(bucket, key), nil
}

// Get fetches the blob at storageURL.
func (s *MinIOStore) Get(ctx context.Context, storageURL string) ([]byte, error) {
	bucket, key, err := parseStorageURL(storageURL)
	if err != nil {
		return nil, err
	}
	obj, err := s.client.GetObject(ctx, bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("get %s: %w", storageURL, err)
	}
	defer func() { _ = obj.Close() }()
	data, err := io.ReadAll(obj)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", storageURL, err)
	}
	return data, nil
}

// Delete removes the blob at storageURL. A missing object is not an error.
func (s *MinIOStore) Delete(ctx context.Context, storageURL string) error {
	bucket, key, err := parseStorageURL(storageURL)
	if err != nil {
		return err
	}
	if err := s.client.RemoveObject(ctx, bucket, key, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("delete %s: %w", storageURL, err)
	}
	return nil
}

// storageURL formats the canonical handle for a stored object.
func storageURL(bucket, key string) string {
	return fmt.Sprintf("%s://%s/%s", storageScheme, bucket, key)
}

// parseStorageURL splits "s3://{bucket}/{key}" into its parts. The key may
// contain slashes (e.g. "{skill_id}/SKILL.md"); only the first path segment is
// the bucket.
func parseStorageURL(raw string) (bucket, key string, err error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", "", fmt.Errorf("parse storage url %q: %w", raw, err)
	}
	if u.Scheme != storageScheme {
		return "", "", fmt.Errorf("unsupported storage url scheme %q (want %s)", u.Scheme, storageScheme)
	}
	bucket = u.Host
	key = strings.TrimPrefix(u.Path, "/")
	if bucket == "" || key == "" {
		return "", "", fmt.Errorf("malformed storage url %q (need %s://bucket/key)", raw, storageScheme)
	}
	return bucket, key, nil
}
