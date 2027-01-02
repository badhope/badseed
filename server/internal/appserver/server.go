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

	"go.lsp.dev/jsonrpc2"

	"badseed.local/internal/version"
	sdk "badseed.local/sdk/badseed"
)

const ProtocolVersion = "badseed.app-server.v1"

type server struct {
	ctx     context.Context
	cancel  context.CancelFunc
	client  *sdk.Client
	out     io.Writer
	writeMu sync.Mutex
	subMu   sync.Mutex
	subs    map[string]context.CancelFunc
	subSeq  atomic.Int64
}

// Serve 在 in 上逐行读取 JSON-RPC 请求，在 out 上写出响应与 task.update 等通知，直到 EOF、shutdown 或 ctx 结束。
// JSON-RPC 2.0 报文模型、校验与编解码使用 go.lsp.dev/jsonrpc2；传输层保留逐行扫描，
// 以便畸形 JSON 返回 -32700 后继续处理后续行，而不是直接断开连接。
func Serve(ctx context.Context, in io.Reader, out io.Writer, client *sdk.Client) error {
	if client == nil {
		return errors.New("appserver: 需要 Badseed SDK 客户端")
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	s := &server{ctx: runCtx, cancel: cancel, client: client, out: out, subs: map[string]context.CancelFunc{}}
	defer s.cancelSubs()
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64<<10), 2<<20)
loop:
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		msg, derr := jsonrpc2.DecodeMessage([]byte(line))
		if derr != nil {
			code := jsonrpc2.InvalidRequest
			message := "无效的 JSON-RPC 2.0 请求"
			if errors.Is(derr, jsonrpc2.ErrParse) {
				code = jsonrpc2.ParseError
				message = "JSON 解析失败"
				var raw any
				if jerr := json.Unmarshal([]byte(line), &raw); jerr != nil {
					message += "：" + jerr.Error()
				}
			}
			s.writeMessage(jsonrpc2.NewResponse(decodeErrorID(line, code), nil, jsonrpc2.NewError(code, message)))
			continue
		}
		switch m := msg.(type) {
		case *jsonrpc2.Call:
			result, rerr, stop := s.handle(m.Method(), json.RawMessage(m.Params()))
			s.writeResult(m.ID(), result, rerr)
			if stop {
				break loop
			}
		case *jsonrpc2.Notification:
			_, _, stop := s.handle(m.Method(), json.RawMessage(m.Params()))
			if stop {
				break loop
			}
		default:
			s.writeMessage(jsonrpc2.NewResponse(jsonrpc2.ID{}, nil, jsonrpc2.NewError(jsonrpc2.InvalidRequest, "仅接受 JSON-RPC 2.0 请求")))
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return nil
}

func decodeErrorID(line string, code jsonrpc2.Code) jsonrpc2.ID {
	if code != jsonrpc2.InvalidRequest {
		return jsonrpc2.ID{}
	}
	var env struct {
		ID json.RawMessage `json:"id"`
	}
	if json.Unmarshal([]byte(line), &env) != nil || len(strings.TrimSpace(string(env.ID))) == 0 {
		return jsonrpc2.ID{}
	}
	if strings.HasPrefix(strings.TrimSpace(string(env.ID)), `"`) {
		var id string
		if json.Unmarshal(env.ID, &id) == nil {
			return jsonrpc2.NewStringID(id)
		}
		return jsonrpc2.ID{}
	}
	var id int64
	if json.Unmarshal(env.ID, &id) == nil {
		return jsonrpc2.NewNumberID(id)
	}
	return jsonrpc2.ID{}
}

func (s *server) writeMessage(msg jsonrpc2.Message) {
	data, err := jsonrpc2.EncodeMessage(msg)
	if err != nil {
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, _ = s.out.Write(append(data, '\n'))
}

func (s *server) writeResult(id jsonrpc2.ID, result any, rerr *jsonrpc2.Error) {
	if rerr != nil {
		s.writeMessage(jsonrpc2.NewResponse(id, nil, rerr))
		return
	}
	raw, err := json.Marshal(result)
	if err != nil {
		s.writeMessage(jsonrpc2.NewResponse(id, nil, jsonrpc2.NewError(jsonrpc2.InternalError, "结果序列化失败："+err.Error())))
		return
	}
	s.writeMessage(jsonrpc2.NewResponse(id, jsonrpc2.RawMessage(raw), nil))
}

func (s *server) notify(method string, params any) {
	raw, err := json.Marshal(params)
	if err != nil {
		return
	}
	s.writeMessage(jsonrpc2.NewNotification(method, jsonrpc2.RawMessage(raw)))
}

func (s *server) cancelSubs() {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	for id, cancel := range s.subs {
		cancel()
		delete(s.subs, id)
	}
}

func (s *server) handle(method string, params json.RawMessage) (any, *jsonrpc2.Error, bool) {
	switch method {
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
		if err := decodeParams(params, &p); err != nil {
			return nil, jsonrpc2.NewError(jsonrpc2.InvalidParams, err.Error()), false
		}
		if strings.TrimSpace(p.Message) == "" {
			return nil, jsonrpc2.NewError(jsonrpc2.InvalidParams, "message 不能为空"), false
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
		if err := decodeParams(params, &p); err != nil {
			return nil, jsonrpc2.NewError(jsonrpc2.InvalidParams, err.Error()), false
		}
		id := firstNonEmpty(p.TaskID, p.ID)
		if id == "" {
			return nil, jsonrpc2.NewError(jsonrpc2.InvalidParams, "缺少 task_id"), false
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
		if err := decodeParams(params, &p); err != nil {
			return nil, jsonrpc2.NewError(jsonrpc2.InvalidParams, err.Error()), false
		}
		id := firstNonEmpty(p.TaskID, p.ID)
		if id == "" {
			return nil, jsonrpc2.NewError(jsonrpc2.InvalidParams, "缺少 task_id"), false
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
		if err := decodeParams(params, &p); err != nil {
			return nil, jsonrpc2.NewError(jsonrpc2.InvalidParams, err.Error()), false
		}
		if strings.TrimSpace(p.TaskID) == "" || p.EventID <= 0 {
			return nil, jsonrpc2.NewError(jsonrpc2.InvalidParams, "需要 task_id 与有效的 event_id"), false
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
		if err := decodeParams(params, &p); err != nil {
			return nil, jsonrpc2.NewError(jsonrpc2.InvalidParams, err.Error()), false
		}
		if strings.TrimSpace(p.TaskID) == "" {
			return nil, jsonrpc2.NewError(jsonrpc2.InvalidParams, "缺少 task_id"), false
		}
		t, err := s.client.GetTask(s.ctx, p.TaskID)
		if err != nil {
			return nil, mapErr(err), false
		}
		if strings.TrimSpace(t.ResumePrompt) == "" {
			return nil, jsonrpc2.NewError(jsonrpc2.Code(-32009), "任务当前状态没有可续做的中断进度（仅失败或已取消任务支持续做）"), false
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
		if err := decodeParams(params, &p); err != nil {
			return nil, jsonrpc2.NewError(jsonrpc2.InvalidParams, err.Error()), false
		}
		id := firstNonEmpty(p.TaskID, p.ID)
		if id == "" {
			return nil, jsonrpc2.NewError(jsonrpc2.InvalidParams, "缺少 task_id"), false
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
		if err := decodeParams(params, &p); err != nil {
			return nil, jsonrpc2.NewError(jsonrpc2.InvalidParams, err.Error()), false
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
		return nil, jsonrpc2.NewError(jsonrpc2.MethodNotFound, "未知方法："+method), false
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

func mapErr(err error) *jsonrpc2.Error {
	var ae *sdk.APIError
	if errors.As(err, &ae) {
		code := jsonrpc2.Code(-32000)
		switch ae.Status {
		case 400, 422:
			code = jsonrpc2.InvalidParams
		case 401, 403:
			code = -32001
		case 404:
			code = -32004
		case 409:
			code = -32009
		case 429:
			code = -32029
		}
		out := jsonrpc2.NewError(code, ae.Msg)
		if raw, merr := json.Marshal(map[string]any{"status": ae.Status}); merr == nil {
			out.Data = jsonrpc2.RawMessage(raw)
		}
		return out
	}
	return jsonrpc2.NewError(jsonrpc2.InternalError, err.Error())
}
