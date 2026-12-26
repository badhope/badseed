package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"badseed.local/internal/remote/sshtest"
)

func writeDockerWrapper(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	script := `#!/bin/sh
printf 'docker %s\n' "$*" >> "$FAKE_RT_LOG"
if [ "$1" = "exec" ]; then shift; fi
while [ $# -gt 0 ]; do
  case "$1" in
    -i|-it|-t) shift ;;
    *) break ;;
  esac
done
[ $# -ge 1 ] || exit 127
shift
if [ "$1" = "sh" ] && [ "$2" = "-lc" ]; then shift 2; exec sh -lc "$1"; fi
if [ "$1" = "sh" ] && [ "$2" = "-c" ]; then shift 2; exec sh -c "$1"; fi
if [ "$1" = "sh" ]; then shift; exec sh "$@"; fi
exit 127
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestM9DockerRuntimeConnectionValidationAndFlow(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "docker.txt"), []byte("inside-container"), 0o644)
	srv := sshtest.Start(t, root, "deploy", "pw")
	bin := writeDockerWrapper(t)
	logPath := filepath.Join(t.TempDir(), "rt.log")
	srv.Env = []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "FAKE_RT_LOG=" + logPath}

	base := fmt.Sprintf(`{"name":"docker 项目","host":"127.0.0.1","port":%d,"username":"deploy","auth_type":"password","secret":"pw","host_key_fingerprint":%q,"host_key_type":%q,"default_root":%q,"runtime":%%s,"runtime_target":%%s}`,
		srv.Port, srv.Fingerprint, srv.KeyType, root)
	// 校验拒绝缺目标/未知运行环境
	for _, bad := range []string{
		fmt.Sprintf(base, `"docker"`, `""`),
		fmt.Sprintf(base, `"balabala"`, `""`),
		fmt.Sprintf(base, `"docker"`, `"bad name!"`),
	} {
		rec := reqToken(a, http.MethodPost, "/api/remote/connections", tok, strings.NewReader(bad), "application/json")
		if rec.Code != 400 {
			t.Fatalf("invalid runtime should 400, got %d %s", rec.Code, rec.Body.String())
		}
	}
	body := fmt.Sprintf(base, `"docker"`, `"demo-app"`)
	rec := reqToken(a, http.MethodPost, "/api/remote/connections", tok, strings.NewReader(body), "application/json")
	if rec.Code != 200 {
		t.Fatalf("create docker conn: %d %s", rec.Code, rec.Body.String())
	}
	created := decodeM8[struct {
		Connection struct {
			ID            string `json:"id"`
			Runtime       string `json:"runtime"`
			RuntimeTarget string `json:"runtime_target"`
		} `json:"connection"`
	}](t, rec)
	if created.Connection.Runtime != "docker" || created.Connection.RuntimeTarget != "demo-app" {
		t.Fatalf("runtime not persisted: %+v", created.Connection)
	}
	connID := created.Connection.ID
	// 项目绑定后，远程命令/文件/预览相关接口通过 docker exec 工作
	projRec := reqToken(a, http.MethodPost, "/api/projects", tok, strings.NewReader(`{"name":"Docker 远程项目"}`), "application/json")
	proj := decodeM8[struct {
		Project struct {
			ID string `json:"id"`
		} `json:"project"`
	}](t, projRec).Project
	if rec := reqToken(a, http.MethodPut, "/api/projects/"+proj.ID+"/remote", tok, strings.NewReader(fmt.Sprintf(`{"connection_id":%q,"remote_root":%q}`, connID, root)), "application/json"); rec.Code != 200 {
		t.Fatalf("bind docker project: %d %s", rec.Code, rec.Body.String())
	}
	execRec := reqToken(a, http.MethodPost, "/api/projects/"+proj.ID+"/remote/exec", tok, strings.NewReader(`{"command":"printf 'api-docker-ok'"}`), "application/json")
	if execRec.Code != 200 || !strings.Contains(execRec.Body.String(), "api-docker-ok") {
		t.Fatalf("docker exec via api: %d %s", execRec.Code, execRec.Body.String())
	}
	fileRec := reqToken(a, http.MethodGet, "/api/projects/"+proj.ID+"/remote/file?path=docker.txt", tok, nil, "")
	if fileRec.Code != 200 || !strings.Contains(fileRec.Body.String(), "inside-container") {
		t.Fatalf("docker read via api: %d %s", fileRec.Code, fileRec.Body.String())
	}
	writeRec := reqToken(a, http.MethodPut, "/api/projects/"+proj.ID+"/remote/file", tok, strings.NewReader(`{"path":"written.txt","content":"via docker api"}`), "application/json")
	if writeRec.Code != 200 {
		t.Fatalf("docker write via api: %d %s", writeRec.Code, writeRec.Body.String())
	}
	if b, _ := os.ReadFile(filepath.Join(root, "written.txt")); string(b) != "via docker api" {
		t.Fatalf("docker write content = %q", b)
	}
	listRec := reqToken(a, http.MethodGet, "/api/projects/"+proj.ID+"/remote/files", tok, nil, "")
	if listRec.Code != 200 {
		t.Fatalf("docker list via api: %d", listRec.Code)
	}
	var list struct {
		Entries []struct {
			Name string `json:"name"`
		} `json:"entries"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &list)
	if len(list.Entries) < 2 {
		t.Fatalf("docker list entries: %+v", list.Entries)
	}
	if raw, _ := os.ReadFile(logPath); !strings.Contains(string(raw), "demo-app") {
		t.Fatalf("docker wrapper not used: %q", string(raw))
	}
}
