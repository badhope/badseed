package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"badseed.local/internal/remote"
	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

const (
	remotePTYRingMax        = 256 << 10
	remotePTYLogMax         = 8 << 20
	remotePTYMaxPerProject  = 6
	remotePTYOutputMaxWrite = 64 << 10
)

type remotePTYChunk struct {
	seq  int64
	data []byte
}

type remotePTYEvent struct {
	kind     string // output | status
	chunk    remotePTYChunk
	exitCode int
	running  bool
}

type remotePTYSession struct {
	id         string
	userID     int64
	projectID  string
	connID     string
	command    string
	root       string
	cols, rows int
	startedAt  int64
	client     *remote.Client
	pty        *remote.PTYSession
	logFile    *os.File
	logPath    string
	onFinish   func(id string, exitCode int)

	mu           sync.Mutex
	seq          int64
	ring         []remotePTYChunk
	ringBytes    int
	subs         map[chan remotePTYEvent]struct{}
	running      bool
	exitCode     int
	lastActivity time.Time
	finishedAt   time.Time
	closeOnce    sync.Once
}

type remotePTYInfo struct {
	ID          string `json:"id"`
	Command     string `json:"command"`
	Running     bool   `json:"running"`
	Interactive bool   `json:"interactive"`
	PTY         bool   `json:"pty"`
	Cols        int    `json:"cols"`
	Rows        int    `json:"rows"`
	StartedAt   int64  `json:"started_at"`
	ExitCode    int    `json:"exit_code,omitempty"`
}

func (s *remotePTYSession) info() remotePTYInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return remotePTYInfo{
		ID: s.id, Command: s.command, Running: s.running, Interactive: true, PTY: true,
		Cols: s.cols, Rows: s.rows, StartedAt: s.startedAt, ExitCode: s.exitCode,
	}
}

func (s *remotePTYSession) publish(data []byte) {
	if len(data) == 0 {
		return
	}
	cp := append([]byte(nil), data...)
	s.mu.Lock()
	s.seq++
	ch := remotePTYChunk{seq: s.seq, data: cp}
	s.ring = append(s.ring, ch)
	s.ringBytes += len(cp)
	for s.ringBytes > remotePTYRingMax && len(s.ring) > 1 {
		s.ringBytes -= len(s.ring[0].data)
		s.ring = s.ring[1:]
	}
	s.lastActivity = time.Now()
	for sub := range s.subs {
		select {
		case sub <- remotePTYEvent{kind: "output", chunk: ch}:
		default:
			// 订阅者处理过慢时丢弃实时事件；它仍可从回放环用 since 重连补齐。
		}
	}
	s.mu.Unlock()
	// 日志按顺序写（只由读取协程调用 publish，此处无需额外锁）。
	if s.logFile != nil {
		if st, err := s.logFile.Stat(); err == nil && st.Size()+int64(len(cp)) <= remotePTYLogMax {
			_, _ = s.logFile.Write(cp)
		}
	}
}

func (s *remotePTYSession) finish(exitCode int) {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return
	}
	s.running = false
	s.exitCode = exitCode
	s.finishedAt = time.Now()
	for sub := range s.subs {
		select {
		case sub <- remotePTYEvent{kind: "status", exitCode: exitCode, running: false}:
		default:
		}
	}
	s.mu.Unlock()
	s.closeOnce.Do(func() {
		if s.logFile != nil {
			_ = s.logFile.Close()
		}
		if s.onFinish != nil {
			s.onFinish(s.id, exitCode)
		}
	})
}

func (s *remotePTYSession) stop() {
	_ = s.pty.Close()
	// Close 后读取协程结束并调用 finish；若读取协程未及时调度，这里不重复关闭。
}

type remotePTYManager struct {
	mu       sync.Mutex
	seq      int64
	sessions map[string]*remotePTYSession
}

func newRemotePTYManager() *remotePTYManager {
	return &remotePTYManager{sessions: map[string]*remotePTYSession{}}
}

func (m *remotePTYManager) pruneLocked(now time.Time) {
	for id, s := range m.sessions {
		s.mu.Lock()
		running, finished := s.running, s.finishedAt
		s.mu.Unlock()
		if !running && !finished.IsZero() && now.Sub(finished) > 15*time.Minute {
			delete(m.sessions, id)
		}
	}
	// 防止长期运行时已完成会话无限积累
	if len(m.sessions) > 80 {
		var finished []*remotePTYSession
		for _, s := range m.sessions {
			s.mu.Lock()
			r := s.running
			s.mu.Unlock()
			if !r {
				finished = append(finished, s)
			}
		}
		for len(m.sessions) > 60 && len(finished) > 0 {
			delete(m.sessions, finished[0].id)
			finished = finished[1:]
		}
	}
}

func (m *remotePTYManager) start(userID int64, projectID, connID string, client *remote.Client, root, command string, cols, rows int, logDir string, onFinish func(id string, exitCode int)) (*remotePTYSession, error) {
	now := time.Now()
	m.mu.Lock()
	m.pruneLocked(now)
	active := 0
	for _, s := range m.sessions {
		if s.userID == userID && s.projectID == projectID {
			s.mu.Lock()
			if s.running {
				active++
			}
			s.mu.Unlock()
		}
	}
	if active >= remotePTYMaxPerProject {
		m.mu.Unlock()
		return nil, fmt.Errorf("该项目运行中的远程终端已达上限（%d 个），请先关闭不用的终端", remotePTYMaxPerProject)
	}
	m.seq++
	id := fmt.Sprintf("rt%d", m.seq)
	m.mu.Unlock()

	pty, err := client.StartPTY(root, command, cols, rows)
	if err != nil {
		return nil, err
	}
	cols, rows = remoteClampPTY(cols, rows)
	var logFile *os.File
	logPath := ""
	if logDir != "" {
		_ = os.MkdirAll(logDir, 0o755)
		logPath = filepath.Join(logDir, id+".log")
		logFile, _ = os.Create(logPath)
	}
	s := &remotePTYSession{
		id: id, userID: userID, projectID: projectID, connID: connID,
		command: command, root: root, cols: cols, rows: rows, startedAt: now.Unix(),
		client: client, pty: pty, logFile: logFile, logPath: logPath, onFinish: onFinish,
		subs: map[chan remotePTYEvent]struct{}{}, running: true, lastActivity: now,
	}
	m.mu.Lock()
	m.sessions[id] = s
	m.mu.Unlock()

	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, er := pty.Read(buf)
			if n > 0 {
				s.publish(buf[:n])
			}
			if er != nil {
				break
			}
		}
		waitErr := pty.Wait()
		s.finish(pty.ExitCode(waitErr))
		_ = pty.Close()
	}()
	return s, nil
}

func remoteClampPTY(cols, rows int) (int, int) {
	if cols <= 0 {
		cols = 100
	}
	if rows <= 0 {
		rows = 30
	}
	if cols < 20 {
		cols = 20
	}
	if cols > 300 {
		cols = 300
	}
	if rows < 5 {
		rows = 5
	}
	if rows > 120 {
		rows = 120
	}
	return cols, rows
}

func (m *remotePTYManager) get(userID int64, projectID, id string) *remotePTYSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil || s.userID != userID || s.projectID != projectID {
		return nil
	}
	return s
}

func (m *remotePTYManager) list(userID int64, projectID string) []remotePTYInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []remotePTYInfo{}
	for _, s := range m.sessions {
		if s.userID == userID && s.projectID == projectID {
			out = append(out, s.info())
		}
	}
	return out
}

func (m *remotePTYManager) removeProject(userID int64, projectID string) {
	m.mu.Lock()
	var list []*remotePTYSession
	for id, s := range m.sessions {
		if s.userID == userID && s.projectID == projectID {
			list = append(list, s)
			delete(m.sessions, id)
		}
	}
	m.mu.Unlock()
	for _, s := range list {
		s.stop()
	}
}

func (a *API) remotePTYManager() *remotePTYManager {
	a.remotePTYOnce.Do(func() {
		a.remotePTYHub = newRemotePTYManager()
	})
	return a.remotePTYHub
}

func (a *API) handleProjectRemotePTYStart(w http.ResponseWriter, r *http.Request, u store.User) {
	if !limiter.allow("remote-pty:"+fmt.Sprint(u.ID), 40, time.Minute) {
		rateLimited(w, "远程终端启动太频繁，请稍后再试")
		return
	}
	p, _, client, ok := a.loadRemoteProject(w, r, u)
	if !ok {
		return
	}
	var in struct {
		Command string `json:"command"`
		Cols    int    `json:"cols"`
		Rows    int    `json:"rows"`
	}
	_ = readJSONChecked(w, r, &in, 8<<10)
	if strings.ContainsAny(in.Command, "\x00\r\n") || len(in.Command) > 4000 {
		_ = client.Close()
		writeErr(w, 400, "终端启动命令不合法")
		return
	}
	localRoot := projectDirRoot(workspace.Root(a.cfg.DataDir, u.ID), p.Dir)
	logDir := filepath.Join(localRoot, ".badseed", "remote-pty")
	sess, err := a.remotePTYManager().start(u.ID, p.ID, p.RemoteConnectionID, client, p.RemoteRoot, strings.TrimSpace(in.Command), in.Cols, in.Rows, logDir,
		func(id string, exitCode int) {
			a.audit(u, "remote.terminal_end", p.ID, fmt.Sprintf("session=%s exit=%d", id, exitCode))
		})
	if err != nil {
		_ = client.Close()
		writeErr(w, 400, "启动远程终端失败："+err.Error())
		return
	}
	a.audit(u, "remote.terminal_start", p.ID, fmt.Sprintf("session=%s cols=%d rows=%d", sess.id, sess.cols, sess.rows))
	writeJSON(w, 200, map[string]any{"terminal": sess.info()})
}

func (a *API) handleProjectRemotePTYList(w http.ResponseWriter, r *http.Request, u store.User) {
	p, err := a.st.GetProject(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "项目不存在")
		return
	}
	writeJSON(w, 200, map[string]any{"terminals": a.remotePTYManager().list(u.ID, p.ID)})
}

func (a *API) handleProjectRemotePTYWrite(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		ID   string `json:"id"`
		Data string `json:"data"`
	}
	if err := readJSONChecked(w, r, &in, 128<<10); err != nil {
		writeErr(w, 400, "请求格式错误或输入过大")
		return
	}
	if len(in.Data) > remotePTYOutputMaxWrite {
		writeErr(w, 413, "单次终端输入过大")
		return
	}
	s := a.remotePTYManager().get(u.ID, r.PathValue("id"), in.ID)
	if s == nil {
		writeErr(w, 404, "远程终端会话不存在或已过期")
		return
	}
	s.mu.Lock()
	running := s.running
	s.mu.Unlock()
	if !running {
		writeErr(w, 409, "远程终端已结束")
		return
	}
	if _, err := s.pty.Write([]byte(in.Data)); err != nil {
		writeErr(w, 502, "发送到远程终端失败："+err.Error())
		return
	}
	s.mu.Lock()
	s.lastActivity = time.Now()
	s.mu.Unlock()
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) handleProjectRemotePTYResize(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		ID   string `json:"id"`
		Cols int    `json:"cols"`
		Rows int    `json:"rows"`
	}
	if err := readJSONChecked(w, r, &in, 4<<10); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	cols, rows := remoteClampPTY(in.Cols, in.Rows)
	s := a.remotePTYManager().get(u.ID, r.PathValue("id"), in.ID)
	if s == nil {
		writeErr(w, 404, "远程终端会话不存在或已过期")
		return
	}
	if err := s.pty.Resize(cols, rows); err != nil {
		writeErr(w, 502, "调整远程终端窗口失败")
		return
	}
	s.mu.Lock()
	s.cols, s.rows = cols, rows
	s.mu.Unlock()
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) handleProjectRemotePTYStop(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		ID string `json:"id"`
	}
	if err := readJSONChecked(w, r, &in, 4<<10); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	s := a.remotePTYManager().get(u.ID, r.PathValue("id"), in.ID)
	if s == nil {
		writeErr(w, 404, "远程终端会话不存在或已过期")
		return
	}
	s.stop()
	a.audit(u, "remote.terminal_stop", r.PathValue("id"), "session="+in.ID)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func writeRemoteSSE(w http.ResponseWriter, flusher http.Flusher, event string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

func (a *API) handleProjectRemotePTYStream(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.URL.Query().Get("id")
	s := a.remotePTYManager().get(u.ID, r.PathValue("id"), id)
	if s == nil {
		writeErr(w, 404, "远程终端会话不存在或已过期")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, 500, "当前连接不支持流式输出")
		return
	}
	since := int64(-1)
	if raw := strings.TrimSpace(r.URL.Query().Get("since")); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n >= 0 {
			since = n
		}
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("X-Badseed-SSE-Schema", "badseed.remote-pty.v1")
	w.WriteHeader(200)
	flusher.Flush()

	sub := make(chan remotePTYEvent, 128)
	s.mu.Lock()
	if len(s.ring) > 0 {
		oldest := s.ring[0].seq
		if since >= 0 && since < oldest-1 {
			s.mu.Unlock()
			_ = writeRemoteSSE(w, flusher, "reset", map[string]any{})
			s.mu.Lock()
		}
	} else if since > 0 {
		// 没有任何回放数据却带着更大的 since（例如进程重启），让客户端清屏重来。
		s.mu.Unlock()
		_ = writeRemoteSSE(w, flusher, "reset", map[string]any{})
		s.mu.Lock()
	}
	replay := make([]remotePTYChunk, 0, len(s.ring))
	for _, c := range s.ring {
		if c.seq > since {
			replay = append(replay, c)
		}
	}
	running := s.running
	exitCode := s.exitCode
	if running {
		s.subs[sub] = struct{}{}
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.subs, sub)
		s.mu.Unlock()
	}()

	for _, c := range replay {
		if err := writeRemoteSSE(w, flusher, "output", map[string]any{"seq": c.seq, "data": base64.StdEncoding.EncodeToString(c.data)}); err != nil {
			return
		}
	}
	if !running {
		_ = writeRemoteSSE(w, flusher, "status", map[string]any{"exit_code": exitCode, "running": false})
		return
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case ev := <-sub:
			switch ev.kind {
			case "output":
				if err := writeRemoteSSE(w, flusher, "output", map[string]any{"seq": ev.chunk.seq, "data": base64.StdEncoding.EncodeToString(ev.chunk.data)}); err != nil {
					return
				}
			case "status":
				_ = writeRemoteSSE(w, flusher, "status", map[string]any{"exit_code": ev.exitCode, "running": ev.running})
				return
			}
		}
	}
}
