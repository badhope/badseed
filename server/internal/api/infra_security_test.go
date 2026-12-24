package api

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfirmModeTaskWriteNeedsApproval(t *testing.T) {
	if !toolNeedsApprovalForArgs("confirm", "task", map[string]any{"mode": "write"}) {
		t.Fatal("确认模式下 task(mode=write) 会改动工作区，必须要求审批")
	}
	if toolNeedsApprovalForArgs("confirm", "task", map[string]any{"mode": "read"}) {
		t.Fatal("只读调研子任务不应要求审批")
	}
	if toolNeedsApprovalForArgs("confirm", "task", nil) {
		t.Fatal("缺省 task 按只读处理，不应要求审批")
	}
}

func TestPythonPluginRunsWithMinimalEnv(t *testing.T) {
	t.Setenv("BADSEED_INFRA_SECRET", "must-not-leak")
	root := t.TempDir()
	script := `import os
def handle(event, ctx):
    return {"message": os.environ.get("BADSEED_INFRA_SECRET", "") + "|" + os.environ.get("BADSEED_WORKSPACE", "") + "|" + str(ctx.get("x", ""))}
`
	path := filepath.Join(root, "main.py")
	if err := os.WriteFile(path, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	res := runPythonPlugin(context.Background(), root, path, map[string]any{"x": "1"})
	if !res.OK {
		t.Fatalf("插件应能读取 base64 载荷并返回 JSON：%+v", res)
	}
	if strings.Contains(res.Message, "must-not-leak") {
		t.Fatalf("插件继承了服务端环境变量：%q", res.Message)
	}
	if !strings.Contains(res.Message, "|"+root) {
		t.Fatalf("插件应拿到工作区路径环境变量：%q", res.Message)
	}
}
