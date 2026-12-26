package api

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"badseed.local/internal/remote/sshtest"
	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

func TestM9RemoteConnectionsProjectWorkflow(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	remoteRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(remoteRoot, "readme.txt"), []byte("remote readme"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := sshtest.Start(t, remoteRoot, "deploy", "remote-pass")

	// 1. 探测主机指纹
	probe := reqToken(a, http.MethodPost, "/api/remote/connections/probe", tok, strings.NewReader(fmt.Sprintf(`{"host":"127.0.0.1","port":%d}`, srv.Port)), "application/json")
	if probe.Code != 200 {
		t.Fatalf("probe: %d %s", probe.Code, probe.Body.String())
	}
	probed := decodeM8[struct {
		HostKey     string `json:"host_key_fingerprint"`
		HostKeyType string `json:"host_key_type"`
	}](t, probe)
	if probed.HostKey != srv.Fingerprint || probed.HostKeyType != srv.KeyType {
		t.Fatalf("probe mismatch: %+v", probed)
	}

	// 2. 不确认指纹 -> 409 返回指纹供用户确认
	baseBody := func(fp string) string {
		return fmt.Sprintf(`{"name":"测试主机","host":"127.0.0.1","port":%d,"username":"deploy","auth_type":"password","secret":"remote-pass","host_key_fingerprint":%q,"default_root":%q}`,
			srv.Port, fp, remoteRoot)
	}
	rec := reqToken(a, http.MethodPost, "/api/remote/connections", tok, strings.NewReader(baseBody("")), "application/json")
	if rec.Code != 409 {
		t.Fatalf("create without fp should 409, got %d %s", rec.Code, rec.Body.String())
	}
	resp409 := decodeM8[map[string]any](t, rec)
	if resp409["code"] != "host_key_required" || resp409["host_key_fingerprint"] != srv.Fingerprint {
		t.Fatalf("409 body wrong: %+v", resp409)
	}

	// 3. 错误指纹 -> 409 主机不匹配
	wrongFP := "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	rec = reqToken(a, http.MethodPost, "/api/remote/connections", tok, strings.NewReader(baseBody(wrongFP)), "application/json")
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "指纹") {
		t.Fatalf("wrong fp should 409: %d %s", rec.Code, rec.Body.String())
	}
	// 4. 正确指纹创建成功，且响应不泄露密码
	rec = reqToken(a, http.MethodPost, "/api/remote/connections", tok, strings.NewReader(baseBody(probed.HostKey)), "application/json")
	if rec.Code != 200 {
		t.Fatalf("create conn: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "remote-pass") || strings.Contains(rec.Body.String(), "secret_cipher") {
		t.Fatalf("create response leaked secret: %s", rec.Body.String())
	}
	created := decodeM8[struct {
		Connection store.RemoteConnection `json:"connection"`
	}](t, rec)
	connID := created.Connection.ID
	if connID == "" || !created.Connection.HasSecret || created.Connection.HostKey != srv.Fingerprint {
		t.Fatalf("created conn wrong: %+v", created.Connection)
	}
	rawConn, _ := st.GetRemoteConnection(u.ID, connID)
	if rawConn.SecretCipher == "" || strings.Contains(rawConn.SecretCipher, "remote-pass") {
		t.Fatalf("secret not encrypted at rest: %q", rawConn.SecretCipher)
	}

	// 5. 列表、测试连接
	listRec := reqToken(a, http.MethodGet, "/api/remote/connections", tok, nil, "")
	if listRec.Code != 200 || !strings.Contains(listRec.Body.String(), connID) || strings.Contains(listRec.Body.String(), "remote-pass") {
		t.Fatalf("list conn: %d %s", listRec.Code, listRec.Body.String())
	}
	testRec := reqToken(a, http.MethodPost, "/api/remote/connections/"+connID+"/test", tok, nil, "")
	if testRec.Code != 200 {
		t.Fatalf("test conn: %d %s", testRec.Code, testRec.Body.String())
	}

	// 6. 创建项目并绑定远程
	projRec := reqToken(a, http.MethodPost, "/api/projects", tok, strings.NewReader(`{"name":"远程项目"}`), "application/json")
	if projRec.Code != 200 {
		t.Fatalf("create project: %d %s", projRec.Code, projRec.Body.String())
	}
	proj := decodeM8[struct {
		Project store.Project `json:"project"`
	}](t, projRec).Project
	bindRec := reqToken(a, http.MethodPut, "/api/projects/"+proj.ID+"/remote", tok, strings.NewReader(fmt.Sprintf(`{"connection_id":%q,"remote_root":%q}`, connID, remoteRoot)), "application/json")
	if bindRec.Code != 200 {
		t.Fatalf("bind: %d %s", bindRec.Code, bindRec.Body.String())
	}
	bound := decodeM8[struct {
		Project store.Project `json:"project"`
	}](t, bindRec).Project
	if bound.RemoteConnectionID != connID || bound.RemoteRoot != remoteRoot {
		t.Fatalf("bound project wrong: %+v", bound)
	}

	// 有项目绑定期间不能删除连接
	delRec := reqToken(a, http.MethodDelete, "/api/remote/connections/"+connID, tok, nil, "")
	if delRec.Code != 409 {
		t.Fatalf("delete bound conn should 409: %d %s", delRec.Code, delRec.Body.String())
	}

	// 7. 远程浏览、读、写与路径逃逸保护
	filesRec := reqToken(a, http.MethodGet, "/api/projects/"+proj.ID+"/remote/files", tok, nil, "")
	if filesRec.Code != 200 || !strings.Contains(filesRec.Body.String(), "readme.txt") {
		t.Fatalf("remote files: %d %s", filesRec.Code, filesRec.Body.String())
	}
	if rec := reqToken(a, http.MethodGet, "/api/projects/"+proj.ID+"/remote/files?path=../", tok, nil, ""); rec.Code != 400 {
		t.Fatalf("traversal list should 400: %d", rec.Code)
	}
	readRec := reqToken(a, http.MethodGet, "/api/projects/"+proj.ID+"/remote/file?path=readme.txt", tok, nil, "")
	if readRec.Code != 200 || !strings.Contains(readRec.Body.String(), "remote readme") {
		t.Fatalf("remote read: %d %s", readRec.Code, readRec.Body.String())
	}
	putRec := reqToken(a, http.MethodPut, "/api/projects/"+proj.ID+"/remote/file", tok, strings.NewReader(`{"path":"edited/note.txt","content":"来自远程编辑"}`), "application/json")
	if putRec.Code != 200 {
		t.Fatalf("remote write: %d %s", putRec.Code, putRec.Body.String())
	}
	if b, err := os.ReadFile(filepath.Join(remoteRoot, "edited", "note.txt")); err != nil || string(b) != "来自远程编辑" {
		t.Fatalf("remote write not on disk: %q %v", b, err)
	}
	// 二进制拒绝在线编辑
	if err := os.WriteFile(filepath.Join(remoteRoot, "bin.dat"), []byte{0, 1, 2, 3, 0xff}, 0o644); err != nil {
		t.Fatal(err)
	}
	if rec := reqToken(a, http.MethodGet, "/api/projects/"+proj.ID+"/remote/file?path=bin.dat", tok, nil, ""); rec.Code != 415 {
		t.Fatalf("binary remote file should 415: %d %s", rec.Code, rec.Body.String())
	}

	// 8. 远程命令
	execRec := reqToken(a, http.MethodPost, "/api/projects/"+proj.ID+"/remote/exec", tok, strings.NewReader(`{"command":"printf 'remote-ok'"}`), "application/json")
	if execRec.Code != 200 {
		t.Fatalf("remote exec: %d %s", execRec.Code, execRec.Body.String())
	}
	execOut := decodeM8[struct {
		Result struct {
			Stdout   string `json:"stdout"`
			ExitCode int    `json:"exit_code"`
		} `json:"result"`
	}](t, execRec)
	if execOut.Result.Stdout != "remote-ok" || execOut.Result.ExitCode != 0 {
		t.Fatalf("exec result wrong: %+v", execOut.Result)
	}

	// 9. 拉取到项目工作区
	if err := os.WriteFile(filepath.Join(remoteRoot, "sync", "hello.txt"), []byte("sync-hello"), 0o644); err != nil {
		if err := os.MkdirAll(filepath.Join(remoteRoot, "sync"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(remoteRoot, "sync", "hello.txt"), []byte("sync-hello"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pullRec := reqToken(a, http.MethodPost, "/api/projects/"+proj.ID+"/remote/pull", tok, strings.NewReader(`{"dry_run":false}`), "application/json")
	if pullRec.Code != 200 || !strings.Contains(pullRec.Body.String(), `"direction":"pull"`) {
		t.Fatalf("pull: %d %s", pullRec.Code, pullRec.Body.String())
	}
	localRoot := projectDirRoot(workspace.Root(a.cfg.DataDir, u.ID), proj.Dir)
	if b, err := os.ReadFile(filepath.Join(localRoot, "sync", "hello.txt")); err != nil || string(b) != "sync-hello" {
		t.Fatalf("pulled file missing: %q %v", b, err)
	}

	// 10. 推送：先预览，不带 confirm 拒绝，确认后上传
	if err := os.WriteFile(filepath.Join(localRoot, "push.txt"), []byte("from-local"), 0o644); err != nil {
		t.Fatal(err)
	}
	pushPreview := reqToken(a, http.MethodPost, "/api/projects/"+proj.ID+"/remote/push", tok, strings.NewReader(`{"dry_run":true}`), "application/json")
	if pushPreview.Code != 200 || !strings.Contains(pushPreview.Body.String(), `"push.txt"`) {
		t.Fatalf("push dry run: %d %s", pushPreview.Code, pushPreview.Body.String())
	}
	if _, err := os.Stat(filepath.Join(remoteRoot, "push.txt")); err == nil {
		t.Fatal("dry-run push must not write remote")
	}
	pushNoConfirm := reqToken(a, http.MethodPost, "/api/projects/"+proj.ID+"/remote/push", tok, strings.NewReader(`{"dry_run":false}`), "application/json")
	if pushNoConfirm.Code != 400 {
		t.Fatalf("push without confirm should 400: %d %s", pushNoConfirm.Code, pushNoConfirm.Body.String())
	}
	pushRec := reqToken(a, http.MethodPost, "/api/projects/"+proj.ID+"/remote/push", tok, strings.NewReader(`{"dry_run":false,"confirm":true}`), "application/json")
	if pushRec.Code != 200 {
		t.Fatalf("push: %d %s", pushRec.Code, pushRec.Body.String())
	}
	if b, err := os.ReadFile(filepath.Join(remoteRoot, "push.txt")); err != nil || string(b) != "from-local" {
		t.Fatalf("remote push missing: %q %v", b, err)
	}

	// 11. 远程端口预览（SSH direct-tcpip，剥离登录 Cookie）
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			http.Error(w, "cookie leaked", 500)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Set-Cookie", "remote=x")
		_, _ = w.Write([]byte("remote-preview"))
	}))
	defer upstream.Close()
	port := upstream.Listener.Addr().(*net.TCPAddr).Port
	previewReq := httptest.NewRequest(http.MethodGet, "/api/projects/"+proj.ID+"/remote/preview/"+strconv.Itoa(port)+"/", nil)
	previewReq.Header.Set("Authorization", "Bearer "+tok)
	previewReq.Header.Set("Cookie", "bs_session=secret-cookie")
	previewRec := httptest.NewRecorder()
	a.mux.ServeHTTP(previewRec, previewReq)
	if previewRec.Code != 200 || previewRec.Body.String() != "remote-preview" {
		t.Fatalf("preview: %d %s", previewRec.Code, previewRec.Body.String())
	}
	if previewRec.Header().Get("Set-Cookie") != "" || strings.Contains(previewRec.Body.String(), "cookie leaked") {
		t.Fatalf("preview cookie boundary failed: headers=%v body=%q", previewRec.Header(), previewRec.Body.String())
	}

	// 12. 其他用户无法访问或删除该连接
	other, err := st.UpsertUser("other-remote@example.com")
	if err != nil {
		t.Fatal(err)
	}
	otherTok := "bsk_full_otherremote_1234567890abcdef"
	if _, err := st.CreateAPIToken(other.ID, "full", otherTok[:12], hashAPIToken(otherTok), "full"); err != nil {
		t.Fatal(err)
	}
	if rec := reqToken(a, http.MethodPost, "/api/remote/connections/"+connID+"/test", otherTok, nil, ""); rec.Code != 404 {
		t.Fatalf("other user test should 404: %d", rec.Code)
	}
	if rec := reqToken(a, http.MethodGet, "/api/projects/"+proj.ID+"/remote/files", otherTok, nil, ""); rec.Code != 404 {
		t.Fatalf("other user project files should 404: %d", rec.Code)
	}

	// 13. 解除绑定后删除连接成功；审计已记录
	unbind := reqToken(a, http.MethodPut, "/api/projects/"+proj.ID+"/remote", tok, strings.NewReader(`{"connection_id":""}`), "application/json")
	if unbind.Code != 200 {
		t.Fatalf("unbind: %d %s", unbind.Code, unbind.Body.String())
	}
	if rec := reqToken(a, http.MethodDelete, "/api/remote/connections/"+connID, tok, nil, ""); rec.Code != 200 {
		t.Fatalf("delete conn after unbind: %d %s", rec.Code, rec.Body.String())
	}
	audit := st.ListAudit(100)
	seen := map[string]bool{}
	for _, e := range audit {
		seen[e.Action] = true
	}
	for _, want := range []string{"remote.create", "remote.test", "remote.exec", "remote.pull", "remote.push", "remote.delete"} {
		if !seen[want] {
			t.Fatalf("audit missing %s; have %v", want, seen)
		}
	}
}
