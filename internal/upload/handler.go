// Package upload serves the avatar upload/download endpoints (POST /api/uploads
// JWT-protected, GET /api/uploads/{key} public). Uploaded images are stored in
// the isolated uploads bucket (config.ObjectStoreConfig.UploadsBucket) via the
// storage.ObjectStore abstraction; the returned relative URL is safe to persist
// in a user's avatar column because the key is unguessable and the object is
// non-sensitive.
//
// Routes are mounted by cmd/admin via Handler.Register: POST lands on the
// JWT-protected group, GET on the public group (login/share pages must render
// avatars without a session). See openspec change add-avatar-uploads.
package upload

import (
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/minio/minio-go/v7"

	"github.com/agentmesh/agentmesh/internal/crypto"
	"github.com/agentmesh/agentmesh/internal/storage"
	"github.com/agentmesh/agentmesh/pkg/httperr"
)

// MaxFileSize is the per-upload size cap (2 MiB). Avatar images are small; a
// larger cap would let a single upload consume disproportionate bucket + memory.
const MaxFileSize = 2 << 20

// keyEntropyBytes is the number of random bytes fed to RandomBase62 to produce
// the object key. 16 bytes → ~22 base62 chars; at 62^22 the keyspace is far
// beyond brute-force reach, so a public GET is safe even though it carries no
// per-request auth (spec: "key 用 RandomBase62 充分长度（≥10 字符）").
const keyEntropyBytes = 16

// cacheControlImmutable marks avatar responses as year-long immutable: the URL
// embeds a random key, so the bytes behind it never change (a new avatar gets a
// new key). Browsers + CDNs can cache without revalidation.
const cacheControlImmutable = "immutable, max-age=31536000"

// Handler serves POST /api/uploads (JWT) and GET /api/uploads/:key (public).
type Handler struct {
	store         storage.ObjectStore
	uploadsBucket string
	keyGen        func() (string, error)
	logger        *slog.Logger
}

// HandlerConfig carries optional overrides (random key generator, logger).
// Tests inject a deterministic keyGen; production leaves it nil to use
// crypto.RandomBase62.
type HandlerConfig struct {
	// KeyGen generates the random portion of the object key. Defaults to
	// crypto.RandomBase62(keyEntropyBytes).
	KeyGen func() (string, error)
	Logger *slog.Logger
}

// NewHandler builds an upload handler. store is the S3/MinIO ObjectStore;
// uploadsBucket is the isolated bucket for avatar uploads (must already exist —
// storage.NewMinIOStore verifies/creates it at startup). cfg carries optional
// overrides.
func NewHandler(store storage.ObjectStore, uploadsBucket string, cfg HandlerConfig) *Handler {
	h := &Handler{store: store, uploadsBucket: uploadsBucket,
		keyGen: cfg.KeyGen, logger: cfg.Logger}
	if h.keyGen == nil {
		h.keyGen = defaultKeyGen
	}
	if h.logger == nil {
		h.logger = slog.Default()
	}
	return h
}

func defaultKeyGen() (string, error) { return crypto.RandomBase62(keyEntropyBytes) }

// Register mounts POST /api/uploads on the JWT-protected group and
// GET /api/uploads/:key on the public group, mirroring the admin wiring
// (admin.MountUploads contract). The download route MUST sit on the public
// group so unauthenticated pages (login/share) can render avatars.
func (h *Handler) Register(protected, public *gin.RouterGroup) {
	protected.POST("/api/uploads", h.Upload)
	public.GET("/api/uploads/:key", h.Download)
}

// Upload handles POST /api/uploads. It accepts a single multipart "file" field,
// validates it is an image ≤2MB, and stores it under a random key in the uploads
// bucket. On success it returns 200 {"url":"/api/uploads/{key}"}.
func (h *Handler) Upload(c *gin.Context) {
	// Cap the body before reading so an oversized upload is rejected at the
	// 2MB boundary, not the global 10MB BodyLimit. MaxBytesReader wraps the
	// existing reader (already capped at MaxBodyBytes); the tighter limit wins.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, MaxFileSize)

	fileHeader, err := c.FormFile("file")
	if err != nil {
		// A *http.MaxBytesError (oversize) surfaces here too, but the read
		// below also double-checks the size; either way we classify it as
		// file_too_large when the cause is size, else invalid_request.
		if isMaxBytesError(err) {
			httperr.Respond(c, httperr.New(http.StatusRequestEntityTooLarge, "file_too_large",
				"uploaded file exceeds the 2MB limit"))
			return
		}
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_request",
			"multipart 'file' field is required"))
		return
	}

	contentType := fileHeader.Header.Get("Content-Type")
	if !strings.HasPrefix(contentType, "image/") {
		httperr.Respond(c, httperr.New(http.StatusUnsupportedMediaType, "unsupported_media_type",
			"file must be an image (image/*)"))
		return
	}

	// fileHeader.Size is the Content-Length of the part; re-check after reading
	// to defend against a part that lies about its size.
	if fileHeader.Size > MaxFileSize {
		httperr.Respond(c, httperr.New(http.StatusRequestEntityTooLarge, "file_too_large",
			"uploaded file exceeds the 2MB limit"))
		return
	}

	file, err := fileHeader.Open()
	if err != nil {
		h.logger.WarnContext(c, "open upload part failed", "error", err.Error())
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_request",
			"cannot open uploaded file"))
		return
	}
	defer func() { _ = file.Close() }()

	// LimitReader(+1) lets us detect an oversize part without buffering all of
	// it when the client under-reports the length.
	data, err := io.ReadAll(io.LimitReader(file, MaxFileSize+1))
	if err != nil {
		if isMaxBytesError(err) {
			httperr.Respond(c, httperr.New(http.StatusRequestEntityTooLarge, "file_too_large",
				"uploaded file exceeds the 2MB limit"))
			return
		}
		h.logger.WarnContext(c, "read upload part failed", "error", err.Error())
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_request",
			"cannot read uploaded file"))
		return
	}
	if int64(len(data)) > MaxFileSize {
		httperr.Respond(c, httperr.New(http.StatusRequestEntityTooLarge, "file_too_large",
			"uploaded file exceeds the 2MB limit"))
		return
	}

	// key = RandomBase62 + lowercased original extension (so .PNG and .png
	// share one canonical form). An empty extension is allowed.
	ext := strings.ToLower(filepath.Ext(fileHeader.Filename))
	key, err := h.keyGen()
	if err != nil {
		h.logger.ErrorContext(c, "generate upload key failed", "error", err.Error())
		httperr.Respond(c, httperr.ErrInternal)
		return
	}
	key += ext

	if _, err := h.store.Put(c.Request.Context(), h.uploadsBucket, key, data, contentType); err != nil {
		h.logger.ErrorContext(c, "store upload failed", "key", key, "error", err.Error())
		httperr.Respond(c, httperr.ErrInternal)
		return
	}

	h.logger.InfoContext(c, "avatar_uploaded", "key", key, "size", len(data), "content_type", contentType)
	c.JSON(http.StatusOK, gin.H{"url": "/api/uploads/" + key})
}

// Download handles GET /api/uploads/:key (public, no JWT). It reads the object
// from the uploads bucket and returns the bytes with a Content-Type inferred
// from the key's extension and an immutable year-long Cache-Control. A missing
// key yields 404.
func (h *Handler) Download(c *gin.Context) {
	key := c.Param("key")
	if key == "" {
		httperr.Respond(c, httperr.ErrNotFound)
		return
	}

	data, err := h.store.Get(c.Request.Context(), storageURL(h.uploadsBucket, key))
	if err != nil {
		if isObjectNotFound(err) {
			httperr.Respond(c, httperr.ErrNotFound)
			return
		}
		h.logger.ErrorContext(c, "fetch upload failed", "key", key, "error", err.Error())
		httperr.Respond(c, httperr.ErrInternal)
		return
	}

	// Infer Content-Type from the extension; fall back to sniffing the bytes
	// (http.DetectContentType) so a misnamed file still returns a usable type,
	// and finally to application/octet-stream.
	contentType := mime.TypeByExtension(filepath.Ext(key))
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}

	c.Header("Cache-Control", cacheControlImmutable)
	c.Data(http.StatusOK, contentType, data)
}

// storageURL mirrors storage.storageURL ("s3://{bucket}/{key}"). It is
// reproduced here (rather than exported from storage) because Get's contract is
// the canonical handle and the format is documented on ObjectStore.Get; a local
// helper keeps the upload package decoupled from storage internals.
func storageURL(bucket, key string) string {
	return "s3://" + bucket + "/" + key
}

// isMaxBytesError reports whether err came from http.MaxBytesReader. The type
// moved across Go versions; errors.As covers both.
func isMaxBytesError(err error) bool {
	var mbe *http.MaxBytesError
	return errors.As(err, &mbe)
}

// isObjectNotFound reports whether err is an S3 "no such key" response. minio-go
// surfaces GetObject misses as *minio.ErrorResponse with Code=NoSuchKey (or a
// 404 StatusCode). Both shapes map to a 404 for the caller.
func isObjectNotFound(err error) bool {
	var er minio.ErrorResponse
	if errors.As(err, &er) {
		return er.Code == "NoSuchKey" || er.StatusCode == http.StatusNotFound
	}
	// Some paths wrap the response in the pointer type; check that too.
	var per *minio.ErrorResponse
	if errors.As(err, &per) {
		return per.Code == "NoSuchKey" || per.StatusCode == http.StatusNotFound
	}
	return false
}
