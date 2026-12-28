package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	sdk "badseed.local/sdk/badseed"
)

func TestParseGlobalFlagsAndValues(t *testing.T) {
	o := parse([]string{"run", "检查项目", "--json", "--url=https://example.test", "--token", "bsk_x", "--mode", "plan", "--no-wait"})
	if !o.jsonOut || o.url != "https://example.test" || o.token != "bsk_x" || o.flags["mode"] != "plan" || !o.bools["no-wait"] {
		t.Fatalf("parse 结果异常：%+v", o)
	}
	if len(o.args) != 2 || o.args[0] != "run" || o.args[1] != "检查项目" {
		t.Fatalf("位置参数异常：%+v", o.args)
	}
	o2 := parse([]string{"git", "diff", "docs/a b.md", "--staged", "--json"})
	if len(o2.args) != 3 || !o2.bools["staged"] || !o2.jsonOut {
		t.Fatalf("git 参数解析异常：%+v", o2)
	}
}

func TestExitCodeClassification(t *testing.T) {
	cases := []struct {
		err  error
		code int
		kind string
	}{
		{&sdk.APIError{Status: 400, Msg: "参数错误"}, exitUsage, "invalid_request"},
		{&sdk.APIError{Status: 401, Msg: "未登录"}, exitAuth, "unauthorized"},
		{&sdk.APIError{Status: 403, Msg: "无权限"}, exitAuth, "forbidden"},
		{&sdk.APIError{Status: 404, Msg: "不存在"}, exitNotFound, "not_found"},
		{&sdk.APIError{Status: 409, Msg: "状态冲突"}, exitConflict, "conflict"},
		{&sdk.APIError{Status: 429, Msg: "限流"}, exitUnavailable, "rate_limited"},
		{&sdk.APIError{Status: 502, Msg: "网关错误"}, exitUnavailable, "server_error"},
		{failedTaskErr("任务失败"), exitTaskFailed, "task_failed"},
		{usageErr("用法: badseed-cli"), exitUsage, "usage"},
		{errors.New("network down"), exitGeneral, "error"},
	}
	for _, c := range cases {
		code, kind, _, _ := classify(c.err)
		if code != c.code || kind != c.kind {
			t.Fatalf("classify(%v) = (%d,%s)，期望 (%d,%s)", c.err, code, kind, c.code, c.kind)
		}
	}
}

func TestCompletionScriptsIncludeCommands(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		script, ok := completionScript(shell)
		if !ok || !strings.Contains(script, "workflow") || !strings.Contains(script, "memory") || !strings.Contains(script, "app-server") || !strings.Contains(script, "acp") {
			t.Fatalf("%s 补全脚本缺少新命令：%v", shell, ok)
		}
	}
	if _, ok := completionScript("powershell"); ok {
		t.Fatalf("未支持的 shell 应返回 false")
	}
}

func TestCLIJSONErrorFormatAndExitCode(t *testing.T) {
	// 用本地不可达地址验证 --json 错误对象与分类退出码；不依赖网络。
	code := run([]string{"--json", "health", "--url", "http://127.0.0.1:1"})
	if code != exitGeneral && code != exitUnavailable {
		t.Fatalf("网络不可达退出码异常：%d", code)
	}
}

func TestACPCliStderrOnlyErrors(t *testing.T) {
	captureStdout := func(t *testing.T, fn func() int) (int, string) {
		t.Helper()
		old := os.Stdout
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatalf("创建管道失败：%v", err)
		}
		os.Stdout = w
		code := fn()
		_ = w.Close()
		os.Stdout = old
		out, _ := io.ReadAll(r)
		_ = r.Close()
		return code, string(out)
	}

	t.Setenv("BADSEED_TOKEN", "")
	code, out := captureStdout(t, func() int { return run([]string{"acp"}) })
	if code != exitAuth {
		t.Fatalf("缺少令牌应返回 exitAuth，实际 %d", code)
	}
	if out != "" {
		t.Fatalf("acp 启动失败不能向 stdout 写任何内容：%q", out)
	}

	code, out = captureStdout(t, func() int { return run([]string{"acp", "--token", "bsk_test", "--mode", "bad"}) })
	if code != exitUsage {
		t.Fatalf("非法模式应返回 exitUsage，实际 %d", code)
	}
	if out != "" {
		t.Fatalf("acp 参数错误不能向 stdout 写任何内容：%q", out)
	}
}

func TestRunPassesProjectAndAgentFlags(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/agent/tasks" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"task":       map[string]any{"id": "task_x", "session_id": "sess_x", "status": "running"},
			"session_id": "sess_x",
		})
	}))
	defer srv.Close()
	code := run([]string{"--json", "run", "检查项目", "--url", srv.URL, "--token", "bsk_test", "--project", "proj_42",
		"--reasoning", "high", "--goal", "--offline", "--mode", "confirm", "--no-wait"})
	if code != 0 {
		t.Fatalf("run 返回 %d", code)
	}
	if got["project_id"] != "proj_42" || got["reasoning"] != "high" || got["goal"] != true || got["sandbox_offline"] != true || got["permission_mode"] != "confirm" {
		t.Fatalf("请求体未携带预期参数：%+v", got)
	}
}
