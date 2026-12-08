package core

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/lazyautoops/lazy-auto-ops/internal/config"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Core 核心模块，提供基础服务给插件使用
type Core struct {
	Config *config.Config
	DB     *gorm.DB
	Auth   *AuthService
	AI     *AIService

	primaryFailureCount int64
	alertMu             sync.Mutex
	// dbMu 保护 DB 指针在降级/恢复切换时的读写（2026-12-08 修 data race）
	dbMu sync.RWMutex
}

// GetDB 读当前 DB 指针（降级/恢复切换时安全）
func (c *Core) GetDB() *gorm.DB {
	c.dbMu.RLock()
	defer c.dbMu.RUnlock()
	return c.DB
}

// setDB 写 DB 指针（仅 initDB/降级/恢复使用）
func (c *Core) setDB(db *gorm.DB) {
	c.dbMu.Lock()
	c.DB = db
	c.dbMu.Unlock()
}

// New 创建核心模块
func New(cfg *config.Config) (*Core, error) {
	c := &Core{Config: cfg}

	// 初始化数据库
	if err := c.initDB(); err != nil {
		return nil, err
	}

	// 初始化认证服务
	c.Auth = NewAuthService(c.DB, cfg.JWT)

	// 初始化AI服务
	c.initAI()

	// 自动迁移核心表
	if err := c.migrate(); err != nil {
		return nil, err
	}

	// 初始化默认管理员
	if err := c.Auth.InitDefaultAdmin(); err != nil {
		return nil, err
	}

	return c, nil
}

func (c *Core) initAI() {
	// 尝试从 ai 插件配置中获取 AI 设置
	provider := "openai"
	apiKey := ""
	baseURL := ""
	model := "gpt-3.5-turbo"

	if aiCfg, ok := c.Config.Plugins["ai"]; ok {
		if v, ok := aiCfg.Config["provider"].(string); ok {
			provider = v
		}
		if v, ok := aiCfg.Config["api_key"].(string); ok {
			apiKey = v
		}
		if v, ok := aiCfg.Config["base_url"].(string); ok {
			baseURL = v
		}
		if v, ok := aiCfg.Config["model"].(string); ok {
			model = v
		}
	}

	c.AI = NewAIService(provider, apiKey, baseURL, model)
}

func (c *Core) initDB() error {
	var dialector gorm.Dialector

	switch c.Config.Database.Driver {
	case "sqlite":
		// 确保数据目录存在
		dir := filepath.Dir(c.Config.Database.DSN)
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		dialector = sqlite.Open(c.Config.Database.DSN)
	case "mysql":
		dialector = mysql.Open(c.Config.Database.DSN)
	case "postgres", "postgresql":
		dialector = postgres.Open(c.Config.Database.DSN)
	default:
		dir := filepath.Dir(c.Config.Database.DSN)
		if err := os.MkdirAll(dir, 0755); err != nil {
			dialector = sqlite.Open("data/lazy-auto-ops.db")
		} else {
			dialector = sqlite.Open(c.Config.Database.DSN)
		}
	}

	logLevel := logger.Silent
	if c.Config.Server.Mode == "debug" {
		logLevel = logger.Info
	}

	db, err := gorm.Open(dialector, &gorm.Config{
		Logger: logger.Default.LogMode(logLevel),
	})

	var pingErr error
	if err == nil {
		if sqlDB, errDB := db.DB(); errDB == nil {
			pingErr = sqlDB.Ping()
		}
	}

	if err != nil || pingErr != nil {
		c.alertDBFailure(fmt.Errorf("primary db open/ping failed: open_err=%v, ping_err=%w", err, pingErr))
		originalDriver := c.Config.Database.Driver
		sqliteDir := "data"
		_ = os.MkdirAll(sqliteDir, 0755)
		sqlitePath := filepath.Join(sqliteDir, "lazy_aiops.db")
		fallbackDB, fallbackErr := gorm.Open(sqlite.Open(sqlitePath), &gorm.Config{
			Logger: logger.Default.LogMode(logLevel),
		})
		if fallbackErr != nil {
			return fmt.Errorf("both primary DB and fallback SQLite DB failed: primary err: %v, ping: %v, fallback err: %v", err, pingErr, fallbackErr)
		}
		c.setDB(fallbackDB)
		c.Config.Database.Driver = "sqlite"
		// 2026-12-08 数据分叉警示：降级窗口写入 SQLite 不迁移，恢复后回主库
		// 会丢失降级期数据；且插件 Init 时捕获的 DB 指针不会跟随切换。
		log.Println("[HIGH-AVAILABILITY][WARN] 已降级到 SQLite (" + sqlitePath +
			")。降级期数据不会迁回主库，存在数据分叉风险；插件持有的旧指针不会自动切换。")
		c.startPrimaryProbe(dialector, logLevel, originalDriver)
		return nil
	}

	// Configure connection pooling for production-grade databases
	if c.Config.Database.Driver != "sqlite" {
		sqlDB, err := db.DB()
		if err == nil {
			sqlDB.SetMaxIdleConns(10)
			sqlDB.SetMaxOpenConns(100)
			sqlDB.SetConnMaxLifetime(time.Hour)
			sqlDB.SetConnMaxIdleTime(10 * time.Minute)
		}
	}

	c.setDB(db)
	return nil
}

func (c *Core) alertDBFailure(err error) {
	fmt.Fprintf(os.Stderr, "[ALERT] database unavailable: %v\n", err)
	c.alertMu.Lock()
	c.primaryFailureCount++
	c.alertMu.Unlock()
}

func (c *Core) startPrimaryProbe(dialector gorm.Dialector, logLevel logger.LogLevel, originalDriver string) {
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			probe, probeErr := gorm.Open(dialector, &gorm.Config{
				Logger: logger.Default.LogMode(logLevel),
			})
			var pingErr error
			if probeErr == nil {
				if sqlDB, errDB := probe.DB(); errDB == nil {
					pingErr = sqlDB.Ping()
				}
			}
			if probeErr == nil && pingErr == nil {
				log.Println("[HIGH-AVAILABILITY] primary database recovered, switching back from SQLite fallback")
				if sqlDB, err := probe.DB(); err == nil {
					sqlDB.SetMaxIdleConns(10)
					sqlDB.SetMaxOpenConns(100)
					sqlDB.SetConnMaxLifetime(time.Hour)
					sqlDB.SetConnMaxIdleTime(10 * time.Minute)
				}
				c.setDB(probe)
				if originalDriver != "" {
					c.Config.Database.Driver = originalDriver
				}
				log.Println("[HIGH-AVAILABILITY][WARN] 主库已恢复，从 SQLite 切回。" +
					"降级期间写入 SQLite 的数据未迁移（数据分叉）；插件 Init 时捕获的旧 DB 指针仍指向 SQLite。")
				c.alertMu.Lock()
				c.primaryFailureCount = 0
				c.alertMu.Unlock()
				return
			}
			c.alertDBFailure(fmt.Errorf("primary DB still unavailable: open_err=%v, ping_err=%w", probeErr, pingErr))
		}
	}()
}

func (c *Core) migrate() error {
	return c.DB.AutoMigrate(&User{}, &Role{}, &Permission{}, &OperationLog{})
}
