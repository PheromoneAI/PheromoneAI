// Package storage provides the object-store abstraction pheromoneai uses for
// binary blobs that don't belong in Postgres — chiefly Skill ZIP / SKILL.md
// content. The interface is consumer-defined (the plugin package depends on
// it); the concrete implementation lives in s3_minio.go.
//
// The storage URL is the canonical handle persisted in skills_registry
// .storage_url. It carries the bucket and key so any ObjectStore implementation
// can resolve a stored object without extra metadata. Format: s3://{bucket}/{key}.
package storage

import "context"

// StorageURL formats the canonical handle "s3://{bucket}/{key}" for a stored
// object. Callers that need to reconstruct a storage URL from a known bucket
// and key (e.g. the upload handler's public read endpoint) should use this
// instead of concatenating the scheme manually, so the format stays in sync
// with Put's return value.
func StorageURL(bucket, key string) string {
	return storageURL(bucket, key)
}

// ObjectStore is the S3/MinIO abstraction. Put stores a blob and returns the
// canonical storage URL; Get/Delete accept that same URL. Implementations MUST
// be safe for concurrent use.
type ObjectStore interface {
	// Put stores data under {bucket}/{key} and returns "s3://{bucket}/{key}".
	Put(ctx context.Context, bucket, key string, data []byte, contentType string) (storageURL string, err error)
	// Get fetches the blob at storageURL ("s3://{bucket}/{key}").
	Get(ctx context.Context, storageURL string) ([]byte, error)
	// Delete removes the blob at storageURL. A missing object is not an error.
	Delete(ctx context.Context, storageURL string) error
}
