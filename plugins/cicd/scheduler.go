package cicd

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
	"gorm.io/gorm"
)

// Scheduler 定时发布调度器
type Scheduler struct {
	db      *gorm.DB
	handler *CICDHandler
	cron    *cron.Cron
	jobs    map[string]cron.EntryID
	mu      sync.RWMutex
}

func NewScheduler(db *gorm.DB, handler *CICDHandler) *Scheduler {
	return &Scheduler{
		db:      db,
		handler: handler,
		cron:    cron.New(cron.WithSeconds()),
		jobs:    make(map[string]cron.EntryID),
	}
}

func (s *Scheduler) Start() {
	s.loadSchedules()
	s.cron.Start()
}

func (s *Scheduler) Stop() {
	s.cron.Stop()
}

func (s *Scheduler) Reload() {
	s.mu.Lock()
	defer s.mu.Unlock()

	// 移除所有现有任务
	for id, entryID := range s.jobs {
		s.cron.Remove(entryID)
		delete(s.jobs, id)
	}

	// 重新加载
	s.loadSchedules()
}

func (s *Scheduler) loadSchedules() {
	var schedules []CICDSchedule
	s.db.Where("enabled = ?", true).Find(&schedules)

	for _, schedule := range schedules {
		s.addJob(schedule)
	}
}

func (s *Scheduler) addJob(schedule CICDSchedule) {
	entryID, err := s.cron.AddFunc(schedule.Cron, func() {
		s.runSchedule(schedule.ID)
	})
	if err != nil {
		// 2026-12-08 修到点不跑：原静默 return，非法 cron 创建成功但永不注册。
		// 留痕并清空 next_run_at，让 UI 可见该调度未生效。
		s.db.Model(&schedule).Updates(map[string]interface{}{
			"next_run_at": nil,
			"last_status": "cron 注册失败: " + err.Error(),
		})
		return
	}
	s.mu.Lock()
	s.jobs[schedule.ID] = entryID
	s.mu.Unlock()

	// 更新下次执行时间
	entry := s.cron.Entry(entryID)
	s.db.Model(&schedule).Update("next_run_at", entry.Next)
}

func (s *Scheduler) runSchedule(scheduleID string) {
	var schedule CICDSchedule
	if err := s.db.First(&schedule, "id = ?", scheduleID).Error; err != nil {
		return
	}

	var pipeline CICDPipeline
	if err := s.db.First(&pipeline, "id = ?", schedule.PipelineID).Error; err != nil {
		return
	}

	// 解析参数
	var params map[string]string
	if schedule.Parameters != "" {
		json.Unmarshal([]byte(schedule.Parameters), &params)
	}

	// 触发构建
	triggerOK := false
	if pipeline.RequireApproval {
		if wo, werr := s.handler.createApprovalWorkOrder(&pipeline, params, "定时任务触发审批", "schedule", "scheduler", ""); werr == nil && wo != nil {
			triggerOK = true
		}
	} else {
		execution, terr := s.handler.triggerBuild(&pipeline, params, "schedule", "scheduler", "")
		if terr == nil && execution != nil {
			s.handler.sendExecutionNotify(&pipeline, execution, "流水线已触发", "定时任务已触发流水线执行")
			triggerOK = true
		}
	}

	// 2026-12-08 修跑了不记：原无条件 Update last_run_at，触发失败也记成功时间。
	now := time.Now()
	if triggerOK {
		s.db.Model(&schedule).Update("last_run_at", now)
	} else {
		s.db.Model(&schedule).Updates(map[string]interface{}{
			"last_status": "定时触发失败: " + now.Format(time.RFC3339),
		})
	}

	// 更新下次执行时间
	s.mu.RLock()
	entryID, ok := s.jobs[scheduleID]
	s.mu.RUnlock()
	if ok {
		entry := s.cron.Entry(entryID)
		s.db.Model(&schedule).Update("next_run_at", entry.Next)
	}
}
