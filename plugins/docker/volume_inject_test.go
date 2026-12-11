package docker

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// captureExec 捕获 Execute 收到的命令，不真实执行
type captureExec struct {
	cmd string
}

func (c *captureExec) Execute(cmd string) (string, string, error) {
	c.cmd = cmd
	return "null", "", nil
}

func runCreateVolume(t *testing.T, payload string) (*captureExec, int) {
	t.Helper()
	ex := &captureExec{}
	restore := executorForHost
	executorForHost = func(_ *gorm.DB, _, _ string) (CommandExecutor, error) {
		return ex, nil
	}
	defer func() { executorForHost = restore }()

	h := &DockerHandler{}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/volumes", strings.NewReader(payload))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "id", Value: "host-1"}}
	h.CreateVolume(c)
	return ex, w.Code
}

// 回归（F-20261201）：CreateVolume 的 name/driver/labels 不得拼出可注入 shell 命令。
// 修复前此测试失败：恶意 name 以未引用形式出现在命令中（`;` 可断句执行）。
func TestCreateVolumeBlocksCommandInjection(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// 恶意标识符：白名单外必须 400 拒绝，不得到达 Execute
	for _, payload := range []string{
		`{"name":"v; touch /tmp/pwned"}`,
		`{"name":"v` + "`" + `id` + "`" + `"}`,
		`{"name":"$(id)"}`,
		`{"name":"v x"}`,
		`{"name":"vol-ok","driver":"local; curl evil"}`,
		`{"name":"vol-ok","driver":"x && reboot"}`,
	} {
		ex, code := runCreateVolume(t, payload)
		if code != 400 {
			t.Errorf("payload %s: 期望 400 拒绝，实际 %d，命令=%q", payload, code, ex.cmd)
		}
		if ex.cmd != "" {
			t.Errorf("payload %s: 非法输入不得下发命令，实际 %q", payload, ex.cmd)
		}
	}

	// label value 允许含空格/分号等任意字符，但必须整体单引号引用
	ex, code := runCreateVolume(t, `{"name":"vol-ok","labels":{"a":"b; reboot"}}`)
	if code != 200 {
		t.Fatalf("label value 含分号应允许创建，实际 %d，命令=%q", code, ex.cmd)
	}
	wantCmd := "docker volume create --label 'a=b; reboot' 'vol-ok'"
	if ex.cmd != wantCmd {
		t.Errorf("label kv 必须整体单引号引用\n  期望 %q\n  实际 %q", wantCmd, ex.cmd)
	}

	// label key 同样引用
	ex, code = runCreateVolume(t, `{"name":"vol-ok","labels":{"k;x":"b"}}`)
	if code != 200 {
		t.Fatalf("label key 含分号应允许创建（引用后安全），实际 %d，命令=%q", code, ex.cmd)
	}
	wantCmd = "docker volume create --label 'k;x=b' 'vol-ok'"
	if ex.cmd != wantCmd {
		t.Errorf("label kv 必须整体单引号引用\n  期望 %q\n  实际 %q", wantCmd, ex.cmd)
	}

	// 正常创建仍工作且 name/driver 被引用
	ex, code = runCreateVolume(t, `{"name":"vol-ok","driver":"local","labels":{"env":"prod"}}`)
	if code != 200 {
		t.Fatalf("正常创建应 200，实际 %d，命令=%q", code, ex.cmd)
	}
	wantCmd = "docker volume create --driver 'local' --label 'env=prod' 'vol-ok'"
	if ex.cmd != wantCmd {
		t.Errorf("命令应全量引用\n  期望 %q\n  实际 %q", wantCmd, ex.cmd)
	}
}
