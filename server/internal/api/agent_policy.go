package api

import (
	"encoding/json"
	"net/http"

	"badseed.local/internal/execpolicy"
	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

func (a *API) handleGetPolicy(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	_ = workspace.EnsureRoot(root)
	p, err := execpolicy.Load(root)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{
		"policy":  p.Custom,
		"builtin": execpolicy.BuiltinConfig(),
		"hint":    "规则是匹配完整命令文本的正则；优先级 deny > ask > allow > 默认模式。ask 在自动模式下也会请求确认，allow 在确认模式下可免确认。",
	})
}

func (a *API) handlePutPolicy(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Policy execpolicy.Config `json:"policy"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	cfg, err := execpolicy.Normalize(in.Policy)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	_ = workspace.EnsureRoot(root)
	raw, _ := json.MarshalIndent(cfg, "", "  ")
	if _, err := workspace.WriteInternal(root, ".badseed/policy.json", string(raw)+"\n"); err != nil {
		writeErr(w, 400, "保存策略失败："+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "policy": cfg})
}
