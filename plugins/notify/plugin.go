package notify

import (
	"log"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lazyautoops/lazy-auto-ops/internal/core"
	"github.com/lazyautoops/lazy-auto-ops/pkg/plugin"
	"gorm.io/gorm"
)

func init() {
	plugin.Register("notify", func() plugin.Plugin {
		return &NotifyPlugin{}
	})
}

type NotifyPlugin struct {
	core *core.Core
	cfg  map[string]interface{}
}

func (p *NotifyPlugin) Name() string    { return "notify" }
func (p *NotifyPlugin) Version() string { return "1.0.0" }
func (p *NotifyPlugin) Description() string {
	return "通知中心 - 飞书/钉钉/企微/邮件/Webhook"
}

func (p *NotifyPlugin) Init(c *core.Core, cfg map[string]interface{}) error {
	p.core = c
	p.cfg = cfg
	return nil
}

// Start 启动失败通知重放 worker（2026-12-08 补全：bridge 置 status=0 注释「供后续重放」
// 但全仓无消费者，失败通知永久滞留）。每 5 分钟扫一次，上限 3 次。
func (p *NotifyPlugin) Start() error {
	go p.replayLoop()
	return nil
}

func (p *NotifyPlugin) replayLoop() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		p.replayFailed()
	}
}

func (p *NotifyPlugin) replayFailed() {
	db := p.core.GetDB()
	if db == nil {
		return
	}
	var recs []NotifyRecord
	if err := db.Where("status = 0 AND retry_count < 3").Order("created_at asc").Limit(20).Find(&recs).Error; err != nil {
		log.Printf("[notify-replay] 扫描失败: %v", err)
		return
	}
	if len(recs) == 0 {
		return
	}
	sender := NewSender()
	for _, r := range recs {
		var ch NotifyChannel
		if err := db.First(&ch, "id = ?", r.ChannelID).Error; err != nil {
			_ = db.Model(&r).Updates(map[string]interface{}{
				"status": 2, "error_msg": "渠道已删除",
			}).Error
			continue
		}
		if err := sender.Send(&ch, r.Title, r.Content, r.Receiver); err != nil {
			updates := map[string]interface{}{
				"retry_count": gorm.Expr("retry_count + 1"),
				"error_msg":   err.Error(),
			}
			if r.RetryCount+1 >= 3 {
				updates["status"] = 2
			}
			_ = db.Model(&r).Updates(updates).Error
			continue
		}
		now := time.Now()
		_ = db.Model(&r).Updates(map[string]interface{}{
			"status": 1, "sent_at": now,
		}).Error
		log.Printf("[notify-replay] 重放成功: %s/%s", r.ChannelName, r.Title)
	}
}

func (p *NotifyPlugin) Stop() error  { return nil }

func (p *NotifyPlugin) Migrate() error {
	return p.core.DB.AutoMigrate(&NotifyChannel{}, &NotifyTemplate{}, &NotifyRecord{}, &NotifyGroup{})
}

func (p *NotifyPlugin) RegisterRoutes(g *gin.RouterGroup) {
	h := NewNotifyHandler(p.core.DB)

	// 渠道管理
	channels := g.Group("/channels")
	{
		channels.GET("", h.ListChannels)
		channels.POST("", h.CreateChannel)
		channels.PUT("/:id", h.UpdateChannel)
		channels.DELETE("/:id", h.DeleteChannel)
		channels.POST("/:id/test", h.TestChannel)
	}

	// 发送通知
	g.POST("/send", h.SendNotify)

	// 通知记录
	g.GET("/records", h.ListRecords)

	// 通知组
	groups := g.Group("/groups")
	{
		groups.GET("", h.ListGroups)
		groups.POST("", h.CreateGroup)
		groups.PUT("/:id", h.UpdateGroup)
		groups.DELETE("/:id", h.DeleteGroup)
		groups.POST("/:id/test", h.TestGroup)
	}

	// 模板
	templates := g.Group("/templates")
	{
		templates.GET("", h.ListTemplates)
		templates.POST("", h.CreateTemplate)
		templates.PUT("/:id", h.UpdateTemplate)
		templates.DELETE("/:id", h.DeleteTemplate)
	}
}
