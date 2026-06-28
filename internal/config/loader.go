package config

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/afero"
	"github.com/spf13/viper"
)

// EnvVarPrefix is the env-var namespace Load binds over the merged YAML.
const EnvVarPrefix = "AGENTMESH"

// EnvEnvVar selects the environment overlay (configs/{value}.yaml).
const EnvEnvVar = "AGENTMESH_ENV"

// defaultConfigDir is the base directory searched for configs/default.yaml and
// configs/{env}.yaml when --config is not given.
const defaultConfigDir = "configs"

// envBoundKeys are the config keys eligible for AGENTMESH_* env-var override.
// Each maps to an env var named AGENTMESH_<UPPER_WITH_UNDERSCORES> via the
// prefix + replacer configured on the viper instance. Listing them explicitly
// lets env vars override keys even when the YAML base omits the section.
var envBoundKeys = []string{
	"app.name",
	"app.env",
	"app.component",
	"http.port",
	"http.read_timeout_sec",
	"http.write_timeout_sec",
	"database.host",
	"database.port",
	"database.name",
	"database.user",
	"database.password",
	"database.max_open_conns",
	"database.max_idle_conns",
	"database.conn_max_lifetime_sec",
	"redis.url",
	"redis.password",
	"worker.concurrency",
	"logging.level",
	"logging.format",
	"logging.output",
	"jwt.secret",
}

// ErrSecretMissing signals that a secret field required by the active component
// was not provided via env vars. Callers may branch on this to emit a
// `secret_missing`-tagged error.
var ErrSecretMissing = errors.New("secret_missing")

// Load reads layered configuration for the given component.
//
// Precedence (low → high): configs/default.yaml → configs/{AGENTMESH_ENV}.yaml
// → AGENTMESH_* env vars → the file at configPath (when set).
//
// When configPath is empty, the on-disk configs/ directory is used. When set,
// configPath replaces the YAML base entirely (env vars still overlay on top).
//
// fsys may be nil to use the real filesystem; tests pass an afero.MemMapFs.
func Load(component Component, configPath string, fsys afero.Fs) (*Config, error) {
	if fsys == nil {
		fsys = afero.NewOsFs()
	}

	v := viper.NewWithOptions(viper.KeyDelimiter("."))
	v.SetEnvPrefix(EnvVarPrefix)
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	// Sensible in-memory defaults so a bare default.yaml can stay minimal.
	setDefaults(v)

	// The env overlay is driven ONLY by the AGENTMESH_ENV env var. We must not
	// fall back to app.env's default ("dev") here, or every bare startup would
	// look for a configs/dev.yaml that need not exist.
	env := os.Getenv(EnvEnvVar)

	// We read YAML files ourselves (via afero) and feed viper through
	// ReadConfig/MergeConfig. This makes path handling uniform across the real
	// filesystem and an in-memory test fs, and avoids viper's CWD-based
	// AddConfigPath discovery.
	yamlFiles, err := resolveYAMLFiles(fsys, configPath, env)
	if err != nil {
		return nil, err
	}
	for i, path := range yamlFiles {
		raw, rerr := afero.ReadFile(fsys, path)
		if rerr != nil {
			return nil, fmt.Errorf("read config %q: %w", path, rerr)
		}
		v.SetConfigType("yaml")
		if i == 0 {
			if err := v.ReadConfig(bytes.NewReader(raw)); err != nil {
				return nil, fmt.Errorf("parse config %q: %w", path, err)
			}
		} else {
			if err := v.MergeConfig(bytes.NewReader(raw)); err != nil {
				return nil, fmt.Errorf("merge config %q: %w", path, err)
			}
		}
	}

	warnSecretsInYAML(yamlFiles, fsys)

	// Bind a fixed set of config keys to env vars so AGENTMESH_DATABASE_HOST
	// overrides database.host even when the YAML base omits the database
	// section. Viper's AutomaticEnv alone only resolves keys that already exist
	// in the merged config, so we enumerate the overridable keys explicitly.
	for _, key := range envBoundKeys {
		_ = v.BindEnv(key)
	}

	cfg := &Config{}
	if err := v.Unmarshal(cfg); err != nil {
		return nil, fmt.Errorf("decode config: %w", err)
	}
	if cfg.App.Component == "" {
		cfg.App.Component = string(component)
	}
	if cfg.App.Env == "" {
		cfg.App.Env = env
	}
	return cfg, nil
}

// resolveYAMLFiles returns the ordered list of YAML files to load. With
// configPath set, only that file is used. Otherwise default.yaml plus an
// optional {env}.yaml overlay. A missing requested file is an error whose
// message names the expected path.
func resolveYAMLFiles(fsys afero.Fs, configPath, env string) ([]string, error) {
	if configPath != "" {
		exists, err := afero.Exists(fsys, configPath)
		if err != nil {
			return nil, fmt.Errorf("stat --config %q: %w", configPath, err)
		}
		if !exists {
			return nil, fmt.Errorf("config file not found: %s", configPath)
		}
		return []string{configPath}, nil
	}

	defaultPath := filepath.Join(defaultConfigDir, "default.yaml")
	exists, err := afero.Exists(fsys, defaultPath)
	if err != nil {
		return nil, fmt.Errorf("stat default config %q: %w", defaultPath, err)
	}
	if !exists {
		return nil, fmt.Errorf("default config not found: %s", defaultPath)
	}
	files := []string{defaultPath}

	if env != "" {
		overlay := filepath.Join(defaultConfigDir, env+".yaml")
		exists, err := afero.Exists(fsys, overlay)
		if err != nil {
			return nil, fmt.Errorf("stat env config %q: %w", overlay, err)
		}
		if !exists {
			return nil, fmt.Errorf("env config not found: %s", overlay)
		}
		files = append(files, overlay)
	}
	return files, nil
}

// warnSecretsInYAML scans the raw YAML files for secret-shaped keys and warns.
// It does not block startup (legacy compatibility) but leaves a traceable line.
// The warning goes to stderr because Load runs before the logger exists.
func warnSecretsInYAML(files []string, fsys afero.Fs) {
	for _, path := range files {
		raw, err := afero.ReadFile(fsys, path)
		if err != nil {
			continue
		}
		for key := range flattenYAMLY(raw, path) {
			if isSecretKey(key) {
				logf("WARN: 检测到 YAML 中含敏感字段 %q，请改用 env vars 注入", key)
			}
		}
	}
}

// flattenYAMLY parses raw YAML into a flat dotted-key map using a throwaway
// viper instance (no env, no defaults) so only YAML-sourced keys are inspected.
func flattenYAMLY(raw []byte, label string) map[string]any {
	sub := viper.New()
	sub.SetConfigType("yaml")
	if err := sub.ReadConfig(bytes.NewReader(raw)); err != nil {
		return map[string]any{}
	}
	_ = label
	return flatten(sub.AllSettings(), "")
}

func flatten(m map[string]any, prefix string) map[string]any {
	out := map[string]any{}
	for k, val := range m {
		key := k
		if prefix != "" {
			key = prefix + "." + k
		}
		if nested, ok := val.(map[string]any); ok {
			maps.Copy(out, flatten(nested, key))
		} else {
			out[key] = val
		}
	}
	return out
}

// isSecretKey reports whether a dotted config key names a secret field.
// Matching is case-insensitive substring against the secret keywords.
func isSecretKey(key string) bool {
	lower := strings.ToLower(key)
	for _, kw := range secretKeywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// secretKeywords mirrors internal/logging's redaction set so YAML scanning and
// log redaction agree on what counts as sensitive.
var secretKeywords = []string{
	"password",
	"secret",
	"api_key",
	"apikey",
	"token",
	"access_key",
	"refresh_token",
}

// logf writes a pre-logger message to stderr. Once logging.Init has run, the
// process uses slog; this is only for the window before that.
func logf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
}

func setDefaults(v *viper.Viper) {
	// app.name is intentionally NOT defaulted: it is a required field and
	// Validate must surface its absence. app.env gets a "dev" fallback so a
	// bare config still names an environment.
	v.SetDefault("app.env", "dev")
	v.SetDefault("logging.level", "info")
	v.SetDefault("logging.format", "json")
	v.SetDefault("logging.output", "stdout")
}

// Validate checks required fields and component-specific requirements. A
// missing required field yields a non-nil error whose message names the field
// path; callers should exit with code 2.
func Validate(cfg *Config, component Component) error {
	var missing []string
	if cfg.App.Name == "" {
		missing = append(missing, "app.name")
	}
	if cfg.App.Env == "" {
		missing = append(missing, "app.env")
	}
	if cfg.Logging.Level == "" {
		missing = append(missing, "logging.level")
	}
	if cfg.Logging.Format == "" {
		missing = append(missing, "logging.format")
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing required config fields: %s", strings.Join(missing, ", "))
	}

	switch component {
	case ComponentWorker:
		if cfg.Worker.Concurrency <= 0 {
			return errors.New("worker.concurrency must be > 0 for component=worker")
		}
	case ComponentGateway, ComponentAdmin:
		if cfg.HTTP.Port <= 0 {
			return fmt.Errorf("http.port must be > 0 for component=%s", component)
		}
	case ComponentCronjobs:
		// cronjobs has no HTTP port and no worker pool; nothing extra yet.
	default:
		return fmt.Errorf("unknown component %q", component)
	}
	return nil
}

// IsSecretMissing reports whether err is (or wraps) ErrSecretMissing.
func IsSecretMissing(err error) bool { return errors.Is(err, ErrSecretMissing) }
