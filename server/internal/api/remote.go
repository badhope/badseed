package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"badseed.local/internal/remote"
	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

var dockerTargetRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

type remoteConnInput struct {
	Name          string `json:"name"`
	Protocol      string `json:"protocol"`
	Host          string `json:"host"`
	Port          int    `json:"port"`
	Username      string `json:"username"`
	AuthType      string `json:"auth_type"`
	Secret        string `json:"secret"`
	Passphrase    string `json:"passphrase"`
	HostKey       string `json:"host_key_fingerprint"`
	HostKeyType   string `json:"host_key_type"`
	Runtime       string `json:"runtime"`
	RuntimeTarget string `json:"runtime_target"`
	LocalEndpoint string `json:"local_endpoint"`
	DefaultRoot   string `json:"default_root"`
}

func remoteSpecOf(c store.RemoteConnection) remote.ConnSpec {
	return remote.ConnSpec{
		Protocol: c.Protocol,
		Host:     c.Host, Port: c.Port, Username: c.Username, AuthType: c.AuthType,
		HostKey: c.HostKey, HostKeyType: c.HostKeyType,
		Runtime: c.Runtime, RuntimeTarget: c.RuntimeTarget, LocalEndpoint: c.LocalEndpoint,
	}
}

// localRuntimeAllowed 本机 Docker/WSL 连接会在 Badseed 所在机器执行命令，只允许管理员或显式开启服务端开关时使用。
func (a *API) localRuntimeAllowed(u store.User) bool {
	if a.cfg.AllowLocalRuntime {
		return true
	}
	row, err := a.st.GetUserByID(u.ID)
	return err == nil && row.Role == "admin"
}

func remoteAuditTarget(c store.RemoteConnection) string {
	if c.Protocol == "local" {
		return fmt.Sprintf("local %s %s", c.Runtime, c.RuntimeTarget)
	}
	return fmt.Sprintf("%s@%s:%d", c.Username, c.Host, c.Port)
}

func (a *API) remoteDial(ctx context.Context, c store.RemoteConnection) (*remote.Client, error) {
	secret, err := remote.DecryptSecret(a.cfg.Secret, c.SecretCipher)
	if err != nil {
		return nil, err
	}
	pass, err := remote.DecryptSecret(a.cfg.Secret, c.PassphraseCipher)
	if err != nil {
		return nil, err
	}
	return remote.Dial(ctx, remoteSpecOf(c), secret, pass, remote.DialOptions{Timeout: 10 * time.Second})
}

func writeRemoteDialError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, remote.ErrHostKeyMismatch):
		writeErr(w, 409, "远程主机指纹与保存的不一致，连接已中止；如确认主机已更换，请重新探测并更新连接")
	case errors.Is(err, remote.ErrHostKeyUnknown):
		writeErr(w, 409, "尚未确认远程主机指纹，请先探测并核对指纹后再保存")
	default:
		writeErr(w, 502, "远程连接失败："+err.Error())
	}
}

func validateRemoteInput(in *remoteConnInput, creating bool) error {
	in.Name = strings.TrimSpace(in.Name)
	in.Protocol = strings.ToLower(strings.TrimSpace(in.Protocol))
	if in.Protocol == "" {
		in.Protocol = "ssh"
	}
	if in.Protocol != "ssh" && in.Protocol != "local" {
		return errors.New("连接协议只支持 SSH（远程主机）或 local（本机 Docker / WSL）")
	}
	if in.Protocol == "local" {
		if in.Name == "" {
			in.Name = strings.TrimSpace(in.RuntimeTarget)
			if in.Name == "" {
				in.Name = "本机运行环境"
			}
		}
		if len([]rune(in.Name)) > 40 {
			return errors.New("连接名称最多 40 字")
		}
		in.Runtime = strings.ToLower(strings.TrimSpace(in.Runtime))
		in.RuntimeTarget = strings.TrimSpace(in.RuntimeTarget)
		switch in.Runtime {
		case "docker":
			if !dockerTargetRe.MatchString(in.RuntimeTarget) {
				return errors.New("Docker 容器名不能为空，只能包含字母、数字、点、下划线和连字符（最多 128 字符）")
			}
			ep, err := remote.NormalizeDockerEndpoint(in.LocalEndpoint)
			if err != nil {
				return err
			}
			in.LocalEndpoint = ep
		case "wsl":
			if in.RuntimeTarget == "" || len([]rune(in.RuntimeTarget)) > 64 || strings.ContainsAny(in.RuntimeTarget, "\x00\r\n") {
				return errors.New("请填写 WSL 发行版名称（例如 Ubuntu-22.04，最多 64 字）")
			}
			in.LocalEndpoint = ""
		case "host":
			return errors.New("本机连接只支持 Docker 容器或 WSL 运行环境；直接本机目录请使用工作区")
		default:
			return errors.New("本机运行环境只支持 Docker 容器或 WSL 发行版")
		}
		if in.DefaultRoot != "" {
			root, err := remote.NormalizeRemoteRoot(in.DefaultRoot)
			if err != nil {
				return err
			}
			in.DefaultRoot = root
		}
		in.Host, in.Port, in.Username = "", 0, ""
		in.AuthType, in.Secret, in.Passphrase = "password", "", ""
		in.HostKey, in.HostKeyType = "", ""
		return nil
	}
	if in.Name == "" {
		in.Name = strings.TrimSpace(in.Host)
	}
	if in.Name == "" || len([]rune(in.Name)) > 40 {
		return errors.New("连接名称不能为空且最多 40 字")
	}
	in.Host = strings.TrimSpace(in.Host)
	if in.Port == 0 {
		in.Port = 22
	}
	if err := remote.ValidateHostPort(in.Host, in.Port); err != nil {
		return err
	}
	in.Username = strings.TrimSpace(in.Username)
	if in.Username == "" || len(in.Username) > 64 || strings.ContainsAny(in.Username, " \t\r\n\x00") {
		return errors.New("SSH 用户名不能为空且不能包含空格")
	}
	in.AuthType = strings.TrimSpace(strings.ToLower(in.AuthType))
	if in.AuthType == "" {
		in.AuthType = "password"
	}
	if in.AuthType != "password" && in.AuthType != "key" {
		return errors.New("认证方式只支持密码或 SSH 私钥")
	}
	if in.AuthType == "password" {
		in.Passphrase = ""
	}
	if creating || in.Secret != "" {
		if strings.TrimSpace(in.Secret) == "" {
			if in.AuthType == "key" {
				return errors.New("请填写 SSH 私钥")
			}
			return errors.New("请填写 SSH 密码")
		}
	}
	if len(in.Secret) > 32*1024 {
		return errors.New("SSH 凭据过长")
	}
	if in.DefaultRoot != "" {
		root, err := remote.NormalizeRemoteRoot(in.DefaultRoot)
		if err != nil {
			return err
		}
		in.DefaultRoot = root
	}
	in.HostKey = strings.TrimSpace(in.HostKey)
	if in.HostKey != "" && !strings.HasPrefix(in.HostKey, "SHA256:") {
		return errors.New("主机指纹格式不正确，应形如 SHA256:xxxx")
	}
	in.Runtime = strings.ToLower(strings.TrimSpace(in.Runtime))
	if in.Runtime == "" {
		in.Runtime = "host"
	}
	in.RuntimeTarget = strings.TrimSpace(in.RuntimeTarget)
	switch in.Runtime {
	case "host":
		in.RuntimeTarget = ""
	case "docker":
		if !dockerTargetRe.MatchString(in.RuntimeTarget) {
			return errors.New("Docker 容器名不能为空，只能包含字母、数字、点、下划线和连字符（最多 128 字符）")
		}
	case "wsl":
		if in.RuntimeTarget == "" || len([]rune(in.RuntimeTarget)) > 64 || strings.ContainsAny(in.RuntimeTarget, "\x00\r\n") {
			return errors.New("请填写 WSL 发行版名称（例如 Ubuntu-22.04，最多 64 字）")
		}
	default:
		return errors.New("运行环境只支持直接 SSH、Docker 容器或 WSL 发行版")
	}
	return nil
}

// handleRemoteProbe 探测主机指纹（不发送任何凭据），供用户核对后再保存连接。
func (a *API) handleRemoteProbe(w http.ResponseWriter, r *http.Request, u store.User) {
	if !limiter.allow("remote-probe:"+fmt.Sprint(u.ID), 30, time.Minute) {
		rateLimited(w, "探测太频繁，请稍后再试")
		return
	}
	var in struct {
		Host string `json:"host"`
		Port int    `json:"port"`
	}
	if err := readJSONChecked(w, r, &in, 8<<10); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	if in.Port == 0 {
		in.Port = 22
	}
	fp, kt, err := remote.ProbeHostKey(r.Context(), in.Host, in.Port, 8*time.Second)
	if err != nil {
		writeErr(w, 502, "探测主机指纹失败："+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"host_key_fingerprint": fp, "host_key_type": kt})
}

func (a *API) handleListRemoteConnections(w http.ResponseWriter, r *http.Request, u store.User) {
	list, err := a.st.ListRemoteConnections(u.ID)
	if err != nil {
		writeErr(w, 500, "加载远程连接失败")
		return
	}
	writeJSON(w, 200, map[string]any{"connections": list, "protocols": []string{"ssh", "local"}, "local_enabled": a.localRuntimeAllowed(u)})
}

func (a *API) handleCreateRemoteConnection(w http.ResponseWriter, r *http.Request, u store.User) {
	var in remoteConnInput
	if err := readJSONChecked(w, r, &in, 128<<10); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	if err := validateRemoteInput(&in, true); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if in.Protocol == "local" && !a.localRuntimeAllowed(u) {
		writeErr(w, 403, "本机 Docker / WSL 传输只允许管理员使用；可由服务端显式开启 BS_ALLOW_LOCAL_RUNTIME=1")
		return
	}
	if in.Protocol != "local" && in.HostKey == "" {
		fp, kt, err := remote.ProbeHostKey(r.Context(), in.Host, in.Port, 8*time.Second)
		if err != nil {
			writeErr(w, 502, "探测主机指纹失败："+err.Error())
			return
		}
		writeJSON(w, 409, map[string]any{
			"error":                "请先核对并确认远程主机指纹，再保存连接",
			"code":                 "host_key_required",
			"host_key_fingerprint": fp,
			"host_key_type":        kt,
		})
		return
	}
	secretCipher, err := remote.EncryptSecret(a.cfg.Secret, in.Secret)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	passCipher, err := remote.EncryptSecret(a.cfg.Secret, in.Passphrase)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	c := store.RemoteConnection{
		UserID: u.ID, Name: in.Name, Protocol: in.Protocol, Host: in.Host, Port: in.Port,
		Username: in.Username, AuthType: in.AuthType, SecretCipher: secretCipher, PassphraseCipher: passCipher,
		HostKey: in.HostKey, HostKeyType: in.HostKeyType, Runtime: in.Runtime, RuntimeTarget: in.RuntimeTarget, LocalEndpoint: in.LocalEndpoint, DefaultRoot: in.DefaultRoot,
	}
	// 保存前先真正建立一次连接，确保地址、凭据和主机指纹都可用。
	client, derr := a.remoteDial(r.Context(), c)
	if derr != nil {
		writeRemoteDialError(w, derr)
		return
	}
	_ = client.Close()
	saved, err := a.st.CreateRemoteConnection(c)
	if err != nil {
		writeErr(w, 500, "保存远程连接失败")
		return
	}
	_ = a.st.SetRemoteConnectionTest(u.ID, saved.ID, true, "")
	saved, _ = a.st.GetRemoteConnection(u.ID, saved.ID)
	a.audit(u, "remote.create", saved.ID, remoteAuditTarget(saved))
	writeJSON(w, 200, map[string]any{"connection": saved})
}

func (a *API) handleUpdateRemoteConnection(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	old, err := a.st.GetRemoteConnection(u.ID, id)
	if err != nil {
		writeErr(w, 404, "远程连接不存在")
		return
	}
	var in remoteConnInput
	if err := readJSONChecked(w, r, &in, 128<<10); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	if strings.TrimSpace(in.Name) == "" {
		in.Name = old.Name
	}
	if strings.TrimSpace(in.Protocol) == "" {
		in.Protocol = old.Protocol
	}
	if strings.TrimSpace(in.Host) == "" {
		in.Host = old.Host
	}
	if in.Port == 0 {
		in.Port = old.Port
	}
	if strings.TrimSpace(in.Username) == "" {
		in.Username = old.Username
	}
	if strings.TrimSpace(in.AuthType) == "" {
		in.AuthType = old.AuthType
	}
	if strings.TrimSpace(in.Runtime) == "" {
		in.Runtime = old.Runtime
	}
	if strings.TrimSpace(in.RuntimeTarget) == "" && in.Runtime == old.Runtime {
		in.RuntimeTarget = old.RuntimeTarget
	}
	if strings.TrimSpace(in.LocalEndpoint) == "" && strings.EqualFold(in.Protocol, "local") && old.Protocol == "local" && in.Runtime == old.Runtime {
		in.LocalEndpoint = old.LocalEndpoint
	}
	if err := validateRemoteInput(&in, false); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if in.Protocol == "local" && !a.localRuntimeAllowed(u) {
		writeErr(w, 403, "本机 Docker / WSL 传输只允许管理员使用；可由服务端显式开启 BS_ALLOW_LOCAL_RUNTIME=1")
		return
	}
	secretCipher := old.SecretCipher
	passCipher := old.PassphraseCipher
	if in.Protocol == "local" {
		secretCipher, passCipher = "", ""
		in.HostKey, in.HostKeyType = "", ""
	} else {
		if in.AuthType != old.AuthType && strings.TrimSpace(in.Secret) == "" {
			writeErr(w, 400, "切换认证方式需要重新填写凭据")
			return
		}
		if (in.Host != old.Host || in.Port != old.Port || in.Username != old.Username) && in.HostKey == "" {
			writeErr(w, 400, "更换主机地址/端口/用户后需要重新探测并确认主机指纹")
			return
		}
		if in.HostKey == "" {
			in.HostKey, in.HostKeyType = old.HostKey, old.HostKeyType
		}
		if strings.TrimSpace(in.Secret) != "" {
			secretCipher, err = remote.EncryptSecret(a.cfg.Secret, in.Secret)
			if err != nil {
				writeErr(w, 500, err.Error())
				return
			}
		}
		if in.AuthType == "password" {
			passCipher = ""
		} else if strings.TrimSpace(in.Passphrase) != "" {
			passCipher, err = remote.EncryptSecret(a.cfg.Secret, in.Passphrase)
			if err != nil {
				writeErr(w, 500, err.Error())
				return
			}
		}
	}
	c := old
	c.Name, c.Protocol, c.Host, c.Port, c.Username, c.AuthType = in.Name, in.Protocol, in.Host, in.Port, in.Username, in.AuthType
	c.SecretCipher, c.PassphraseCipher, c.HostKey, c.HostKeyType = secretCipher, passCipher, in.HostKey, in.HostKeyType
	c.Runtime, c.RuntimeTarget, c.LocalEndpoint, c.DefaultRoot = in.Runtime, in.RuntimeTarget, in.LocalEndpoint, in.DefaultRoot
	client, derr := a.remoteDial(r.Context(), c)
	if derr != nil {
		writeRemoteDialError(w, derr)
		return
	}
	_ = client.Close()
	updated, err := a.st.UpdateRemoteConnection(c)
	if err != nil {
		writeErr(w, 500, "更新远程连接失败")
		return
	}
	_ = a.st.SetRemoteConnectionTest(u.ID, updated.ID, true, "")
	updated, _ = a.st.GetRemoteConnection(u.ID, updated.ID)
	a.audit(u, "remote.update", updated.ID, remoteAuditTarget(updated))
	writeJSON(w, 200, map[string]any{"connection": updated})
}

func (a *API) handleDeleteRemoteConnection(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	c, err := a.st.GetRemoteConnection(u.ID, id)
	if err != nil {
		writeErr(w, 404, "远程连接不存在")
		return
	}
	if c.ProjectCount > 0 {
		writeErr(w, 409, fmt.Sprintf("仍有 %d 个项目绑定该连接，请先在项目中解除绑定", c.ProjectCount))
		return
	}
	if err := a.st.DeleteRemoteConnection(u.ID, id); err != nil {
		writeErr(w, 404, "远程连接不存在")
		return
	}
	a.audit(u, "remote.delete", id, remoteAuditTarget(c))
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) handleTestRemoteConnection(w http.ResponseWriter, r *http.Request, u store.User) {
	if !limiter.allow("remote-test:"+fmt.Sprint(u.ID), 30, time.Minute) {
		rateLimited(w, "测试太频繁，请稍后再试")
		return
	}
	id := r.PathValue("id")
	c, err := a.st.GetRemoteConnection(u.ID, id)
	if err != nil {
		writeErr(w, 404, "远程连接不存在")
		return
	}
	if c.Protocol == "local" && !a.localRuntimeAllowed(u) {
		writeErr(w, 403, "本机 Docker / WSL 传输只允许管理员使用")
		return
	}
	start := time.Now()
	client, derr := a.remoteDial(r.Context(), c)
	if derr != nil {
		_ = a.st.SetRemoteConnectionTest(u.ID, id, false, derr.Error())
		a.audit(u, "remote.test", id, "failed")
		writeRemoteDialError(w, derr)
		return
	}
	_ = client.Close()
	ms := time.Since(start).Milliseconds()
	_ = a.st.SetRemoteConnectionTest(u.ID, id, true, "")
	a.audit(u, "remote.test", id, fmt.Sprintf("ok %dms", ms))
	updated, _ := a.st.GetRemoteConnection(u.ID, id)
	writeJSON(w, 200, map[string]any{"ok": true, "latency_ms": ms, "connection": updated})
}

// handleSetProjectRemote 绑定/解除项目与远程连接。
func (a *API) handleSetProjectRemote(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	p, err := a.st.GetProject(u.ID, id)
	if err != nil {
		writeErr(w, 404, "项目不存在")
		return
	}
	var in struct {
		ConnectionID string `json:"connection_id"`
		RemoteRoot   string `json:"remote_root"`
	}
	if err := readJSONChecked(w, r, &in, 8<<10); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	if a.st.HasActiveAgentTaskInWorkdir(u.ID, p.Dir) {
		writeErr(w, 409, "项目里还有任务正在运行，等结束后才能调整远程绑定")
		return
	}
	connID := strings.TrimSpace(in.ConnectionID)
	root := ""
	if connID != "" {
		if p.Dir == "" {
			writeErr(w, 400, "旧共享工作区项目不能绑定远程目录；请先新建一个独立项目再绑定")
			return
		}
		conn, cerr := a.st.GetRemoteConnection(u.ID, connID)
		if cerr != nil {
			writeErr(w, 400, "远程连接不存在")
			return
		}
		if conn.Protocol == "local" && !a.localRuntimeAllowed(u) {
			writeErr(w, 403, "本机 Docker / WSL 传输只允许管理员使用")
			return
		}
		root, err = remote.NormalizeRemoteRoot(in.RemoteRoot)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	}
	if err := a.st.SetProjectRemote(u.ID, id, connID, root); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	a.audit(u, "remote.project_bind", id, "connection="+connID)
	updated, _ := a.st.GetProject(u.ID, id)
	writeJSON(w, 200, map[string]any{"project": updated})
}

func (a *API) loadRemoteProject(w http.ResponseWriter, r *http.Request, u store.User) (store.Project, store.RemoteConnection, *remote.Client, bool) {
	p, err := a.st.GetProject(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "项目不存在")
		return p, store.RemoteConnection{}, nil, false
	}
	if p.RemoteConnectionID == "" || p.RemoteRoot == "" {
		writeErr(w, 400, "该项目还没有绑定远程连接与远程根目录")
		return p, store.RemoteConnection{}, nil, false
	}
	conn, err := a.st.GetRemoteConnection(u.ID, p.RemoteConnectionID)
	if err != nil {
		writeErr(w, 400, "项目绑定的远程连接不存在")
		return p, store.RemoteConnection{}, nil, false
	}
	if conn.Protocol == "local" && !a.localRuntimeAllowed(u) {
		writeErr(w, 403, "本机 Docker / WSL 传输只允许管理员使用")
		return p, conn, nil, false
	}
	client, derr := a.remoteDial(r.Context(), conn)
	if derr != nil {
		writeRemoteDialError(w, derr)
		return p, conn, nil, false
	}
	return p, conn, client, true
}

func (a *API) handleProjectRemoteFiles(w http.ResponseWriter, r *http.Request, u store.User) {
	p, _, client, ok := a.loadRemoteProject(w, r, u)
	if !ok {
		return
	}
	defer client.Close()
	entries, cleanRel, truncated, err := client.ListDir(p.RemoteRoot, r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"path": cleanRel, "entries": entries, "truncated": truncated, "remote_root": p.RemoteRoot, "connection_id": p.RemoteConnectionID})
}

func (a *API) handleProjectRemoteFileGet(w http.ResponseWriter, r *http.Request, u store.User) {
	p, _, client, ok := a.loadRemoteProject(w, r, u)
	if !ok {
		return
	}
	defer client.Close()
	data, cleanRel, err := client.ReadFile(p.RemoteRoot, r.URL.Query().Get("path"), remote.MaxReadBytes)
	if err != nil {
		if errors.Is(err, remote.ErrTooLarge) {
			writeErr(w, 413, "远程文件超过 1MB，请使用同步拉取到工作区后查看")
			return
		}
		writeErr(w, 400, err.Error())
		return
	}
	if !utf8.Valid(data) || strings.ContainsRune(string(data), '\x00') {
		writeErr(w, 415, "二进制文件暂不支持在线编辑，请使用同步拉取到工作区")
		return
	}
	writeJSON(w, 200, map[string]any{"path": cleanRel, "content": string(data), "size": len(data)})
}

func (a *API) handleProjectRemoteFilePut(w http.ResponseWriter, r *http.Request, u store.User) {
	p, _, client, ok := a.loadRemoteProject(w, r, u)
	if !ok {
		return
	}
	defer client.Close()
	var in struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := readJSONChecked(w, r, &in, 16<<20); err != nil {
		writeErr(w, 413, "文件内容过大或请求格式错误（上限 2MB）")
		return
	}
	if len(in.Content) > remote.MaxWriteBytes {
		writeErr(w, 413, "文件内容超过 2MB")
		return
	}
	cleanRel, err := client.WriteFile(p.RemoteRoot, in.Path, []byte(in.Content))
	if err != nil {
		if errors.Is(err, remote.ErrTooLarge) {
			writeErr(w, 413, "文件内容超过 2MB")
			return
		}
		writeErr(w, 400, err.Error())
		return
	}
	a.audit(u, "remote.file_write", p.ID+":"+cleanRel, fmt.Sprintf("bytes=%d", len(in.Content)))
	writeJSON(w, 200, map[string]any{"ok": true, "path": cleanRel, "size": len(in.Content)})
}

func (a *API) handleProjectRemoteExec(w http.ResponseWriter, r *http.Request, u store.User) {
	if !limiter.allow("remote-exec:"+fmt.Sprint(u.ID), 30, time.Minute) {
		rateLimited(w, "远程命令执行太频繁，请稍后再试")
		return
	}
	p, _, client, ok := a.loadRemoteProject(w, r, u)
	if !ok {
		return
	}
	defer client.Close()
	var in struct {
		Command        string `json:"command"`
		TimeoutSeconds int    `json:"timeout_seconds"`
	}
	if err := readJSONChecked(w, r, &in, 16<<10); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	if strings.TrimSpace(in.Command) == "" {
		writeErr(w, 400, "命令不能为空")
		return
	}
	if len(in.Command) > 4000 {
		writeErr(w, 400, "命令太长（最多 4000 字符）")
		return
	}
	timeout := time.Duration(in.TimeoutSeconds) * time.Second
	if in.TimeoutSeconds <= 0 {
		timeout = 30 * time.Second
	}
	if timeout > remote.MaxExecTimeout {
		timeout = remote.MaxExecTimeout
	}
	res, err := client.Exec(r.Context(), p.RemoteRoot, in.Command, timeout)
	if err != nil {
		writeErr(w, 502, "远程命令执行失败："+err.Error())
		return
	}
	a.audit(u, "remote.exec", p.ID, fmt.Sprintf("exit=%d timed_out=%v duration_ms=%d", res.ExitCode, res.TimedOut, res.DurationMS))
	writeJSON(w, 200, map[string]any{"result": res})
}

func (a *API) handleProjectRemotePull(w http.ResponseWriter, r *http.Request, u store.User) {
	p, _, client, ok := a.loadRemoteProject(w, r, u)
	if !ok {
		return
	}
	defer client.Close()
	var in struct {
		DryRun bool `json:"dry_run"`
		Force  bool `json:"force"`
	}
	_ = readJSONChecked(w, r, &in, 8<<10)
	localRoot := projectDirRoot(workspace.Root(a.cfg.DataDir, u.ID), p.Dir)
	res, err := client.SyncPull(r.Context(), p.RemoteRoot, localRoot, p.RemoteConnectionID, in.DryRun, in.Force)
	if err != nil {
		writeErr(w, 502, "拉取远程文件失败："+err.Error())
		return
	}
	if !in.DryRun {
		_ = a.st.SetProjectRemoteSyncAt(u.ID, p.ID, time.Now().Unix())
		a.audit(u, "remote.pull", p.ID, fmt.Sprintf("changed=%d skipped=%d conflicts=%d bytes=%d", res.Changed, res.Skipped, len(res.Conflicts), res.Bytes))
	}
	writeJSON(w, 200, map[string]any{"result": res})
}

func (a *API) handleProjectRemotePush(w http.ResponseWriter, r *http.Request, u store.User) {
	p, _, client, ok := a.loadRemoteProject(w, r, u)
	if !ok {
		return
	}
	defer client.Close()
	var in struct {
		DryRun  *bool `json:"dry_run"`
		Confirm bool  `json:"confirm"`
		Force   bool  `json:"force"`
	}
	if err := readJSONChecked(w, r, &in, 8<<10); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	dryRun := true
	if in.DryRun != nil {
		dryRun = *in.DryRun
	}
	if !dryRun && !in.Confirm {
		writeErr(w, 400, "推送会修改远程文件，请先预览并确认后再推送")
		return
	}
	localRoot := projectDirRoot(workspace.Root(a.cfg.DataDir, u.ID), p.Dir)
	res, err := client.SyncPush(r.Context(), p.RemoteRoot, localRoot, p.RemoteConnectionID, dryRun, in.Force)
	if err != nil {
		writeErr(w, 502, "推送本地文件失败："+err.Error())
		return
	}
	if !dryRun {
		_ = a.st.SetProjectRemoteSyncAt(u.ID, p.ID, time.Now().Unix())
		a.audit(u, "remote.push", p.ID, fmt.Sprintf("changed=%d skipped=%d conflicts=%d bytes=%d", res.Changed, res.Skipped, len(res.Conflicts), res.Bytes))
	}
	writeJSON(w, 200, map[string]any{"result": res})
}

// handleProjectRemotePreviewRoot 把缺少尾部斜杠的预览地址补成目录形式，保证页面内相对路径正确。
func (a *API) handleProjectRemotePreviewRoot(w http.ResponseWriter, r *http.Request, u store.User) {
	p, err := a.st.GetProject(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "项目不存在")
		return
	}
	portStr := r.PathValue("port")
	if n, err := strconv.Atoi(portStr); err != nil || n < 1 || n > 65535 {
		writeErr(w, 400, "端口不合法")
		return
	}
	target := "/api/projects/" + p.ID + "/remote/preview/" + portStr + "/"
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	http.Redirect(w, r, target, http.StatusFound)
}

// handleProjectRemotePreview 通过 SSH 直接连接远端 127.0.0.1:port 并代理 HTTP，相当于安全的远程端口转发预览。
func (a *API) handleProjectRemotePreview(w http.ResponseWriter, r *http.Request, u store.User) {
	p, _, client, ok := a.loadRemoteProject(w, r, u)
	if !ok {
		return
	}
	defer client.Close()
	portStr := r.PathValue("port")
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		writeErr(w, 400, "端口不合法")
		return
	}
	prefix := "/api/projects/" + p.ID + "/remote/preview/" + portStr
	remote.ProxyRemoteHTTP(client, port, w, r, prefix)
}
