// Package lsp 实现一个轻量 LSP（Language Server Protocol）客户端：
// Content-Length 帧格式与 JSON-RPC 2.0 交给 go.lsp.dev/jsonrpc2（gopls 同款协议生态），
// 与 gopls / typescript-language-server / pyright 等语言服务器通信，支持诊断、悬停、定义跳转、引用查找、补全与文档格式化。
package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.lsp.dev/jsonrpc2"

	"badseed.local/internal/workspace"
)

type Position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

type Diagnostic struct {
	Range    Range  `json:"range"`
	Severity int    `json:"severity"`
	Message  string `json:"message"`
	Source   string `json:"source,omitempty"`
}

type TextEdit struct {
	Range   Range  `json:"range"`
	NewText string `json:"newText"`
}

type Location struct {
	URI   string `json:"uri"`
	Range Range  `json:"range"`
}

type Client struct {
	cmd     *exec.Cmd
	rwc     io.ReadWriteCloser
	conn    jsonrpc2.Conn
	root    string
	stderr  *limitedBuf
	closed  atomic.Bool
	closeMu sync.Mutex

	diagMu  sync.Mutex
	diags   map[string][]Diagnostic
	diagCh  map[string]chan struct{}
	capFmt  bool
	capDiag bool
	capHov  bool
	capDef  bool
	capRef  bool
	capComp bool
	capWSym bool
	capDoc  bool
	capRen  bool
	capAct  bool

	applyEditMu sync.RWMutex
	applyEdit   func(params json.RawMessage) (bool, string)
}

// pipeRWC 把子进程分离的 stdin / stdout 管道合成 jsonrpc2 需要的单一读写流。
type pipeRWC struct {
	r         io.Reader
	w         io.WriteCloser
	stdout    io.Closer
	closeOnce sync.Once
	closeErr  error
}

func (p *pipeRWC) Read(b []byte) (int, error)  { return p.r.Read(b) }
func (p *pipeRWC) Write(b []byte) (int, error) { return p.w.Write(b) }
func (p *pipeRWC) Close() error {
	p.closeOnce.Do(func() {
		if p.w != nil {
			p.closeErr = p.w.Close()
		}
		if p.stdout != nil {
			_ = p.stdout.Close()
		}
	})
	return p.closeErr
}

type limitedBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (b *limitedBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.buf.Len() < b.max {
		remain := b.max - b.buf.Len()
		if len(p) > remain {
			b.buf.Write(p[:remain])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(b.buf.String())
}

// FileURI 把本地绝对路径转成 file:// URI。
func FileURI(abs string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}).String()
}

// URIPath 把 file:// URI 还原成本地路径。
func URIPath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return uri
	}
	p := u.Path
	if p == "" {
		p = u.Opaque
	}
	return filepath.FromSlash(p)
}

// Start 启动语言服务器并完成 initialize 握手。ctx 用于控制握手超时。
func Start(ctx context.Context, command string, args []string, root string) (*Client, error) {
	if strings.TrimSpace(command) == "" {
		return nil, errors.New("语言服务器命令为空")
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	cmd, _ := workspace.SandboxedCommand(context.Background(), absRoot, command, args, nil)
	cmd.Dir = absRoot
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	lb := &limitedBuf{max: 16 << 10}
	cmd.Stderr = lb
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动 %s 失败：%w", command, err)
	}
	c := &Client{
		cmd: cmd, rwc: &pipeRWC{r: stdout, w: stdin, stdout: stdout}, root: absRoot, stderr: lb,
		diags:  map[string][]Diagnostic{},
		diagCh: map[string]chan struct{}{},
	}
	c.conn = jsonrpc2.NewConn(jsonrpc2.NewHeaderStream(c.rwc))
	c.conn.Go(context.Background(), c.handleIncoming)
	rootURI := FileURI(absRoot)
	params := map[string]any{
		"processId": os.Getpid(),
		"rootPath":  absRoot,
		"rootUri":   rootURI,
		"workspaceFolders": []map[string]any{
			{"uri": rootURI, "name": filepath.Base(absRoot)},
		},
		"capabilities": map[string]any{
			"textDocument": map[string]any{
				"publishDiagnostics": map[string]any{},
				"synchronization":    map[string]any{"didSave": true},
				"hover":              map[string]any{"contentFormat": []string{"markdown", "plaintext"}},
				"definition":         map[string]any{},
				"references":         map[string]any{},
				"completion": map[string]any{
					"completionItem": map[string]any{"snippetSupport": false},
				},
				"formatting":     map[string]any{},
				"diagnostic":     map[string]any{},
				"documentSymbol": map[string]any{"hierarchicalDocumentSymbolSupport": true},
				"rename":         map[string]any{"prepareSupport": true},
				"codeAction": map[string]any{
					"codeActionLiteralSupport": map[string]any{
						"codeActionKind": map[string]any{"valueSet": []string{"quickfix", "refactor", "refactor.extract", "refactor.inline", "refactor.rewrite", "source", "source.organizeImports", "source.fixAll"}},
					},
					"isPreferredSupport": true,
					"dataSupport":        true,
					"resolveSupport":     map[string]any{"properties": []string{"edit"}},
				},
			},
			"workspace": map[string]any{
				"workspaceFolders": true,
				"symbol":           map[string]any{},
				"applyEdit":        true,
				"workspaceEdit":    map[string]any{"documentChanges": true},
				"configuration":    true,
			},
		},
	}
	res, err := c.Request(ctx, "initialize", params)
	if err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("语言服务器初始化失败：%w", err)
	}
	var initRes struct {
		Capabilities struct {
			HoverProvider      any `json:"hoverProvider"`
			DefinitionProvider any `json:"definitionProvider"`
			ReferencesProvider any `json:"referencesProvider"`
			CompletionProvider any `json:"completionProvider"`
			DocumentFormatting any `json:"documentFormattingProvider"`
			DiagnosticProvider any `json:"diagnosticProvider"`
			WorkspaceSymbol    any `json:"workspaceSymbolProvider"`
			DocumentSymbol     any `json:"documentSymbolProvider"`
			RenameProvider     any `json:"renameProvider"`
			CodeActionProvider any `json:"codeActionProvider"`
		} `json:"capabilities"`
	}
	_ = json.Unmarshal(res, &initRes)
	c.capHov = initRes.Capabilities.HoverProvider != nil
	c.capDef = initRes.Capabilities.DefinitionProvider != nil
	c.capRef = initRes.Capabilities.ReferencesProvider != nil
	c.capComp = initRes.Capabilities.CompletionProvider != nil
	c.capFmt = initRes.Capabilities.DocumentFormatting != nil
	c.capDiag = initRes.Capabilities.DiagnosticProvider != nil
	c.capWSym = initRes.Capabilities.WorkspaceSymbol != nil
	c.capDoc = initRes.Capabilities.DocumentSymbol != nil
	c.capRen = initRes.Capabilities.RenameProvider != nil
	c.capAct = initRes.Capabilities.CodeActionProvider != nil
	_ = c.Notify("initialized", map[string]any{})
	return c, nil
}

func (c *Client) Stderr() string { return c.stderr.String() }

// handleIncoming 处理语言服务器主动发来的通知与请求（诊断推送、配置拉取、能力注册等）。
func (c *Client) handleIncoming(_ context.Context, req *jsonrpc2.Request) (any, error) {
	switch req.Method() {
	case "textDocument/publishDiagnostics":
		var p struct {
			URI         string       `json:"uri"`
			Diagnostics []Diagnostic `json:"diagnostics"`
		}
		if json.Unmarshal(req.Params(), &p) == nil {
			c.diagMu.Lock()
			c.diags[p.URI] = p.Diagnostics
			if ch, ok := c.diagCh[p.URI]; ok {
				close(ch)
				delete(c.diagCh, p.URI)
			}
			c.diagMu.Unlock()
		}
		return nil, nil
	case "workspace/configuration":
		var p struct {
			Items []any `json:"items"`
		}
		_ = json.Unmarshal(req.Params(), &p)
		return make([]any, len(p.Items)), nil
	case "workspace/applyEdit":
		var p struct {
			Edit json.RawMessage `json:"edit"`
		}
		if json.Unmarshal(req.Params(), &p) != nil {
			return map[string]any{"applied": false, "failureReason": "applyEdit 参数格式不正确"}, nil
		}
		c.applyEditMu.RLock()
		h := c.applyEdit
		c.applyEditMu.RUnlock()
		if h == nil {
			return map[string]any{"applied": false, "failureReason": "当前客户端未启用自动应用编辑"}, nil
		}
		ok, reason := h(p.Edit)
		return map[string]any{"applied": ok, "failureReason": reason}, nil
	case "client/registerCapability", "client/unregisterCapability", "window/workDoneProgress/create":
		if req.IsCall() {
			return nil, nil
		}
		return nil, nil
	default:
		if req.IsCall() {
			return nil, jsonrpc2.NewError(jsonrpc2.MethodNotFound, "method not supported")
		}
		return nil, nil
	}
}

func (c *Client) Notify(method string, params any) error {
	return c.conn.Notify(context.Background(), method, params)
}

// Request 发送 JSON-RPC 请求并等待响应；超时/取消交给 jsonrpc2 的调用上下文处理。
func (c *Client) Request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	var result json.RawMessage
	if _, err := c.conn.Call(ctx, method, params, &result); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		select {
		case <-c.conn.Done():
			extra := c.stderr.String()
			if extra != "" {
				return nil, fmt.Errorf("语言服务器已退出：%s", extra)
			}
			return nil, errors.New("语言服务器已退出")
		default:
		}
		var rpcErr *jsonrpc2.Error
		if errors.As(err, &rpcErr) {
			return nil, fmt.Errorf("LSP 错误 %d：%s", rpcErr.Code, rpcErr.Message)
		}
		return nil, err
	}
	return result, nil
}

func (c *Client) Open(ctx context.Context, absPath, languageID, text string) error {
	return c.Notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{
			"uri": FileURI(absPath), "languageId": languageID, "version": 1, "text": text,
		},
	})
}

// WaitDiagnostics 等待服务端推送该文件的诊断；超时则返回当前已有结果。
func (c *Client) WaitDiagnostics(ctx context.Context, absPath string, wait time.Duration) []Diagnostic {
	out, _ := c.WaitDiagnosticsResult(ctx, absPath, wait)
	return out
}

// WaitDiagnosticsResult 与 WaitDiagnostics 相同，但同时返回服务端是否确实推送过该文件的诊断（包括推送空列表）。
// 已推送的结果会立即返回，不再空等整个等待窗口；第二个返回值可用于避免把超时误当成“没有诊断”。
func (c *Client) WaitDiagnosticsResult(ctx context.Context, absPath string, wait time.Duration) ([]Diagnostic, bool) {
	uri := FileURI(absPath)
	c.diagMu.Lock()
	if d, ok := c.diags[uri]; ok {
		out := append([]Diagnostic(nil), d...)
		c.diagMu.Unlock()
		return out, true
	}
	ch, exists := c.diagCh[uri]
	if !exists {
		ch = make(chan struct{})
		c.diagCh[uri] = ch
	}
	c.diagMu.Unlock()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ch:
	case <-timer.C:
	case <-ctx.Done():
	}
	c.diagMu.Lock()
	out, ok := c.diags[uri]
	out = append([]Diagnostic(nil), out...)
	c.diagMu.Unlock()
	return out, ok
}

// RequestDiagnostics 优先使用 pull diagnostics（textDocument/diagnostic），失败则返回空。
func (c *Client) RequestDiagnostics(ctx context.Context, absPath string) ([]Diagnostic, bool) {
	if !c.capDiag {
		return nil, false
	}
	res, err := c.Request(ctx, "textDocument/diagnostic", map[string]any{
		"textDocument": map[string]any{"uri": FileURI(absPath)},
	})
	if err != nil {
		return nil, false
	}
	var out struct {
		Kind  string       `json:"kind"`
		Items []Diagnostic `json:"items"`
	}
	if json.Unmarshal(res, &out) != nil {
		return nil, false
	}
	return out.Items, true
}

func (c *Client) Hover(ctx context.Context, absPath string, pos Position) (string, error) {
	if !c.capHov {
		return "", errors.New("该语言服务器不支持悬停信息")
	}
	res, err := c.Request(ctx, "textDocument/hover", map[string]any{
		"textDocument": map[string]any{"uri": FileURI(absPath)},
		"position":     pos,
	})
	if err != nil {
		return "", err
	}
	if len(res) == 0 || string(res) == "null" {
		return "这里没有悬停信息", nil
	}
	var h struct {
		Contents json.RawMessage `json:"contents"`
	}
	if json.Unmarshal(res, &h) != nil {
		return string(res), nil
	}
	return extractMarkup(h.Contents), nil
}

func extractMarkup(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var obj struct {
		Kind  string `json:"kind"`
		Value string `json:"value"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Value != "" {
		return obj.Value
	}
	var arr []json.RawMessage
	if json.Unmarshal(raw, &arr) == nil {
		parts := []string{}
		for _, it := range arr {
			if t := extractMarkup(it); t != "" {
				parts = append(parts, t)
			}
		}
		return strings.Join(parts, "\n")
	}
	return strings.TrimSpace(string(raw))
}

func (c *Client) Definition(ctx context.Context, absPath string, pos Position) ([]Location, error) {
	if !c.capDef {
		return nil, errors.New("该语言服务器不支持跳转定义")
	}
	return c.locations(ctx, "textDocument/definition", absPath, pos, nil)
}

func (c *Client) References(ctx context.Context, absPath string, pos Position) ([]Location, error) {
	if !c.capRef {
		return nil, errors.New("该语言服务器不支持查找引用")
	}
	return c.locations(ctx, "textDocument/references", absPath, pos, map[string]any{"context": map[string]any{"includeDeclaration": true}})
}

func (c *Client) locations(ctx context.Context, method, absPath string, pos Position, extra map[string]any) ([]Location, error) {
	params := map[string]any{
		"textDocument": map[string]any{"uri": FileURI(absPath)},
		"position":     pos,
	}
	for k, v := range extra {
		params[k] = v
	}
	res, err := c.Request(ctx, method, params)
	if err != nil {
		return nil, err
	}
	if len(res) == 0 || string(res) == "null" {
		return nil, nil
	}
	var locs []Location
	if json.Unmarshal(res, &locs) == nil {
		return locs, nil
	}
	var one Location
	if json.Unmarshal(res, &one) == nil && one.URI != "" {
		return []Location{one}, nil
	}
	// LocationLink[]
	var links []struct {
		TargetURI            string `json:"targetUri"`
		TargetSelectionRange Range  `json:"targetSelectionRange"`
		TargetRange          Range  `json:"targetRange"`
	}
	if json.Unmarshal(res, &links) == nil {
		for _, l := range links {
			r := l.TargetSelectionRange
			if r.Start.Line == 0 && r.Start.Character == 0 && (r.End.Line != 0 || r.End.Character != 0) {
				r = l.TargetRange
			}
			locs = append(locs, Location{URI: l.TargetURI, Range: r})
		}
	}
	return locs, nil
}

func (c *Client) Completion(ctx context.Context, absPath string, pos Position) ([]string, error) {
	if !c.capComp {
		return nil, errors.New("该语言服务器不支持代码补全")
	}
	res, err := c.Request(ctx, "textDocument/completion", map[string]any{
		"textDocument": map[string]any{"uri": FileURI(absPath)},
		"position":     pos,
	})
	if err != nil {
		return nil, err
	}
	type item struct {
		Label  string `json:"label"`
		Kind   int    `json:"kind"`
		Detail string `json:"detail"`
	}
	var list []item
	var wrapped struct {
		Items []item `json:"items"`
	}
	if json.Unmarshal(res, &wrapped) == nil && wrapped.Items != nil {
		list = wrapped.Items
	} else {
		_ = json.Unmarshal(res, &list)
	}
	out := make([]string, 0, len(list))
	for i, it := range list {
		if i >= 30 {
			break
		}
		line := it.Label
		if it.Detail != "" {
			line += " — " + it.Detail
		}
		out = append(out, line)
	}
	return out, nil
}

func (c *Client) Formatting(ctx context.Context, absPath string) ([]TextEdit, error) {
	if !c.capFmt {
		return nil, errors.New("该语言服务器不支持文档格式化")
	}
	res, err := c.Request(ctx, "textDocument/formatting", map[string]any{
		"textDocument": map[string]any{"uri": FileURI(absPath)},
		"options":      map[string]any{"tabSize": 2, "insertSpaces": true},
	})
	if err != nil {
		return nil, err
	}
	var edits []TextEdit
	if err := json.Unmarshal(res, &edits); err != nil {
		return nil, err
	}
	return edits, nil
}

// ApplyEdits 按 LSP 的 UTF-16 位置把 TextEdit 应用到文本上。
func ApplyEdits(text string, edits []TextEdit) string {
	if len(edits) == 0 {
		return text
	}
	type span struct {
		start, end int
		newText    string
	}
	spans := make([]span, 0, len(edits))
	for _, e := range edits {
		s, ok1 := OffsetAt(text, e.Range.Start)
		t, ok2 := OffsetAt(text, e.Range.End)
		if !ok1 || !ok2 || s > t || t > len(text) {
			continue
		}
		spans = append(spans, span{start: s, end: t, newText: e.NewText})
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start > spans[j].start })
	out := text
	for _, sp := range spans {
		out = out[:sp.start] + sp.newText + out[sp.end:]
	}
	return out
}

// OffsetAt 把 LSP 的行列（0 基，Character 按 UTF-16 代码单元）转换为字节偏移。
func OffsetAt(text string, pos Position) (int, bool) {
	if pos.Line < 0 || pos.Character < 0 {
		return 0, false
	}
	line := 0
	lineStart := 0
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			if line == pos.Line {
				return utf16ToByte(text[lineStart:i], pos.Character) + lineStart, true
			}
			line++
			lineStart = i + 1
		}
	}
	if line == pos.Line {
		return utf16ToByte(text[lineStart:], pos.Character) + lineStart, true
	}
	if pos.Line == line+1 && lineStart == len(text) {
		return len(text), true
	}
	return 0, false
}

func utf16ToByte(line string, units int) int {
	u := 0
	for i, r := range line {
		if u >= units {
			return i
		}
		if r > 0xFFFF {
			u += 2
		} else {
			u++
		}
	}
	return len(line)
}

// Close 发送 shutdown / exit 并回收进程。
func (c *Client) Close() error {
	c.closeMu.Lock()
	defer c.closeMu.Unlock()
	if c.closed.Swap(true) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	_, _ = c.Request(ctx, "shutdown", nil)
	cancel()
	_ = c.Notify("exit", nil)
	_ = c.conn.Close()
	done := make(chan struct{})
	go func() { _ = c.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(800 * time.Millisecond):
		if c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
		<-done
	}
	return nil
}

// SeverityLabel 把 LSP 诊断级别转成中文标签。
func SeverityLabel(sev int) string {
	switch sev {
	case 1:
		return "错误"
	case 2:
		return "警告"
	case 3:
		return "信息"
	case 4:
		return "提示"
	}
	return "问题"
}
