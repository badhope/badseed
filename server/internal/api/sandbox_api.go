package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

// handleSandboxPolicy 读取/保存当前用户工作区沙箱策略（网络模式、白名单、CPU/内存/PID/时长/磁盘配额）。
func (a *API) handleSandboxPolicy(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		policy, err := workspace.LoadSandboxPolicy(root)
		if err != nil {
			writeErr(w, 400, "读取沙箱策略失败："+err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{
			"policy":   policy,
			"defaults": workspace.DefaultSandboxPolicy(),
			"presets":  workspace.SandboxAllowHostsPresets(),
			"status":   workspace.SandboxStatusSnapshot(),
		})
	case http.MethodPut:
		raw, err := io.ReadAll(io.LimitReader(r.Body, 128<<10))
		if err != nil {
			writeErr(w, 400, "读取请求失败")
			return
		}
		if len(raw) > 128<<10 {
			writeErr(w, 413, "请求内容过大")
			return
		}
		var in struct {
			Policy *workspace.SandboxPolicy `json:"policy"`
		}
		var policy workspace.SandboxPolicy
		if err := json.Unmarshal(raw, &in); err == nil && in.Policy != nil {
			policy = *in.Policy
		} else if err2 := json.Unmarshal(raw, &policy); err2 != nil {
			writeErr(w, 400, "参数格式不正确：请传沙箱策略 JSON")
			return
		}
		saved, err := workspace.SaveSandboxPolicy(root, policy)
		if err != nil {
			if errors.Is(err, workspace.ErrSandboxPolicyInvalid) {
				writeErr(w, 400, err.Error())
				return
			}
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{
			"ok":       true,
			"policy":   saved,
			"defaults": workspace.DefaultSandboxPolicy(),
			"presets":  workspace.SandboxAllowHostsPresets(),
			"status":   workspace.SandboxStatusSnapshot(),
		})
	default:
		writeErr(w, 405, "不支持的请求方法")
	}
}

// handleBrowserPolicy 读取/保存当前工作区的浏览器站点策略（是否仅允许白名单 + 主机列表）。
func (a *API) handleBrowserPolicy(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		policy, err := workspace.LoadBrowserPolicy(root)
		if err != nil {
			writeErr(w, 400, "读取浏览器策略失败："+err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"policy": policy, "defaults": workspace.DefaultBrowserPolicy()})
	case http.MethodPut:
		raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		if err != nil {
			writeErr(w, 400, "读取请求失败")
			return
		}
		var in struct {
			Policy *workspace.BrowserPolicy `json:"policy"`
		}
		var policy workspace.BrowserPolicy
		if err := json.Unmarshal(raw, &in); err == nil && in.Policy != nil {
			policy = *in.Policy
		} else if err2 := json.Unmarshal(raw, &policy); err2 != nil {
			writeErr(w, 400, "参数格式不正确：请传浏览器策略 JSON")
			return
		}
		saved, err := workspace.SaveBrowserPolicy(root, policy)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "policy": saved, "defaults": workspace.DefaultBrowserPolicy()})
	default:
		writeErr(w, 405, "不支持的请求方法")
	}
}
