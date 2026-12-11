package terminal

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/utils/tests"
)

func dummyDB(t *testing.T, capture func(tx *gorm.DB)) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(tests.DummyDialector{}, &gorm.Config{DryRun: true})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if capture != nil {
		if err := db.Callback().Create().Before("gorm:create").Register("test:capture", capture); err != nil {
			t.Fatalf("register: %v", err)
		}
	}
	return db
}

// 回归（F-20261201）：终端凭据（password/key_auth）不得明文入库。
// 修复前此测试失败：session.password 以明文落库。
func TestCreateSessionEncryptsCredentialsAtRest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var captured []TerminalSession
	db := dummyDB(t, func(tx *gorm.DB) {
		if s, ok := tx.Statement.Dest.(*TerminalSession); ok {
			captured = append(captured, *s)
		}
	})

	h := &TerminalHandler{db: db, secretKey: "unit-test-secret-key-32bytes!!"}
	body := `{"host":"10.9.9.9","port":22,"username":"root","password":"S3cret-Pass!","key_auth":"-----BEGIN OPENSSH KEY-----\nMATERIAL\n"}`
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/terminal/sessions", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user_id", "u1")
	c.Set("username", "tester")

	h.CreateSession(c)
	if w.Code != 200 {
		t.Fatalf("CreateSession 期望 200，实际 %d body=%s", w.Code, w.Body.String())
	}
	if len(captured) == 0 {
		t.Fatal("session 未写入")
	}
	row := captured[0]
	if strings.Contains(row.Password, "S3cret-Pass!") {
		t.Errorf("password 明文入库: %q", row.Password)
	}
	if strings.Contains(row.PrivateKey, "MATERIAL") {
		t.Errorf("private_key 明文入库: %q", row.PrivateKey)
	}
	if !strings.HasPrefix(row.Password, "enc:v1:") {
		t.Errorf("password 应加密存储(enc:v1:)，实际 %q", row.Password)
	}
	if !strings.HasPrefix(row.PrivateKey, "enc:v1:") {
		t.Errorf("private_key 应加密存储(enc:v1:)，实际 %q", row.PrivateKey)
	}

	// 解密回环：凭据可还原为明文供 SSH 使用
	dec := row
	if err := DecryptSessionSecrets(h.secretKey, &dec); err != nil {
		t.Fatalf("DecryptSessionSecrets: %v", err)
	}
	if dec.Password != "S3cret-Pass!" {
		t.Errorf("解密后 password 不符: %q", dec.Password)
	}
	if !strings.Contains(dec.PrivateKey, "MATERIAL") {
		t.Errorf("解密后 private_key 不符: %q", dec.PrivateKey)
	}
}

// 回归：加密助手必须可逆；旧明文值（无 enc:v1: 前缀）解密时原样通过（兼容存量）
func TestSessionSecretsRoundTrip(t *testing.T) {
	key := "unit-test-secret-key-32bytes!!"
	s := TerminalSession{Password: "S3cret-Pass!", PrivateKey: "KEY-MATERIAL"}
	if err := EncryptSessionSecrets(key, &s); err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if strings.Contains(s.Password, "S3cret-Pass!") || strings.Contains(s.PrivateKey, "KEY-MATERIAL") {
		t.Fatalf("加密后仍含明文: pwd=%q key=%q", s.Password, s.PrivateKey)
	}
	if err := DecryptSessionSecrets(key, &s); err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if s.Password != "S3cret-Pass!" || s.PrivateKey != "KEY-MATERIAL" {
		t.Fatalf("解密不还原: pwd=%q key=%q", s.Password, s.PrivateKey)
	}

	// 旧明文（无前缀）解密直通
	legacy := TerminalSession{Password: "plain-old", PrivateKey: "plain-key"}
	if err := DecryptSessionSecrets(key, &legacy); err != nil {
		t.Fatalf("legacy decrypt: %v", err)
	}
	if legacy.Password != "plain-old" || legacy.PrivateKey != "plain-key" {
		t.Fatalf("旧明文应直通: pwd=%q key=%q", legacy.Password, legacy.PrivateKey)
	}
}

// 回归：JSON 序列化不得输出凭据（json:"-" 防线保持）
func TestTerminalSessionJSONOmitsSecrets(t *testing.T) {
	s := TerminalSession{Password: "p", PrivateKey: "k"}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), `"password"`) || strings.Contains(string(b), `"private_key"`) {
		t.Errorf("JSON 序列化泄漏凭据字段: %s", b)
	}
}
