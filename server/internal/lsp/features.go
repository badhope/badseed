package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// WorkspaceSymbol 是 workspace/symbol 的扁平结果（兼容 SymbolInformation 与 WorkspaceSymbol 两种形态）。
type WorkspaceSymbol struct {
	Name          string
	Kind          int
	URI           string
	Range         Range
	ContainerName string
}

// DocumentSymbol 是文档大纲节点，支持语言服务器返回的层级结构。
type DocumentSymbol struct {
	Name           string           `json:"name"`
	Detail         string           `json:"detail,omitempty"`
	Kind           int              `json:"kind"`
	Range          Range            `json:"range"`
	SelectionRange Range            `json:"selectionRange"`
	Children       []DocumentSymbol `json:"children,omitempty"`
}

// Command 是 LSP CodeAction 或代码操作附带的命令。
type Command struct {
	Title     string            `json:"title"`
	Command   string            `json:"command"`
	Arguments []json.RawMessage `json:"arguments,omitempty"`
}

// CodeAction 是 textDocument/codeAction 返回的单个代码操作，Raw 保留原始对象供 resolve 使用。
type CodeAction struct {
	Title       string          `json:"title"`
	Kind        string          `json:"kind,omitempty"`
	Diagnostics []Diagnostic    `json:"diagnostics,omitempty"`
	IsPreferred bool            `json:"isPreferred,omitempty"`
	Edit        json.RawMessage `json:"edit,omitempty"`
	Command     *Command        `json:"command,omitempty"`
	Data        json.RawMessage `json:"data,omitempty"`
	Raw         json.RawMessage `json:"-"`
}

// SetApplyEditHandler 注册服务端主动发起 workspace/applyEdit 时的落盘处理器。
func (c *Client) SetApplyEditHandler(fn func(edit json.RawMessage) (bool, string)) {
	c.applyEditMu.Lock()
	c.applyEdit = fn
	c.applyEditMu.Unlock()
}

// WorkspaceSymbols 通过 workspace/symbol 查询全工作区符号。
func (c *Client) WorkspaceSymbols(ctx context.Context, query string) ([]WorkspaceSymbol, error) {
	if !c.capWSym {
		return nil, errors.New("该语言服务器不支持工作区符号搜索（workspace/symbol）")
	}
	res, err := c.Request(ctx, "workspace/symbol", map[string]any{"query": query})
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(res)) == 0 || string(bytes.TrimSpace(res)) == "null" {
		return nil, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(res, &items); err != nil {
		return nil, err
	}
	out := make([]WorkspaceSymbol, 0, len(items))
	for _, it := range items {
		var v struct {
			Name          string `json:"name"`
			Kind          int    `json:"kind"`
			ContainerName string `json:"containerName"`
			Location      struct {
				URI   string `json:"uri"`
				Range Range  `json:"range"`
			} `json:"location"`
		}
		if json.Unmarshal(it, &v) != nil || v.Name == "" {
			continue
		}
		out = append(out, WorkspaceSymbol{Name: v.Name, Kind: v.Kind, URI: v.Location.URI, Range: v.Location.Range, ContainerName: v.ContainerName})
	}
	return out, nil
}

// DocumentSymbols 返回文档大纲（textDocument/documentSymbol），层级结构会被展平前的树保留。
func (c *Client) DocumentSymbols(ctx context.Context, absPath string) ([]DocumentSymbol, error) {
	if !c.capDoc {
		return nil, errors.New("该语言服务器不支持文档大纲（textDocument/documentSymbol）")
	}
	res, err := c.Request(ctx, "textDocument/documentSymbol", map[string]any{
		"textDocument": map[string]any{"uri": FileURI(absPath)},
	})
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(res)) == 0 || string(bytes.TrimSpace(res)) == "null" {
		return nil, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(res, &items); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, nil
	}
	// 层级 DocumentSymbol 带 selectionRange；扁平 SymbolInformation 带 location。
	var probe map[string]json.RawMessage
	_ = json.Unmarshal(items[0], &probe)
	if _, ok := probe["selectionRange"]; ok {
		var syms []DocumentSymbol
		if err := json.Unmarshal(res, &syms); err != nil {
			return nil, err
		}
		return syms, nil
	}
	var flat []struct {
		Name          string `json:"name"`
		Kind          int    `json:"kind"`
		ContainerName string `json:"containerName"`
		Location      struct {
			URI   string `json:"uri"`
			Range Range  `json:"range"`
		} `json:"location"`
	}
	if err := json.Unmarshal(res, &flat); err != nil {
		return nil, err
	}
	out := make([]DocumentSymbol, 0, len(flat))
	for _, s := range flat {
		name := s.Name
		if s.ContainerName != "" {
			name = s.Name + " · " + s.ContainerName
		}
		out = append(out, DocumentSymbol{Name: name, Kind: s.Kind, Range: s.Location.Range, SelectionRange: s.Location.Range})
	}
	return out, nil
}

// Rename 请求符号重命名，返回 WorkspaceEdit 原始 JSON（nil 表示该位置没有可重命名符号）。
func (c *Client) Rename(ctx context.Context, absPath string, pos Position, newName string) (json.RawMessage, error) {
	if strings.TrimSpace(newName) == "" {
		return nil, errors.New("new_name 不能为空")
	}
	if !c.capRen {
		return nil, errors.New("该语言服务器不支持重命名（rename）")
	}
	// 有些服务器声明了 prepareRename 才能安全重命名；支持时先探测该位置是否可重命名，避免把无关位置交给 rename。
	if res, err := c.Request(ctx, "textDocument/prepareRename", map[string]any{
		"textDocument": map[string]any{"uri": FileURI(absPath)},
		"position":     pos,
	}); err == nil {
		trimmed := bytes.TrimSpace(res)
		if len(trimmed) == 0 || string(trimmed) == "null" || string(trimmed) == "false" {
			return nil, nil
		}
	} else if strings.Contains(err.Error(), "Method not found") || strings.Contains(err.Error(), "未找到") {
		// 服务器未实现 prepareRename 时继续尝试 rename。
	}
	res, err := c.Request(ctx, "textDocument/rename", map[string]any{
		"textDocument": map[string]any{"uri": FileURI(absPath)},
		"position":     pos,
		"newName":      newName,
	})
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(res)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil, nil
	}
	return json.RawMessage(trimmed), nil
}

// CodeActions 查询指定范围可用的代码操作。
func (c *Client) CodeActions(ctx context.Context, absPath string, rng Range, diagnostics []Diagnostic) ([]CodeAction, error) {
	if !c.capAct {
		return nil, errors.New("该语言服务器不支持代码操作（codeAction）")
	}
	if diagnostics == nil {
		diagnostics = []Diagnostic{}
	}
	res, err := c.Request(ctx, "textDocument/codeAction", map[string]any{
		"textDocument": map[string]any{"uri": FileURI(absPath)},
		"range":        rng,
		"context":      map[string]any{"diagnostics": diagnostics},
	})
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(res)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(res, &items); err != nil {
		return nil, err
	}
	out := make([]CodeAction, 0, len(items))
	for _, it := range items {
		var a CodeAction
		if json.Unmarshal(it, &a) != nil || strings.TrimSpace(a.Title) == "" {
			continue
		}
		a.Raw = append(json.RawMessage(nil), it...)
		out = append(out, a)
	}
	return out, nil
}

// ResolveCodeAction 调用 codeAction/resolve 补全缺少 edit 的代码操作。
func (c *Client) ResolveCodeAction(ctx context.Context, action CodeAction) (CodeAction, error) {
	if len(bytes.TrimSpace(action.Raw)) == 0 {
		return action, errors.New("代码操作缺少原始数据，无法解析")
	}
	res, err := c.Request(ctx, "codeAction/resolve", json.RawMessage(action.Raw))
	if err != nil {
		return action, err
	}
	trimmed := bytes.TrimSpace(res)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return action, nil
	}
	var out CodeAction
	if err := json.Unmarshal(trimmed, &out); err != nil {
		return action, err
	}
	out.Raw = append(json.RawMessage(nil), trimmed...)
	if out.Title == "" {
		out.Title = action.Title
	}
	if len(out.Edit) == 0 {
		out.Edit = action.Edit
	}
	if out.Command == nil {
		out.Command = action.Command
	}
	return out, nil
}

// ExecuteCommand 调用 workspace/executeCommand；某些语言服务器（如 TypeScript）通过命令完成 organize imports 等操作，
// 期间会反向请求 workspace/applyEdit，由 SetApplyEditHandler 落盘。
func (c *Client) ExecuteCommand(ctx context.Context, command string, args []json.RawMessage) error {
	if strings.TrimSpace(command) == "" {
		return errors.New("命令为空")
	}
	if args == nil {
		args = []json.RawMessage{}
	}
	_, err := c.Request(ctx, "workspace/executeCommand", map[string]any{
		"command":   command,
		"arguments": args,
	})
	return err
}

// ParseWorkspaceEdit 解析 LSP WorkspaceEdit（changes 或 documentChanges 中的 TextDocumentEdit），
// 返回 URI → 编辑列表以及当前不自动执行的资源操作（create/rename/delete）。
func ParseWorkspaceEdit(raw json.RawMessage) (map[string][]TextEdit, []string, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return map[string][]TextEdit{}, nil, nil
	}
	var we struct {
		Changes         map[string][]TextEdit `json:"changes"`
		DocumentChanges []json.RawMessage     `json:"documentChanges"`
	}
	if err := json.Unmarshal(raw, &we); err != nil {
		return nil, nil, err
	}
	out := map[string][]TextEdit{}
	if len(we.DocumentChanges) > 0 {
		unsupported := []string{}
		for _, dc := range we.DocumentChanges {
			var probe map[string]json.RawMessage
			if json.Unmarshal(dc, &probe) != nil {
				continue
			}
			if _, ok := probe["textDocument"]; ok {
				var tde struct {
					TextDocument struct {
						URI string `json:"uri"`
					} `json:"textDocument"`
					Edits []TextEdit `json:"edits"`
				}
				if json.Unmarshal(dc, &tde) != nil || tde.TextDocument.URI == "" {
					continue
				}
				out[tde.TextDocument.URI] = append(out[tde.TextDocument.URI], tde.Edits...)
				continue
			}
			if kr, ok := probe["kind"]; ok {
				var kind string
				_ = json.Unmarshal(kr, &kind)
				if kind == "" {
					kind = "未知资源操作"
				}
				unsupported = append(unsupported, kind)
			}
		}
		return out, unsupported, nil
	}
	for uri, edits := range we.Changes {
		if len(edits) > 0 {
			out[uri] = append(out[uri], edits...)
		}
	}
	return out, nil, nil
}

// TokenRangeAt 把光标位置扩展为所在标识符的范围（用于 codeAction 的 range）。
// 若光标不在标识符上，返回零长度范围。
func TokenRangeAt(text string, pos Position) Range {
	if pos.Line < 0 || pos.Character < 0 {
		return Range{Start: pos, End: pos}
	}
	lineStart := 0
	line := 0
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			if line == pos.Line {
				return tokenRangeInLine(text, lineStart, i, line, pos)
			}
			line++
			lineStart = i + 1
		}
	}
	if line == pos.Line {
		return tokenRangeInLine(text, lineStart, len(text), line, pos)
	}
	return Range{Start: pos, End: pos}
}

func tokenRangeInLine(text string, lineStart, lineEnd, lineNo int, pos Position) Range {
	line := text[lineStart:lineEnd]
	at := utf16ToByte(line, pos.Character)
	if at > len(line) {
		at = len(line)
	}
	isIdent := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '$' }
	// 光标位于标识符之后的常见情况：优先看左侧字符；若左右都不属于标识符则返回零长度。
	start, end := at, at
	if start > 0 {
		r, sz := utf8.DecodeLastRuneInString(line[:start])
		if isIdent(r) {
			start -= sz
		}
	}
	if start == at && at < len(line) {
		r, sz := utf8.DecodeRuneInString(line[at:])
		if isIdent(r) {
			end = at + sz
		}
	}
	if start == end && start == at {
		return Range{Start: pos, End: pos}
	}
	for start > 0 {
		r, sz := utf8.DecodeLastRuneInString(line[:start])
		if !isIdent(r) {
			break
		}
		start -= sz
	}
	for end < len(line) {
		r, sz := utf8.DecodeRuneInString(line[end:])
		if !isIdent(r) {
			break
		}
		end += sz
	}
	sc := utf16Len(line[:start])
	ec := utf16Len(line[:end])
	return Range{
		Start: Position{Line: lineNo, Character: sc},
		End:   Position{Line: lineNo, Character: ec},
	}
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// SymbolKindLabel 把 LSP SymbolKind 转成中文标签。
func SymbolKindLabel(kind int) string {
	names := []string{"", "文件", "模块", "命名空间", "包", "类", "方法", "属性", "字段", "构造器", "枚举", "接口", "函数", "变量", "常量", "字符串", "数字", "布尔", "数组", "对象", "键", "空", "枚举成员", "结构体", "事件", "运算符", "类型参数"}
	if kind >= 0 && kind < len(names) && names[kind] != "" {
		return names[kind]
	}
	return "符号"
}

// FormatLocationLabel 把 URI 转成相对 root 的路径标签（不在工作区内则保留原路径）。
func FormatLocationLabel(root, uri string) string {
	p := URIPath(uri)
	if absRoot, err := filepath.Abs(root); err == nil {
		if rel, err := filepath.Rel(absRoot, p); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return p
}

// SortLocations 按文件与行列排序位置列表并去重（LSP 返回顺序未约定）。
func SortLocations(locs []Location) []Location {
	sort.SliceStable(locs, func(i, j int) bool {
		if locs[i].URI != locs[j].URI {
			return locs[i].URI < locs[j].URI
		}
		if locs[i].Range.Start.Line != locs[j].Range.Start.Line {
			return locs[i].Range.Start.Line < locs[j].Range.Start.Line
		}
		return locs[i].Range.Start.Character < locs[j].Range.Start.Character
	})
	out := locs[:0]
	var lastURI string
	var lastLine, lastChar = -1, -1
	for _, l := range locs {
		if l.URI == lastURI && l.Range.Start.Line == lastLine && l.Range.Start.Character == lastChar {
			continue
		}
		out = append(out, l)
		lastURI, lastLine, lastChar = l.URI, l.Range.Start.Line, l.Range.Start.Character
	}
	return out
}
