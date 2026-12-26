package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"

	"badseed.local/internal/store"
)

// tokenFromRequest 只读取标准 Authorization: Bearer <token>，供 CLI / SDK 使用。
func tokenFromRequest(r *http.Request) string {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func hashAPIToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// authByToken 返回令牌对应的用户与作用域；没有携带令牌时 ok=false，携带了但无效时 err 非空。
func (a *API) authByToken(r *http.Request) (user store.User, scope string, ok bool, err error) {
	tok := tokenFromRequest(r)
	if tok == "" {
		return store.User{}, "", false, nil
	}
	if !strings.HasPrefix(tok, "bsk_") {
		return store.User{}, "", true, errInvalidToken
	}
	row, e := a.st.UserByTokenHash(hashAPIToken(tok))
	if e != nil {
		return store.User{}, "", true, errInvalidToken
	}
	return row.User.User, row.Scope, true, nil
}

type tokenScopeCtxKey struct{}

// requestTokenScope 返回当前请求使用的令牌作用域；cookie 登录返回 full。
func requestTokenScope(r *http.Request) string {
	if v, ok := r.Context().Value(tokenScopeCtxKey{}).(string); ok && v != "" {
		return v
	}
	return "full"
}

// tokenScopeAllows 控制细粒度令牌能访问哪些接口：
//   - full：全部接口（等同账号身份）
//   - tasks：智能体任务与版本/审批/取消等写操作 + 工作区只读 + 查看 me/models
//   - read：仅 GET/HEAD 只读接口
func tokenScopeAllows(scope, method, path string) bool {
	// MCP 入口使用 JSON-RPC over POST（以及可选的 GET/DELETE），具体工具权限在 mcp_server.go 内按令牌作用域二次校验。
	if path == "/api/mcp" && (scope == "" || scope == "full" || scope == "read" || scope == "tasks") {
		return true
	}
	switch scope {
	case "", "full":
		return true
	case "read":
		return method == http.MethodGet || method == http.MethodHead
	case "tasks":
		if method == http.MethodGet || method == http.MethodHead {
			return path == "/api/me" || path == "/api/models" || strings.HasPrefix(path, "/api/agent/") || strings.HasPrefix(path, "/api/workspace/")
		}
		return strings.HasPrefix(path, "/api/agent/")
	}
	return false
}

type tokenAuthError struct{}

func (tokenAuthError) Error() string { return "API 令牌无效或已撤销" }

var errInvalidToken = tokenAuthError{}

func (a *API) handleListTokens(w http.ResponseWriter, r *http.Request, u store.User) {
	tokens, err := a.st.ListAPITokens(u.ID)
	if err != nil {
		writeErr(w, 500, "读取令牌失败")
		return
	}
	writeJSON(w, 200, map[string]any{"tokens": tokens})
}

func (a *API) handleCreateToken(w http.ResponseWriter, r *http.Request, u store.User) {
	var req struct {
		Name  string `json:"name"`
		Scope string `json:"scope"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, 400, "请求格式不对或内容过大")
		return
	}
	scope := strings.TrimSpace(req.Scope)
	if scope == "" {
		scope = "full"
	}
	if scope != "full" && scope != "tasks" && scope != "read" {
		writeErr(w, 400, "scope 只能是 full、tasks 或 read")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "CLI / SDK"
	}
	if len([]rune(name)) > 40 {
		writeErr(w, 400, "令牌名称最多 40 个字")
		return
	}
	existing, _ := a.st.ListAPITokens(u.ID)
	if len(existing) >= 20 {
		writeErr(w, 400, "最多保留 20 个 API 令牌，请先删除不再使用的令牌")
		return
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		writeErr(w, 500, "生成令牌失败")
		return
	}
	token := "bsk_" + hex.EncodeToString(raw)
	id, err := a.st.CreateAPIToken(u.ID, name, token[:12]+"…", hashAPIToken(token), scope)
	if err != nil {
		writeErr(w, 500, "保存令牌失败")
		return
	}
	writeJSON(w, 200, map[string]any{"id": id, "name": name, "token": token, "scope": scope, "created_at": time.Now().Unix()})
}

func (a *API) handleDeleteToken(w http.ResponseWriter, r *http.Request, u store.User) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if id <= 0 {
		writeErr(w, 400, "令牌 ID 不合法")
		return
	}
	if err := a.st.DeleteAPIToken(u.ID, id); err != nil {
		writeErr(w, 500, "删除令牌失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
