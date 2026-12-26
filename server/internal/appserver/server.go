// Package appserver 提供可选的本地 JSON-RPC 2.0（stdio）app-server 适配层。
// 它不复制业务逻辑：会话、任务、审批、SSE 事件流都通过现有官方 Go SDK/HTTP API 完成，
// 方便 IDE、桌面壳或脚本以 JSON-RPC 接入 Badseed。
package appserver

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"

	"badseed.local/internal/version"
	sdk "badseed.local/sdk/badseed"
)

const ProtocolVersion = "badseed.app-server.v1"

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type server struct {
	ctx     context.Context
	cancel  context.CancelFunc
	client  *sdk.Client
	out     *json.Encoder
	writeMu sync.Mutex
	subMu   sync.Mutex
	subs    map[string]context.CancelFunc
	subSeq  atomic.Int64
}

// Serve 在 in 上逐行读取 JSON-RPC 请求，在 out 上写出响应与 task.update 等通知，直到 EOF、shutdown 或 ctx 结束。
func Serve(ctx context.Context, in io.Reader, out io.Writer, client *sdk.Client) error {
	if client == nil {
		return errors.New("appserver: 需要 Badseed SDK 客户端")
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	s := &server{ctx: runCtx, cancel: cancel, client: client, out: json.NewEncoder(out), subs: map[string]context.CancelFunc{}}
	defer s.cancelSubs()
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64<<10), 2<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			s.write(rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32700, Message: "JSON 解析失败：" + err.Error()}})
			continue
		}
		if req.JSONRPC != "" && req.JSONRPC != "2.0" {
			s.write(rpcResponse{JSONRPC: "2.0", ID: idOrNull(req.ID), Error: &rpcError{Code: -32600, Message: "仅支持 JSON-RPC 2.0"}})
			continue
		}
		result, rerr, stop := s.handle(req)
		if !isNotification(req.ID) {
			resp := rpcResponse{JSONRPC: "2.0", ID: idOrNull(req.ID)}
			if rerr != nil {
				resp.Error = rerr
			} else {
				resp.Result = result
			}
			s.write(resp)
		}
		if stop {
			break
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return nil
}

func isNotification(id json.RawMessage) bool {
	s := strings.TrimSpace(string(id))
	return s == "" || s == "null"
}

func idOrNull(id json.RawMessage) json.RawMessage {
	if isNotification(id) {
		return json.RawMessage("null")
	}
	return id
}

func (s *server) write(v any) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = s.out.Encode(v)
}

func (s *server) notify(method string, params any) {
	s.write(rpcNotification{JSONRPC: "2.0", Method: method, Params: params})
}

func (s *server) cancelSubs() {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	for id, cancel := range s.subs {
		cancel()
		delete(s.subs, id)
	}
}

func (s *server) handle(req rpcRequest) (any, *rpcError, bool) {
	switch req.Method {
	case "initialize":
		return map[string]any{
			"protocolVersion": ProtocolVersion,
			"server":          map[string]any{"name": "badseed-app-server", "version": version.Version},
			"capabilities": map[string]any{
				"sessions": true, "tasks": true, "streaming": true, "approvals": true,
				"task_resume": true,
			},
			"methods": []string{"initialize", "ping", "session.list", "session.create", "task.create", "task.get", "task.cancel", "task.approve", "task.resume", "task.subscribe", "task.unsubscribe", "shutdown"},
		}, nil, false
	case "ping":
		return map[string]any{"pong": true, "protocol_version": ProtocolVersion}, nil, false
	case "shutdown":
		s.cancelSubs()
		return map[string]any{"ok": true}, nil, true
	case "session.list":
		list, err := s.client.ListSessions(s.ctx)
		if err != nil {
			return nil, mapErr(err), false
		}
		return map[string]any{"sessions": list}, nil, false
	case "session.create":
		var out struct {
			Session any `json:"session"`
		}
		if err := s.client.Do(s.ctx, "POST", "/api/sessions", map[string]any{}, &out); err != nil {
			return nil, mapErr(err), false
		}
		return map[string]any{"session": out.Session}, nil, false
	case "task.create":
		var p struct {
			SessionID      string `json:"session_id"`
			Message        string `json:"message"`
			Model          string `json:"model"`
			PermissionMode string `json:"permission_mode"`
			CallbackURL    string `json:"callback_url"`
		}
		if err := decodeParams(req.Params, &p); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}, false
		}
		if strings.TrimSpace(p.Message) == "" {
			return nil, &rpcError{Code: -32602, Message: "message 不能为空"}, false
		}
		res, err := s.client.CreateTask(s.ctx, sdk.CreateTaskInput{SessionID: p.SessionID, Message: p.Message, Model: p.Model, PermissionMode: p.PermissionMode, CallbackURL: p.CallbackURL})
		if err != nil {
			return nil, mapErr(err), false
		}
		return res, nil, false
	case "task.get":
		var p struct {
			TaskID string `json:"task_id"`
			ID     string `json:"id"`
		}
		if err := decodeParams(req.Params, &p); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}, false
		}
		id := firstNonEmpty(p.TaskID, p.ID)
		if id == "" {
			return nil, &rpcError{Code: -32602, Message: "缺少 task_id"}, false
		}
		t, err := s.client.GetTask(s.ctx, id)
		if err != nil {
			return nil, mapErr(err), false
		}
		return map[string]any{"task": t}, nil, false
	case "task.cancel":
		var p struct {
			TaskID string `json:"task_id"`
			ID     string `json:"id"`
		}
		if err := decodeParams(req.Params, &p); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}, false
		}
		id := firstNonEmpty(p.TaskID, p.ID)
		if id == "" {
			return nil, &rpcError{Code: -32602, Message: "缺少 task_id"}, false
		}
		if err := s.client.CancelTask(s.ctx, id); err != nil {
			return nil, mapErr(err), false
		}
		return map[string]any{"ok": true, "task_id": id}, nil, false
	case "task.approve":
		var p struct {
			TaskID   string `json:"task_id"`
			EventID  int64  `json:"event_id"`
			Allow    *bool  `json:"allow"`
			Decision string `json:"decision"`
		}
		if err := decodeParams(req.Params, &p); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}, false
		}
		if strings.TrimSpace(p.TaskID) == "" || p.EventID <= 0 {
			return nil, &rpcError{Code: -32602, Message: "需要 task_id 与有效的 event_id"}, false
		}
		allow := true
		if p.Allow != nil {
			allow = *p.Allow
		} else if strings.EqualFold(strings.TrimSpace(p.Decision), "deny") {
			allow = false
		}
		if err := s.client.Approve(s.ctx, p.TaskID, p.EventID, allow); err != nil {
			return nil, mapErr(err), false
		}
		return map[string]any{"ok": true, "task_id": p.TaskID, "event_id": p.EventID, "allow": allow}, nil, false
	case "task.resume":
		var p struct {
			TaskID string `json:"task_id"`
		}
		if err := decodeParams(req.Params, &p); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}, false
		}
		if strings.TrimSpace(p.TaskID) == "" {
			return nil, &rpcError{Code: -32602, Message: "缺少 task_id"}, false
		}
		t, err := s.client.GetTask(s.ctx, p.TaskID)
		if err != nil {
			return nil, mapErr(err), false
		}
		if strings.TrimSpace(t.ResumePrompt) == "" {
			return nil, &rpcError{Code: -32009, Message: "任务当前状态没有可续做的中断进度（仅失败或已取消任务支持续做）"}, false
		}
		res, err := s.client.CreateTask(s.ctx, sdk.CreateTaskInput{SessionID: t.SessionID, Message: t.ResumePrompt, Model: t.Model, PermissionMode: t.PermissionMode})
		if err != nil {
			return nil, mapErr(err), false
		}
		return res, nil, false
	case "task.subscribe":
		var p struct {
			TaskID string `json:"task_id"`
			ID     string `json:"id"`
		}
		if err := decodeParams(req.Params, &p); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}, false
		}
		id := firstNonEmpty(p.TaskID, p.ID)
		if id == "" {
			return nil, &rpcError{Code: -32602, Message: "缺少 task_id"}, false
		}
		subID := fmt.Sprintf("sub-%d", s.subSeq.Add(1))
		subCtx, cancel := context.WithCancel(s.ctx)
		s.subMu.Lock()
		s.subs[subID] = cancel
		s.subMu.Unlock()
		go s.runSubscription(subCtx, subID, id)
		return map[string]any{"subscription_id": subID, "task_id": id, "protocol_version": ProtocolVersion}, nil, false
	case "task.unsubscribe":
		var p struct {
			SubscriptionID string `json:"subscription_id"`
		}
		if err := decodeParams(req.Params, &p); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}, false
		}
		s.subMu.Lock()
		cancel, ok := s.subs[p.SubscriptionID]
		if ok {
			delete(s.subs, p.SubscriptionID)
		}
		s.subMu.Unlock()
		if !ok {
			return map[string]any{"ok": true, "cancelled": false}, nil, false
		}
		cancel()
		return map[string]any{"ok": true, "cancelled": true}, nil, false
	default:
		return nil, &rpcError{Code: -32601, Message: "未知方法：" + req.Method}, false
	}
}

func (s *server) runSubscription(ctx context.Context, subID, taskID string) {
	defer func() {
		s.subMu.Lock()
		delete(s.subs, subID)
		s.subMu.Unlock()
	}()
	last := ""
	final, err := s.client.StreamTask(ctx, taskID, func(t sdk.Task) {
		raw, _ := json.Marshal(t)
		if string(raw) == last {
			return
		}
		last = string(raw)
		s.notify("task.update", map[string]any{"subscription_id": subID, "task_id": taskID, "task": t})
	})
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		s.notify("task.error", map[string]any{"subscription_id": subID, "task_id": taskID, "error": err.Error()})
		return
	}
	s.notify("task.finished", map[string]any{"subscription_id": subID, "task_id": taskID, "status": final.Status})
}

func decodeParams(raw json.RawMessage, out any) error {
	if len(strings.TrimSpace(string(raw))) == 0 || string(raw) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("params 格式错误：%v", err)
	}
	return nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func mapErr(err error) *rpcError {
	var ae *sdk.APIError
	if errors.As(err, &ae) {
		code := -32000
		switch ae.Status {
		case 400, 422:
			code = -32602
		case 401, 403:
			code = -32001
		case 404:
			code = -32004
		case 409:
			code = -32009
		case 429:
			code = -32029
		}
		return &rpcError{Code: code, Message: ae.Msg, Data: map[string]any{"status": ae.Status}}
	}
	return &rpcError{Code: -32603, Message: err.Error()}
}
