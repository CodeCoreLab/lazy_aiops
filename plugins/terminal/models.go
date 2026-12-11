package terminal

import (
	"time"

	"github.com/google/uuid"
	"github.com/lazyautoops/lazy-auto-ops/internal/security"
	"gorm.io/gorm"
)

type BaseModel struct {
	ID        string         `gorm:"primaryKey;size:36" json:"id"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
}

func (b *BaseModel) BeforeCreate(tx *gorm.DB) error {
	if b.ID == "" {
		b.ID = uuid.New().String()
	}
	return nil
}

// TerminalSession 终端会话
type TerminalSession struct {
	BaseModel
	HostID        string     `gorm:"size:36;index" json:"host_id"`
	Host          string     `gorm:"size:128" json:"host"`
	Port          int        `gorm:"default:22" json:"port"`
	Username      string     `gorm:"size:64" json:"username"`
	Password      string     `gorm:"size:256" json:"-"`
	PrivateKey    string     `gorm:"type:text" json:"-"`
	UserID        string     `gorm:"size:36;index" json:"user_id"`
	Operator      string     `gorm:"size:64" json:"operator"`
	Status        int        `gorm:"default:0" json:"status"` // 0:待连接 1:已连接 2:已关闭 3:连接失败
	LastError     string     `gorm:"size:512" json:"last_error"`
	StartedAt     *time.Time `json:"started_at"`
	EndedAt       *time.Time `json:"ended_at"`
	HasPassword   bool       `gorm:"-" json:"has_password"`
	HasPrivateKey bool       `gorm:"-" json:"has_private_key"`
}

// TerminalRecord 终端录像
type TerminalRecord struct {
	BaseModel
	SessionID string `gorm:"size:36;index" json:"session_id"`
	Host      string `gorm:"size:128" json:"host"`
	Operator  string `gorm:"size:64" json:"operator"`
	Duration  int    `json:"duration"`                  // 时长(秒)
	Data      string `gorm:"type:longtext" json:"data"` // 录像数据JSON
}

// F-20261201 修复：终端凭据加密存储（明文库风险），与 cmdb EncryptCredentialFields 同模式。
// enc:v1: 前缀识别；旧明文值（无前缀）解密直通，兼容存量数据。

const (
	scopeSessionPassword   = "terminal.session.password"
	scopeSessionPrivateKey = "terminal.session.private_key"
)

// EncryptSessionSecrets 加密 Password/PrivateKey（幂等：已是密文则跳过）
func EncryptSessionSecrets(secretKey string, s *TerminalSession) error {
	if s == nil {
		return nil
	}
	var err error
	if s.Password, err = security.Encrypt(secretKey, scopeSessionPassword, s.Password); err != nil {
		return err
	}
	if s.PrivateKey, err = security.Encrypt(secretKey, scopeSessionPrivateKey, s.PrivateKey); err != nil {
		return err
	}
	return nil
}

// DecryptSessionSecrets 解密 Password/PrivateKey（无 enc:v1: 前缀的旧明文直通）
func DecryptSessionSecrets(secretKey string, s *TerminalSession) error {
	if s == nil {
		return nil
	}
	var err error
	if s.Password, err = security.Decrypt(secretKey, scopeSessionPassword, s.Password); err != nil {
		return err
	}
	if s.PrivateKey, err = security.Decrypt(secretKey, scopeSessionPrivateKey, s.PrivateKey); err != nil {
		return err
	}
	return nil
}
