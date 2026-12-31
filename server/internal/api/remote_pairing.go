package api

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"time"

	"badseed.local/internal/store"
)

// 移动远控配对：电脑端生成短期二维码令牌，手机扫码后发起绑定请求，电脑端点击允许才完成配对。
// 生产环境持久化到 SQLite（TTL 10 分钟，重启不丢未过期配对）；单元测试无 store 时退回进程内状态机。
type remotePairing struct {
	Token      string `json:"token"`
	Code       string `json:"code"`
	UserID     int64  `json:"-"`
	Workspace  string `json:"workspace"`
	DeviceName string `json:"device_name"`
	Status     string `json:"status"` // waiting | requested | approved | rejected
	CreatedAt  int64  `json:"created_at"`
	ExpiresAt  int64  `json:"expires_at"`
}

var (
	remotePairingMu sync.Mutex
	remotePairings  = map[string]*remotePairing{}
	remotePairTTL   = 10 * time.Minute
)

func remotePairHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}

func remotePairCode() string {
	const digits = "0123456789"
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "000000"
	}
	for i := range b {
		b[i] = digits[int(b[i])%len(digits)]
	}
	return string(b)
}

func remotePairSweepLocked(now int64) {
	for k, p := range remotePairings {
		if p.ExpiresAt <= now {
			delete(remotePairings, k)
		}
	}
}

func remotePairView(p *remotePairing) remotePairing {
	return remotePairing{Token: p.Token, Code: p.Code, Workspace: p.Workspace, DeviceName: p.DeviceName, Status: p.Status, CreatedAt: p.CreatedAt, ExpiresAt: p.ExpiresAt}
}

// handleCreateRemotePairing 电脑端生成短期移动远控配对二维码。
func (a *API) handleCreateRemotePairing(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Workspace string `json:"workspace"`
	}
	if r.ContentLength != 0 {
		if err := readJSONChecked(w, r, &in, 8<<10); err != nil {
			writeErr(w, 400, "请求格式错误")
			return
		}
	}
	ws := strings.TrimSpace(in.Workspace)
	if len([]rune(ws)) > 120 {
		ws = string([]rune(ws)[:120])
	}
	if ws == "" {
		ws = "主工作区"
	}
	token := remotePairHex(24)
	if token == "" {
		writeErr(w, 500, "生成配对令牌失败")
		return
	}
	now := time.Now()
	p := &remotePairing{Token: token, Code: remotePairCode(), UserID: u.ID, Workspace: ws, Status: "waiting", CreatedAt: now.Unix(), ExpiresAt: now.Add(remotePairTTL).Unix()}
	remotePairingMu.Lock()
	var perr error
	if a.st != nil {
		perr = a.st.CreateRemotePairing(p.toStore())
	} else {
		remotePairSweepLocked(now.Unix())
		// 同一用户只保留最近一个未过期的待确认配对，避免旧二维码被误扫。
		for k, old := range remotePairings {
			if old.UserID == u.ID && old.Status != "approved" {
				delete(remotePairings, k)
			}
		}
		remotePairings[token] = p
	}
	remotePairingMu.Unlock()
	if perr != nil {
		writeErr(w, 500, "保存配对状态失败")
		return
	}
	writeJSON(w, 200, map[string]any{"pairing": remotePairView(p), "ttl_seconds": int(remotePairTTL.Seconds())})
}

func (a *API) remotePairGet(w http.ResponseWriter, r *http.Request, u store.User) (*remotePairing, bool) {
	token := strings.TrimSpace(r.PathValue("token"))
	if token == "" {
		writeErr(w, 400, "缺少配对令牌")
		return nil, false
	}
	now := time.Now().Unix()
	remotePairingMu.Lock()
	defer remotePairingMu.Unlock()
	if a.st != nil {
		_ = a.st.SweepRemotePairings(now)
		sp, err := a.st.GetRemotePairing(token)
		if err != nil || sp.ExpiresAt <= now {
			writeErr(w, 410, "配对二维码已过期，请在电脑端重新生成")
			return nil, false
		}
		if sp.UserID != u.ID {
			writeErr(w, 403, "这个配对码不属于当前账号，请登录同一账号后再扫码")
			return nil, false
		}
		return remotePairingFromStore(sp), true
	}
	remotePairSweepLocked(now)
	p, ok := remotePairings[token]
	if !ok || p.ExpiresAt <= now {
		writeErr(w, 410, "配对二维码已过期，请在电脑端重新生成")
		return nil, false
	}
	if p.UserID != u.ID {
		writeErr(w, 403, "这个配对码不属于当前账号，请登录同一账号后再扫码")
		return nil, false
	}
	return p, true
}

func (p *remotePairing) toStore() store.RemotePairing {
	return store.RemotePairing{Token: p.Token, Code: p.Code, UserID: p.UserID, Workspace: p.Workspace, DeviceName: p.DeviceName, Status: p.Status, CreatedAt: p.CreatedAt, ExpiresAt: p.ExpiresAt}
}

func remotePairingFromStore(p store.RemotePairing) *remotePairing {
	return &remotePairing{Token: p.Token, Code: p.Code, UserID: p.UserID, Workspace: p.Workspace, DeviceName: p.DeviceName, Status: p.Status, CreatedAt: p.CreatedAt, ExpiresAt: p.ExpiresAt}
}

// remotePairSaveLocked 持久化状态变化；内存模式不需要写入，调用方持有 remotePairingMu。
func (a *API) remotePairSaveLocked(p *remotePairing) error {
	if a.st == nil {
		return nil
	}
	return a.st.UpdateRemotePairing(p.toStore())
}

func (a *API) remotePairDeleteLocked(token string) error {
	if a.st != nil {
		return a.st.DeleteRemotePairing(token)
	}
	delete(remotePairings, token)
	return nil
}

// handleGetRemotePairing 手机端/电脑端轮询配对状态。
func (a *API) handleGetRemotePairing(w http.ResponseWriter, r *http.Request, u store.User) {
	p, ok := a.remotePairGet(w, r, u)
	if !ok {
		return
	}
	remotePairingMu.Lock()
	view := remotePairView(p)
	remotePairingMu.Unlock()
	writeJSON(w, 200, map[string]any{"pairing": view})
}

// handleRequestRemotePairing 手机端选择电脑后发起绑定请求，等待电脑端审批。
func (a *API) handleRequestRemotePairing(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		DeviceName string `json:"device_name"`
	}
	if r.ContentLength != 0 {
		if err := readJSONChecked(w, r, &in, 8<<10); err != nil {
			writeErr(w, 400, "请求格式错误")
			return
		}
	}
	p, ok := a.remotePairGet(w, r, u)
	if !ok {
		return
	}
	name := strings.TrimSpace(in.DeviceName)
	if name == "" {
		name = "移动设备"
	}
	if len([]rune(name)) > 60 {
		name = string([]rune(name)[:60])
	}
	remotePairingMu.Lock()
	if p.Status == "approved" {
		view := remotePairView(p)
		remotePairingMu.Unlock()
		writeJSON(w, 200, map[string]any{"pairing": view})
		return
	}
	if p.Status == "rejected" {
		remotePairingMu.Unlock()
		writeErr(w, 409, "电脑端已拒绝本次连接，请重新扫码")
		return
	}
	p.DeviceName = name
	p.Status = "requested"
	err := a.remotePairSaveLocked(p)
	view := remotePairView(p)
	remotePairingMu.Unlock()
	if err != nil {
		writeErr(w, 500, "保存配对状态失败")
		return
	}
	writeJSON(w, 200, map[string]any{"pairing": view})
}

// handleApproveRemotePairing 电脑端确认允许手机远控。
func (a *API) handleApproveRemotePairing(w http.ResponseWriter, r *http.Request, u store.User) {
	p, ok := a.remotePairGet(w, r, u)
	if !ok {
		return
	}
	remotePairingMu.Lock()
	if p.Status != "requested" && p.Status != "approved" {
		remotePairingMu.Unlock()
		writeErr(w, 409, "还没有来自手机的连接请求")
		return
	}
	p.Status = "approved"
	err := a.remotePairSaveLocked(p)
	view := remotePairView(p)
	remotePairingMu.Unlock()
	if err != nil {
		writeErr(w, 500, "保存配对状态失败")
		return
	}
	writeJSON(w, 200, map[string]any{"pairing": view})
}

func (a *API) handleRejectRemotePairing(w http.ResponseWriter, r *http.Request, u store.User) {
	p, ok := a.remotePairGet(w, r, u)
	if !ok {
		return
	}
	remotePairingMu.Lock()
	var err error
	if p.Status != "approved" {
		p.Status = "rejected"
		err = a.remotePairSaveLocked(p)
	} else {
		// 已连接后断开：直接作废该配对，手机端轮询会收到过期/失效并回到选择电脑。
		err = a.remotePairDeleteLocked(p.Token)
	}
	view := remotePairView(p)
	remotePairingMu.Unlock()
	if err != nil {
		writeErr(w, 500, "保存配对状态失败")
		return
	}
	writeJSON(w, 200, map[string]any{"pairing": view})
}
