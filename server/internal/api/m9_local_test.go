package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupFakeWSLForAPI(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	exe := filepath.Join(dir, "wsl.exe")
	script := "#!/bin/sh\n" +
		"if [ \"$4\" = \"true\" ]; then exit 0; fi\n" +
		"if [ \"$4\" = \"sh\" ] && [ \"$5\" = \"-lc\" ]; then exec sh -lc \"$6\"; fi\n" +
		"echo 'fake wsl: unsupported args' >&2\nexit 2\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestM9LocalWSLConnectionProjectFlowAndPermission(t *testing.T) {
	setupFakeWSLForAPI(t)
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "hello.txt"), []byte("hello-from-local-wsl"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 非管理员且未开启开关时应拒绝
	body := `{"name":"本机 WSL","protocol":"local","runtime":"wsl","runtime_target":"Ubuntu-Test","default_root":"` + root + `"}`
	rec := reqToken(a, http.MethodPost, "/api/remote/connections", tok, strings.NewReader(body), "application/json")
	if rec.Code != 403 || !strings.Contains(rec.Body.String(), "只允许管理员") {
		t.Fatalf("默认应仅管理员可用：%d %s", rec.Code, rec.Body.String())
	}
	// 非法 Docker 端点应在校验阶段拒绝（即使允许 local）
	a.cfg.AllowLocalRuntime = true
	rec = reqToken(a, http.MethodPost, "/api/remote/connections", tok, strings.NewReader(`{"protocol":"local","runtime":"docker","runtime_target":"demo","local_endpoint":"tcp://10.0.0.2:2375"}`), "application/json")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "127.0.0.1") {
		t.Fatalf("非回环 Docker 地址应拒绝：%d %s", rec.Code, rec.Body.String())
	}

	// 创建本机 WSL 连接：保存前会通过假 wsl.exe 真实验证
	rec = reqToken(a, http.MethodPost, "/api/remote/connections", tok, strings.NewReader(body), "application/json")
	if rec.Code != 200 {
		t.Fatalf("创建本机 WSL 连接失败：%d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Connection struct {
			ID            string `json:"id"`
			Protocol      string `json:"protocol"`
			Runtime       string `json:"runtime"`
			RuntimeTarget string `json:"runtime_target"`
			Host          string `json:"host"`
			HasSecret     bool   `json:"has_secret"`
		} `json:"connection"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.Connection.ID == "" || created.Connection.Protocol != "local" || created.Connection.Runtime != "wsl" || created.Connection.HasSecret {
		t.Fatalf("本机连接返回异常：%v %s", err, rec.Body.String())
	}
	rec = reqToken(a, http.MethodGet, "/api/remote/connections", tok, nil, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"local_enabled":true`) || !strings.Contains(rec.Body.String(), `"local"`) {
		t.Fatalf("连接列表应标明 local_enabled：%d %s", rec.Code, rec.Body.String())
	}

	// 创建项目并绑定本机连接
	rec = reqToken(a, http.MethodPost, "/api/projects", tok, strings.NewReader(`{"name":"本机 WSL 项目"}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("创建项目失败：%d %s", rec.Code, rec.Body.String())
	}
	var projOut struct {
		Project struct {
			ID string `json:"id"`
		} `json:"project"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &projOut)
	pid := projOut.Project.ID
	if pid == "" {
		t.Fatalf("项目 ID 为空：%s", rec.Body.String())
	}
	bind := `{"connection_id":"` + created.Connection.ID + `","remote_root":"` + root + `"}`
	rec = reqToken(a, http.MethodPut, "/api/projects/"+pid+"/remote", tok, strings.NewReader(bind), "application/json")
	if rec.Code != 200 {
		t.Fatalf("绑定本机远程失败：%d %s", rec.Code, rec.Body.String())
	}
	// 读目录、读文件、写文件、执行命令全部走本机 WSL 传输
	rec = reqToken(a, http.MethodGet, "/api/projects/"+pid+"/remote/files?path=", tok, nil, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "hello.txt") {
		t.Fatalf("读取本机远程目录失败：%d %s", rec.Code, rec.Body.String())
	}
	rec = reqToken(a, http.MethodGet, "/api/projects/"+pid+"/remote/file?path=hello.txt", tok, nil, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "hello-from-local-wsl") {
		t.Fatalf("读取本机远程文件失败：%d %s", rec.Code, rec.Body.String())
	}
	rec = reqToken(a, http.MethodPut, "/api/projects/"+pid+"/remote/file", tok, strings.NewReader(`{"path":"sub/out.txt","content":"written-via-api"}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("写入本机远程文件失败：%d %s", rec.Code, rec.Body.String())
	}
	got, err := os.ReadFile(filepath.Join(root, "sub", "out.txt"))
	if err != nil || string(got) != "written-via-api" {
		t.Fatalf("远端写入未生效：%v %q", err, string(got))
	}
	rec = reqToken(a, http.MethodPost, "/api/projects/"+pid+"/remote/exec", tok, strings.NewReader(`{"command":"printf local-exec-ok"}`), "application/json")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "local-exec-ok") {
		t.Fatalf("本机远程命令执行失败：%d %s", rec.Code, rec.Body.String())
	}
	// 远程 PTY 列表初始为空，启动（假 WSL）后出现 1 个会话
	rec = reqToken(a, http.MethodGet, "/api/projects/"+pid+"/remote/terminals", tok, nil, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"terminals":[]`) {
		t.Fatalf("远程终端列表初始异常：%d %s", rec.Code, rec.Body.String())
	}
	rec = reqToken(a, http.MethodPost, "/api/projects/"+pid+"/remote/terminals", tok, strings.NewReader(`{"command":"printf 'LOCAL_PTY_OK\\n'","cols":100,"rows":30}`), "application/json")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"id":"rt`) {
		t.Fatalf("启动本机 WSL 远程终端失败：%d %s", rec.Code, rec.Body.String())
	}
	_ = reqToken(a, http.MethodPost, "/api/projects/"+pid+"/remote/terminals/stop", tok, strings.NewReader(`{"id":"rt1"}`), "application/json")
}
