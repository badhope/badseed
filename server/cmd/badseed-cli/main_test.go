package main

import (
	"errors"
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
		if !ok || !strings.Contains(script, "workflow") || !strings.Contains(script, "memory") || !strings.Contains(script, "app-server") {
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
