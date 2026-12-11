package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/lazyautoops/lazy-auto-ops/internal/core"
	"gorm.io/gorm"
	"gorm.io/gorm/utils/tests"
)

// 回归（F-20261201）：操作日志不得记录 password/token/key 等凭据明文。
// 修复前此测试失败：Payload 原样落库，secret 明文可查。
func TestOperationLogMasksSensitiveFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(tests.DummyDialector{}, &gorm.Config{DryRun: true})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	var captured []core.OperationLog
	if err := db.Callback().Create().Before("gorm:create").Register("test:capture", func(tx *gorm.DB) {
		if l, ok := tx.Statement.Dest.(*core.OperationLog); ok {
			captured = append(captured, *l)
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}

	payload := `{"host":"10.0.0.1","username":"root","password":"S3cret-Pass!","token":"tok-abc-123","key_auth":"BEGIN-KEY-MATERIAL","private_key":"PRIVKEY-MATERIAL","api_key":"k-999","normal_field":"visible"}`
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/terminal/sessions", strings.NewReader(payload))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user_id", "u1")
	c.Set("username", "tester")

	OperationLogMiddleware(db)(c)

	if len(captured) == 0 {
		t.Fatal("操作日志未写入")
	}
	detail := captured[0].Detail
	for _, secret := range []string{"S3cret-Pass!", "tok-abc-123", "BEGIN-KEY-MATERIAL", "PRIVKEY-MATERIAL", "k-999"} {
		if strings.Contains(detail, secret) {
			t.Errorf("操作日志泄漏凭据 %q:\n%s", secret, detail)
		}
	}
	if !strings.Contains(detail, `"password":"***"`) {
		t.Errorf("password 字段应替换为 ***:\n%s", detail)
	}
	if !strings.Contains(detail, `"token":"***"`) {
		t.Errorf("token 字段应替换为 ***:\n%s", detail)
	}
	if !strings.Contains(detail, "visible") {
		t.Errorf("非敏感字段不应被抹掉:\n%s", detail)
	}
}
