// Package redisstore wraps redis/go-redis/v9 with pheromoneai's pool sizing and
// startup validation (reachability + minimum server version). The package is
// named redisstore (not redis) to avoid colliding with the upstream import path
// github.com/redis/go-redis/v9.
package redisstore

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/PheromoneAI/pheromoneai/internal/config"
)

// ErrRedisTooOld is returned by Open when the server reports a version below
// the 7.0 minimum. pheromoneai relies on 7.0+ Streams persistence behavior.
var ErrRedisTooOld = errors.New("redis version >=7.0 required")

// minRedisVersion is the lowest server version pheromoneai supports. 7.0 brought
// Streams persistence hardening that StreamBridge depends on.
const minRedisVersion = "7.0"

// Client owns a go-redis client. The zero value is not usable; construct it
// with Open.
type Client struct {
	*redis.Client
	cfg config.RedisConfig
}

// Config is the configuration Open consumes. It is an alias of
// config.RedisConfig so cmd mains can pass cfg.Redis directly.
type Config = config.RedisConfig

// Open parses the URL, applies pool sizing, pings once, and verifies the server
// version is >= 7.0. Any failure returns an error; the client is closed on
// error.
func Open(ctx context.Context, cfg Config) (*Client, error) {
	opts, err := redis.ParseURL(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("parse redis url %q: %w", cfg.URL, err)
	}
	applyPoolDefaults(opts, cfg)

	rdb := redis.NewClient(opts)
	c := &Client{Client: rdb, cfg: cfg}

	if err := c.Ping(ctx); err != nil {
		_ = rdb.Close()
		return nil, fmt.Errorf("ping redis at %s: %w", cfg.URL, err)
	}
	if err := c.checkVersion(ctx); err != nil {
		_ = rdb.Close()
		return nil, err
	}

	slog.Info("redis connected",
		"url", redactURL(cfg.URL),
		"pool_size", opts.PoolSize,
	)
	return c, nil
}

// applyPoolDefaults layers pheromoneai's configured pool knobs onto the parsed
// options. A zero PoolSize means "use go-redis default (10*GOMAXPROCS)"; the
// other knobs override only when set.
func applyPoolDefaults(opts *redis.Options, cfg Config) {
	if cfg.PoolSize > 0 {
		opts.PoolSize = cfg.PoolSize
	}
	if cfg.MinIdleConns > 0 {
		opts.MinIdleConns = cfg.MinIdleConns
	}
	if cfg.DialTimeout > 0 {
		opts.DialTimeout = cfg.DialTimeout
	}
	if cfg.ReadTimeout > 0 {
		opts.ReadTimeout = cfg.ReadTimeout
	}
	if cfg.WriteTimeout > 0 {
		opts.WriteTimeout = cfg.WriteTimeout
	}
	// Password from env overrides any password embedded in the URL. This covers
	// deployments that inject secrets separately from the connection string.
	if cfg.Password != "" {
		opts.Password = cfg.Password
	}
}

// Ping verifies the client can reach Redis.
func (c *Client) Ping(ctx context.Context) error {
	if err := c.Client.Ping(ctx).Err(); err != nil {
		return err
	}
	return nil
}

// checkVersion fetches INFO server and rejects servers older than 7.0. It
// parses the raw INFO text rather than InfoMap so it does not depend on the
// section-key casing go-redis chooses for the outer map.
func (c *Client) checkVersion(ctx context.Context) error {
	raw, err := c.Info(ctx, "server").Result()
	if err != nil {
		return fmt.Errorf("query redis info at %s: %w", c.cfg.URL, err)
	}
	ver := parseInfoField(raw, "redis_version")
	if ver == "" {
		return fmt.Errorf("redis_version missing from INFO at %s", c.cfg.URL)
	}
	if !versionOK(ver, minRedisVersion) {
		return fmt.Errorf("%w: got %s at %s", ErrRedisTooOld, ver, c.cfg.URL)
	}
	slog.Info("redis version ok", "version", ver)
	return nil
}

// parseInfoField extracts the value of a `key:value` line from Redis INFO text.
// Returns "" when the key is absent.
func parseInfoField(info, key string) string {
	for _, line := range strings.Split(info, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, key+":") {
			return strings.TrimPrefix(line, key+":")
		}
	}
	return ""
}

// versionOK reports whether got >= want using semver-ish major.minor comparison.
// Patch and pre-release segments are ignored; "7.0.4" >= "7.0" is true.
func versionOK(got, want string) bool {
	g := parseMajorMinor(got)
	w := parseMajorMinor(want)
	if g.major != w.major {
		return g.major > w.major
	}
	return g.minor >= w.minor
}

type majorMinor struct{ major, minor int }

func parseMajorMinor(v string) majorMinor {
	// Strip any pre-release suffix (e.g. "7.0.0-rc1").
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	mm := majorMinor{}
	if len(parts) > 0 {
		mm.major, _ = strconv.Atoi(parts[0])
	}
	if len(parts) > 1 {
		mm.minor, _ = strconv.Atoi(parts[1])
	}
	return mm
}

// redactURL strips credentials from a redis URL for logging. It preserves the
// host/port/db so operators can still identify the target.
func redactURL(raw string) string {
	u, err := redis.ParseURL(raw)
	if err != nil {
		return raw // already invalid; let the caller's error carry it
	}
	scheme := "redis"
	if u.TLSConfig != nil {
		scheme = "rediss"
	}
	user := ""
	if u.Username != "" || u.Password != "" {
		user = "redacted@"
	}
	return fmt.Sprintf("%s://%s%s/%d", scheme, user, u.Addr, u.DB)
}

// Close releases the client. Idempotent; safe from a shutdown handler.
func (c *Client) Close() error {
	if c.Client == nil {
		return nil
	}
	err := c.Client.Close()
	slog.Info("redis client closed", "url", redactURL(c.cfg.URL))
	return err
}

// ShutdownTimeout is the deadline a main loop should give Close to drain. Kept
// here so every binary agrees on the graceful-shutdown window.
const ShutdownTimeout = 30 * time.Second
