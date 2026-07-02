//go:build integration

// Package dbtest spins up ephemeral PostgreSQL (with pgvector) and Redis
// containers for integration tests. Tests that use it MUST carry the
// `integration` build tag and call SkipWithoutDocker at the top.
//
// The PostgreSQL container uses the pgvector/pgvector:pg16 image so the `vector`
// extension is available without a separate install step. Migrations are applied
// via the embedded migrations.Files FS so tests do not depend on the on-disk
// migrations/ path.
package dbtest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5" // registers the "pgx5" driver
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/PheromoneAI/pheromoneai/migrations"
)

const (
	pgImage    = "pgvector/pgvector:pg16"
	redisImage = "redis:7"
	minioImage = "minio/minio:latest"

	pgUser     = "pheromoneai"
	pgPassword = "pheromoneai"
	pgDatabase = "pheromoneai"

	minioUser     = "minioadmin"
	minioPassword = "minioadmin"
	minioBucket   = "pheromoneai-skills"
)

// PostgresHandle holds a started PG container and its connection string.
type PostgresHandle struct {
	// ConnString is a postgres:// URL (sslmode=disable) usable by both pgx and
	// the pgx5 migrate driver.
	ConnString string
}

// NewPostgres starts a pgvector-enabled PostgreSQL 16 container and returns its
// connection string. The container is torn down via t.Cleanup. It skips the
// test (rather than fatalling) when Docker is unavailable.
func NewPostgres(ctx context.Context, t *testing.T) PostgresHandle {
	t.Helper()
	SkipWithoutDocker(t)

	pgC, err := postgres.Run(ctx, pgImage,
		postgres.WithDatabase(pgDatabase),
		postgres.WithUsername(pgUser),
		postgres.WithPassword(pgPassword),
		testcontainers.WithWaitStrategy(
			// Wait for both the server log AND the mapped port to be listening.
			// The port check is required on Rancher Desktop / Docker Desktop,
			// where the host-side port forward lags behind the in-container
			// "ready to accept connections" log by a beat.
			wait.ForAll(
				wait.ForLog("database system is ready to accept connections").
					WithOccurrence(2),
				wait.ForExposedPort(),
			).WithStartupTimeout(60*time.Second),
		),
	)
	if err != nil {
		t.Fatalf("start postgres container: %v", err)
	}
	t.Cleanup(func() {
		_ = pgC.Terminate(ctx)
	})

	connStr, err := pgC.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("postgres connection string: %v", err)
	}
	return PostgresHandle{ConnString: connStr}
}

// Migrate applies all embedded up migrations to the given database URL. The URL
// may use either the postgres:// or pgx5:// scheme; we normalize to pgx5:// so
// the registered pgx/v5 driver is selected. It fatals on any migration error so
// a broken migration fails the test loudly.
func Migrate(t *testing.T, dbURL string) {
	t.Helper()

	src, err := iofs.New(migrations.Files, ".")
	if err != nil {
		t.Fatalf("build migrate source: %v", err)
	}
	dbDriver, err := database.Open(toPgx5URL(dbURL))
	if err != nil {
		t.Fatalf("open migrate pgx5 driver: %v", err)
	}
	m, err := migrate.NewWithInstance("iofs", src, "pgx5", dbDriver)
	if err != nil {
		t.Fatalf("init migrate: %v", err)
	}
	defer func() { _, _ = m.Close() }()

	if err := m.Up(); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("migrate up: %v", err)
	}
}

// toPgx5URL swaps a postgres:// scheme for pgx5:// so database.Open selects the
// pgx/v5 driver. Other schemes pass through unchanged.
func toPgx5URL(u string) string {
	if strings.HasPrefix(u, "postgres://") {
		return "pgx5://" + strings.TrimPrefix(u, "postgres://")
	}
	return u
}

// RedisHandle holds a started Redis container and its URL.
type RedisHandle struct {
	URL string
}

// NewRedis starts a Redis 7 container and returns its URL. The container is
// torn down via t.Cleanup. It skips the test when Docker is unavailable.
func NewRedis(ctx context.Context, t *testing.T) RedisHandle {
	t.Helper()
	SkipWithoutDocker(t)

	redisC, err := tcredis.Run(ctx, redisImage)
	if err != nil {
		t.Fatalf("start redis container: %v", err)
	}
	t.Cleanup(func() {
		_ = redisC.Terminate(ctx)
	})

	url, err := redisC.ConnectionString(ctx)
	if err != nil {
		t.Fatalf("redis connection string: %v", err)
	}
	return RedisHandle{URL: url}
}

// MinIOHandle holds a started MinIO container's endpoint + credentials. The
// endpoint is host:port (no scheme); tests build an ObjectStoreConfig from it.
type MinIOHandle struct {
	Endpoint  string
	AccessKey string
	SecretKey string
	Bucket    string
}

// NewMinIO starts a MinIO container (S3-compatible) and returns its endpoint +
// credentials. The container is torn down via t.Cleanup. It skips the test when
// Docker is unavailable. The bucket is NOT created here — the ObjectStore's
// auto-create path (or the test) creates it.
func NewMinIO(ctx context.Context, t *testing.T) MinIOHandle {
	t.Helper()
	SkipWithoutDocker(t)

	req := testcontainers.ContainerRequest{
		Image:        minioImage,
		ExposedPorts: []string{"9000/tcp"},
		Env: map[string]string{
			"MINIO_ROOT_USER":     minioUser,
			"MINIO_ROOT_PASSWORD": minioPassword,
		},
		Cmd: []string{"server", "/data"},
		WaitingFor: wait.ForAll(
			wait.ForLog("API: ").WithOccurrence(1),
			wait.ForExposedPort(),
		).WithStartupTimeout(60 * time.Second),
	}
	c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		t.Fatalf("start minio container: %v", err)
	}
	t.Cleanup(func() { _ = c.Terminate(ctx) })

	host, err := c.Host(ctx)
	if err != nil {
		t.Fatalf("minio host: %v", err)
	}
	port, err := c.MappedPort(ctx, "9000")
	if err != nil {
		t.Fatalf("minio port: %v", err)
	}
	return MinIOHandle{
		Endpoint:  host + ":" + port.Port(),
		AccessKey: minioUser,
		SecretKey: minioPassword,
		Bucket:    minioBucket,
	}
}
