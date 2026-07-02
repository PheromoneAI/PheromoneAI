//go:build integration

// Package upload_test exercises the avatar upload handler against a real MinIO
// container (testcontainers). The build tag keeps these out of the default test
// run; they require Docker and are gated by dbtest.SkipWithoutDocker.
package upload_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/config"
	"github.com/PheromoneAI/pheromoneai/internal/storage"
	"github.com/PheromoneAI/pheromoneai/internal/upload"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
)

func init() { gin.SetMode(gin.TestMode) }

const testUploadsBucket = "pheromoneai-uploads-test"

// uploadsEnv wires a real MinIO ObjectStore behind the upload handler, with a
// fake JWT middleware that admits requests only when Authorization is set (so
// the "unauthenticated" scenario can be exercised). The returned engine mounts
// POST /api/uploads on the protected group and GET /api/uploads/:key on the
// public group, mirroring cmd/admin wiring.
func uploadsEnv(t *testing.T) (*gin.Engine, *storage.MinIOStore, string) {
	t.Helper()
	ctx := context.Background()

	minioH := dbtest.NewMinIO(ctx, t)
	// Use a distinct uploads bucket from the Skill content bucket so the two
	// stores never collide; AutoCreate builds both on startup.
	store, err := storage.NewMinIOStore(ctx, config.ObjectStoreConfig{
		Endpoint:      minioH.Endpoint,
		AccessKey:     minioH.AccessKey,
		SecretKey:     minioH.SecretKey,
		Bucket:        minioH.Bucket,
		UploadsBucket: testUploadsBucket,
		Region:        "us-east-1",
		AutoCreate:    true,
	})
	if err != nil {
		t.Fatalf("NewMinIOStore: %v", err)
	}

	h := upload.NewHandler(store, testUploadsBucket, upload.HandlerConfig{})

	engine := gin.New()
	// Protected group: a minimal JWT stand-in. A real jwtMW would parse the
	// Bearer token and set user_id; here we only need to reject missing
	// Authorization so the 401 scenario is observable. Admitted requests get a
	// user_id so any handler that reads it (future use) is satisfied.
	protected := engine.Group("")
	protected.Use(func(c *gin.Context) {
		if c.GetHeader("Authorization") == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "message": "authentication required"})
			return
		}
		c.Set("user_id", "u_test")
		c.Next()
	})
	protected.POST("/api/uploads", h.Upload)
	// Public group: no JWT, no user_id injection.
	engine.GET("/api/uploads/:key", h.Download)
	return engine, store, testUploadsBucket
}

// multipartBody builds a multipart/form-data request body with a single "file"
// field. contentType is the part's Content-Type; filename drives the extension.
func multipartBody(t *testing.T, filename, contentType string, data []byte) (*bytes.Buffer, string) {
	t.Helper()
	body := &bytes.Buffer{}
	w := multipart.NewWriter(body)
	fw, err := w.CreatePart(map[string][]string{
		"Content-Disposition": {`form-data; name="file"; filename="` + filename + `"`},
		"Content-Type":        {contentType},
	})
	if err != nil {
		t.Fatalf("create part: %v", err)
	}
	if _, err := fw.Write(data); err != nil {
		t.Fatalf("write part: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}
	return body, w.FormDataContentType()
}

// pngBytes returns a valid 1x1 PNG so image/* validation passes.
func pngBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

// doUpload issues a POST /api/uploads with the given multipart body.
func doUpload(engine *gin.Engine, auth bool, body *bytes.Buffer, contentType string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/uploads", body)
	req.Header.Set("Content-Type", contentType)
	if auth {
		req.Header.Set("Authorization", "Bearer test-token")
	}
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	return w
}

func TestUpload_Success(t *testing.T) {
	engine, _, _ := uploadsEnv(t)

	png := pngBytes(t)
	body, ct := multipartBody(t, "avatar.png", "image/png", png)
	w := doUpload(engine, true, body, ct)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v; body=%s", err, w.Body.String())
	}
	if !strings.HasPrefix(resp.URL, "/api/uploads/") {
		t.Fatalf("url = %q, want /api/uploads/{key} prefix", resp.URL)
	}
	if !strings.HasSuffix(resp.URL, ".png") {
		t.Fatalf("url = %q, want .png extension preserved", resp.URL)
	}
}

func TestUpload_NonImage_415(t *testing.T) {
	engine, _, _ := uploadsEnv(t)

	body, ct := multipartBody(t, "note.txt", "text/plain", []byte("not an image"))
	w := doUpload(engine, true, body, ct)

	if w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, want 415; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "unsupported_media_type") {
		t.Fatalf("body = %s, want unsupported_media_type code", w.Body.String())
	}
}

func TestUpload_TooLarge_413(t *testing.T) {
	engine, _, _ := uploadsEnv(t)

	// 3MB of image/png data — exceeds the 2MB cap.
	big := make([]byte, 3<<20)
	for i := range big {
		big[i] = 'x'
	}
	body, ct := multipartBody(t, "big.png", "image/png", big)
	w := doUpload(engine, true, body, ct)

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413; body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "file_too_large") {
		t.Fatalf("body = %s, want file_too_large code", w.Body.String())
	}
}

func TestUpload_NoFile_400(t *testing.T) {
	engine, _, _ := uploadsEnv(t)

	// Empty multipart body with no "file" field.
	body := &bytes.Buffer{}
	w := multipart.NewWriter(body)
	_ = w.WriteField("dummy", "value")
	if err := w.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}
	rec := doUpload(engine, true, body, w.FormDataContentType())

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "invalid_request") {
		t.Fatalf("body = %s, want invalid_request code", rec.Body.String())
	}
}

func TestDownload_Success_CacheHeaders(t *testing.T) {
	engine, _, _ := uploadsEnv(t)

	png := pngBytes(t)
	body, ct := multipartBody(t, "avatar.png", "image/png", png)
	w := doUpload(engine, true, body, ct)
	if w.Code != http.StatusOK {
		t.Fatalf("upload setup failed: %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	// Public GET — no Authorization header.
	req := httptest.NewRequest(http.MethodGet, resp.URL, nil)
	gw := httptest.NewRecorder()
	engine.ServeHTTP(gw, req)

	if gw.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", gw.Code, gw.Body.String())
	}
	if got := gw.Header().Get("Content-Type"); got != "image/png" {
		t.Fatalf("Content-Type = %q, want image/png", got)
	}
	if got := gw.Header().Get("Cache-Control"); got != "immutable, max-age=31536000" {
		t.Fatalf("Cache-Control = %q, want immutable, max-age=31536000", got)
	}
	if !bytes.Equal(gw.Body.Bytes(), png) {
		t.Fatalf("body bytes mismatch: got %d bytes, want %d", gw.Body.Len(), len(png))
	}
}

func TestDownload_NotFound_404(t *testing.T) {
	engine, _, _ := uploadsEnv(t)

	req := httptest.NewRequest(http.MethodGet, "/api/uploads/doesnotexist.png", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body=%s", w.Code, w.Body.String())
	}
}

func TestUpload_Unauthenticated_401(t *testing.T) {
	engine, _, _ := uploadsEnv(t)

	png := pngBytes(t)
	body, ct := multipartBody(t, "avatar.png", "image/png", png)
	// No Authorization header.
	w := doUpload(engine, false, body, ct)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401; body=%s", w.Code, w.Body.String())
	}
}
