package config

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/viper"
)

type Config struct {
	Server        ServerConfig            `mapstructure:"server"`
	Database      DatabaseConfig          `mapstructure:"database"`
	JWT           JWTConfig               `mapstructure:"jwt"`
	// P0-2（2026-12-11 重审）：凭据加密密钥与 JWT 签名密钥分离。
	// 由 resolveEncryptionKey 填充（LAO_ENC_KEY > LAO_ENC_KEY_FILE > LAO_JWT_SECRET 兼容回退），
	// 插件一律消费此字段做凭据加解密，禁止再取 JWT.Secret。
	EncryptionKey string
	Plugins       map[string]PluginConfig `mapstructure:"plugins"`
}

type ServerConfig struct {
	Port        string   `mapstructure:"port"`
	Mode        string   `mapstructure:"mode"` // debug, release
	CORSOrigins []string `mapstructure:"cors_origins"`
}

type JWTConfig struct {
	Secret      string `mapstructure:"secret"`
	Expire      int    `mapstructure:"expire"` // hours
	MinEntropy  int    `mapstructure:"min_entropy"` // minimum secret entropy in bytes
}

func (c *JWTConfig) Validate() error {
	if c.MinEntropy <= 0 {
		c.MinEntropy = 32
	}
	if len(c.Secret) < c.MinEntropy {
		return fmt.Errorf("JWT secret length %d is below minimum entropy requirement %d", len(c.Secret), c.MinEntropy)
	}
	return nil
}

type DatabaseConfig struct {
	Driver string `mapstructure:"driver"` // sqlite, mysql, postgres
	DSN    string `mapstructure:"dsn"`
	Mode   string `mapstructure:"mode"` // primary, fallback
}

type PluginConfig struct {
	Enabled bool                   `mapstructure:"enabled"`
	Config  map[string]interface{} `mapstructure:"config"`
}

func Load() (*Config, error) {
	viper.SetConfigName("config")
	viper.SetConfigType("yaml")
	viper.AddConfigPath(".")
	viper.AddConfigPath("./configs")
	viper.AddConfigPath("/etc/lazy-auto-ops")

	// 环境变量支持
	viper.SetEnvPrefix("LAO")
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.AutomaticEnv()

	// 默认值
	setDefaults()

	if err := viper.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); !ok {
			return nil, err
		}
	}

	var cfg Config
	if err := viper.Unmarshal(&cfg); err != nil {
		return nil, err
	}

	// 环境变量覆盖
	if port := os.Getenv("LAO_SERVER_PORT"); port != "" {
		cfg.Server.Port = port
	}
	cfg.Server.CORSOrigins = resolveCORSOrigins(cfg.Server.CORSOrigins)
	jwtSecret, err := resolveJWTSecret(cfg.JWT.Secret, cfg.Database.DSN)
	if err != nil {
		return nil, err
	}
	cfg.JWT.Secret = jwtSecret
	cfg.EncryptionKey = resolveEncryptionKey(cfg.JWT.Secret)
	cfg.Database.DSN = resolveDatabaseDSN(cfg.Database.DSN)
	cfg.Database.Mode = resolveDatabaseMode(cfg.Database.Mode)
	if err := cfg.JWT.Validate(); err != nil {
		return nil, fmt.Errorf("JWT 配置校验失败: %w", err)
	}

	if bearer := os.Getenv("LAO_MCP_BEARER"); bearer != "" {
		if cfg.Plugins == nil {
			cfg.Plugins = make(map[string]PluginConfig)
		}
		cfg.Plugins["security"] = PluginConfig{
			Enabled: true,
			Config: map[string]interface{}{
				"bearer_token_env": bearer,
			},
		}
	}

	return &cfg, nil
}

func setDefaults() {
	viper.SetDefault("server.port", "8080")
	// 安全默认（2026-12-22 审计 C-03）：默认 release；CORS 默认白名单为空（仅同源），
	// 需要跨源时通过 LAO_SERVER_CORS_ORIGINS 或 server.cors_origins 显式列出。
	viper.SetDefault("server.mode", "release")
	viper.SetDefault("server.cors_origins", []string{})
	viper.SetDefault("database.driver", "sqlite")
	viper.SetDefault("database.dsn", "data/lazy-auto-ops.db")
	viper.SetDefault("jwt.expire", 24)

	// 默认启用的插件
	viper.SetDefault("plugins.cmdb.enabled", true)
	viper.SetDefault("plugins.dashboard.enabled", true)
	viper.SetDefault("plugins.monitor.enabled", true)
	viper.SetDefault("plugins.task.enabled", true)
	viper.SetDefault("plugins.jump.enabled", true)
	viper.SetDefault("plugins.rbac.enabled", true)
	viper.SetDefault("plugins.system.enabled", true)
}

// resolveJWTSecret 解析 JWT 签名密钥（2026-12-22 审计 C-02：去掉基于 DSN 的可推导兜底值）。
// 优先级：LAO_JWT_SECRET > 配置文件 jwt.secret > LAO_JWT_SECRET_FILE > DSN 同目录 .jwt_secret（仅 sqlite）。
// 全部缺失时返回错误，调用方必须拒绝启动。
func resolveJWTSecret(rawSecret, dsn string) (string, error) {
	if envSecret := strings.TrimSpace(os.Getenv("LAO_JWT_SECRET")); envSecret != "" {
		return envSecret, nil
	}

	secret := strings.TrimSpace(rawSecret)
	if !isInsecureJWTSecret(secret) {
		return secret, nil
	}

	if secretFile := strings.TrimSpace(os.Getenv("LAO_JWT_SECRET_FILE")); secretFile != "" {
		loaded, err := loadOrCreateSecretFile(secretFile)
		if err != nil {
			return "", fmt.Errorf("LAO_JWT_SECRET_FILE 指向 %s 但无法读取或创建: %w", secretFile, err)
		}
		return loaded, nil
	}

	if secretFile := defaultJWTSecretFile(dsn); secretFile != "" {
		if loaded, err := loadOrCreateSecretFile(secretFile); err == nil {
			return loaded, nil
		}
	}

	return "", fmt.Errorf("JWT secret 未配置：请设置环境变量 LAO_JWT_SECRET（≥32 字节随机值）或 LAO_JWT_SECRET_FILE；" +
		"拒绝使用可推导的默认密钥启动")
}

func isInsecureJWTSecret(secret string) bool {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return true
	}
	switch secret {
	case "lazy-auto-ops-secret-key", "lazy-auto-ops-secret-change-me-in-production", "${JWT_SECRET}":
		return true
	default:
		return false
	}
}

// resolveEncryptionKey 解析凭据加密密钥（P0-2，2026-12-11 重审报告）。
// 优先级：LAO_ENC_KEY > LAO_ENC_KEY_FILE > LAO_JWT_SECRET（兼容回退）。
// 回退到 JWT secret 时打告警日志：轮换 JWT 密钥会导致存量密文不可解，应尽快设置独立 LAO_ENC_KEY。
// 兼容性保证：回退链确保既有部署（用 JWT.Secret 加密的密文）可继续解密。
func resolveEncryptionKey(jwtSecret string) string {
	if v := strings.TrimSpace(os.Getenv("LAO_ENC_KEY")); v != "" {
		return v
	}
	if f := strings.TrimSpace(os.Getenv("LAO_ENC_KEY_FILE")); f != "" {
		if data, err := os.ReadFile(f); err == nil {
			if v := strings.TrimSpace(string(data)); v != "" {
				return v
			}
		} else {
			log.Printf("[SECURITY][WARN] LAO_ENC_KEY_FILE %s unreadable: %v, falling back to JWT secret for encryption", f, err)
		}
	}
	log.Printf("[SECURITY][WARN] LAO_ENC_KEY not set: credential encryption falls back to JWT signing secret. " +
		"Rotate JWT secret will break decryption of stored credentials. Set an independent LAO_ENC_KEY (P0-2).")
	return jwtSecret
}

func defaultJWTSecretFile(dsn string) string {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" || strings.Contains(dsn, "@tcp(") {
		return ""
	}
	clean := filepath.Clean(dsn)
	if filepath.IsAbs(clean) {
		return filepath.Join(filepath.Dir(clean), ".jwt_secret")
	}
	return filepath.Join(filepath.Dir(clean), ".jwt_secret")
}

func loadOrCreateSecretFile(secretFile string) (string, error) {
	if data, err := os.ReadFile(secretFile); err == nil {
		if secret := strings.TrimSpace(string(data)); secret != "" {
			return secret, nil
		}
	}

	random := make([]byte, 48)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	secret := base64.RawURLEncoding.EncodeToString(random)
	if err := os.MkdirAll(filepath.Dir(secretFile), 0755); err != nil {
		return "", err
	}
	if err := os.WriteFile(secretFile, []byte(secret), 0600); err != nil {
		return "", err
	}
	return secret, nil
}

func resolveCORSOrigins(origins []string) []string {
	if raw := strings.TrimSpace(os.Getenv("LAO_SERVER_CORS_ORIGINS")); raw != "" {
		parts := strings.Split(raw, ",")
		resolved := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				resolved = append(resolved, p)
			}
		}
		if len(resolved) > 0 {
			return resolved
		}
	}

	resolved := make([]string, 0, len(origins))
	for _, o := range origins {
		o = strings.TrimSpace(o)
		if o != "" {
			resolved = append(resolved, o)
		}
	}
	if len(resolved) == 0 {
		return []string{}
	}
	return resolved
}

func resolveDatabaseDSN(dsn string) string {
	if v := strings.TrimSpace(os.Getenv("LAO_DATABASE_DSN")); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("LAO_DATABASE_URL")); v != "" {
		return v
	}
	return dsn
}

func resolveDatabaseMode(mode string) string {
	if v := strings.TrimSpace(os.Getenv("LAO_DATABASE_MODE")); v != "" {
		return v
	}
	if strings.TrimSpace(mode) == "" {
		return "primary"
	}
	return mode
}
