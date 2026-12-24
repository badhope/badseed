package codeindex

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	ts "github.com/tree-sitter/go-tree-sitter"
	tsgo "github.com/tree-sitter/tree-sitter-go/bindings/go"
	tsjs "github.com/tree-sitter/tree-sitter-javascript/bindings/go"
	tspy "github.com/tree-sitter/tree-sitter-python/bindings/go"
	tsts "github.com/tree-sitter/tree-sitter-typescript/bindings/go"
)

// Symbol 是代码索引里的一个符号定义（函数、方法、类、结构体、接口、类型、变量等）。
type Symbol struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Container string `json:"container,omitempty"`
	Signature string `json:"signature,omitempty"`
	Line      int    `json:"line"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Exported  bool   `json:"exported,omitempty"`
}

// Ref 是引用位置：目前收录函数/方法调用与类型引用，足够支撑“谁调用了它 / 它用了哪些类型”。
type Ref struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Kind      string `json:"kind"` // call | type
	Container string `json:"container,omitempty"`
	Line      int    `json:"line"`
}

// Import 是文件的一条 import 语句。
type Import struct {
	Path   string `json:"path"`
	Module string `json:"module"`
	Line   int    `json:"line"`
}

type parsedFile struct {
	Lang    string
	Lines   int
	Symbols []Symbol
	Refs    []Ref
	Imports []Import
}

func langByExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".go":
		return "go"
	case ".ts":
		return "typescript"
	case ".tsx":
		return "tsx"
	case ".js", ".jsx", ".mjs", ".cjs":
		return "javascript"
	case ".py", ".pyi":
		return "python"
	}
	return ""
}

func isTSFamily(lang string) bool {
	return lang == "typescript" || lang == "tsx" || lang == "javascript"
}

func newParserSet() (map[string]*ts.Parser, func()) {
	specs := map[string]func() *ts.Language{
		"go":         func() *ts.Language { return ts.NewLanguage(tsgo.Language()) },
		"typescript": func() *ts.Language { return ts.NewLanguage(tsts.LanguageTypescript()) },
		"tsx":        func() *ts.Language { return ts.NewLanguage(tsts.LanguageTSX()) },
		"javascript": func() *ts.Language { return ts.NewLanguage(tsjs.Language()) },
		"python":     func() *ts.Language { return ts.NewLanguage(tspy.Language()) },
	}
	parsers := make(map[string]*ts.Parser, len(specs))
	for lang, fn := range specs {
		p := ts.NewParser()
		if err := p.SetLanguage(fn()); err != nil {
			p.Close()
			for _, q := range parsers {
				q.Close()
			}
			panic("codeindex: 无法加载 tree-sitter 语法：" + err.Error())
		}
		parsers[lang] = p
	}
	return parsers, func() {
		for _, p := range parsers {
			p.Close()
		}
	}
}

// extractFile 用 tree-sitter 解析单个源文件，提取符号、调用/类型引用与 import。
// 语法树有局部错误时仍然尽量提取可靠节点，不因为单个文件语法问题中断整个索引。
func extractFile(lang string, src []byte, parser *ts.Parser) (*parsedFile, error) {
	tree := parser.Parse(src, nil)
	if tree == nil {
		return nil, errParseFailed
	}
	defer tree.Close()
	out := &parsedFile{Lang: lang, Lines: countLines(src)}
	ex := &extractor{lang: lang, src: src, out: out}
	ex.walk(tree.RootNode(), "", "")
	return out, nil
}

type parseError string

func (e parseError) Error() string { return string(e) }

const errParseFailed parseError = "tree-sitter 解析返回空结果"

func countLines(src []byte) int {
	if len(src) == 0 {
		return 0
	}
	n := 1
	for _, b := range src {
		if b == '\n' {
			n++
		}
	}
	if src[len(src)-1] == '\n' {
		n--
	}
	return n
}

type extractor struct {
	lang string
	src  []byte
	out  *parsedFile
}

func (e *extractor) text(n *ts.Node) string {
	if n == nil {
		return ""
	}
	return n.Utf8Text(e.src)
}

func (e *extractor) field(n *ts.Node, name string) *ts.Node {
	if n == nil {
		return nil
	}
	return n.ChildByFieldName(name)
}

func (e *extractor) firstLine(n *ts.Node) string {
	if n == nil {
		return ""
	}
	t := e.text(n)
	if i := strings.IndexByte(t, '\n'); i >= 0 {
		t = t[:i]
	}
	t = strings.Join(strings.Fields(t), " ")
	return truncateRunes(t, 160)
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	rs := []rune(s)
	return string(rs[:max]) + "…"
}

func qualify(scope, name string) string {
	if scope == "" {
		return name
	}
	if name == "" {
		return scope
	}
	return scope + "." + name
}

func (e *extractor) addSymbol(n *ts.Node, name, kind, container string) {
	name = strings.TrimSpace(name)
	if name == "" || n == nil {
		return
	}
	if len(e.out.Symbols) >= 4000 {
		return
	}
	start := n.StartPosition()
	end := n.EndPosition()
	exported := false
	switch e.lang {
	case "go":
		r, _ := utf8.DecodeRuneInString(name)
		exported = unicode.IsUpper(r)
	case "typescript", "tsx", "javascript":
		sig := e.firstLine(n)
		exported = strings.HasPrefix(sig, "export ")
		if !exported && n.Parent() != nil && n.Parent().Kind() == "export_statement" {
			exported = true
		}
	case "python":
		exported = !strings.HasPrefix(name, "_")
	}
	e.out.Symbols = append(e.out.Symbols, Symbol{
		Name: name, Kind: kind, Container: container, Signature: e.firstLine(n),
		Line: int(start.Row) + 1, StartLine: int(start.Row) + 1, EndLine: int(end.Row) + 1, Exported: exported,
	})
}

func (e *extractor) addRef(n *ts.Node, name, kind, container string) {
	name = strings.TrimSpace(name)
	if name == "" || n == nil || len(e.out.Refs) >= 4000 {
		return
	}
	e.out.Refs = append(e.out.Refs, Ref{Name: name, Kind: kind, Container: container, Line: int(n.StartPosition().Row) + 1})
}

func (e *extractor) addImport(n *ts.Node, module string) {
	module = strings.TrimSpace(module)
	if module == "" || n == nil || len(e.out.Imports) >= 500 {
		return
	}
	e.out.Imports = append(e.out.Imports, Import{Module: module, Line: int(n.StartPosition().Row) + 1})
}

func (e *extractor) walkChildren(n *ts.Node, scope, container string, skip ...*ts.Node) {
	if n == nil {
		return
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		if c == nil || skipContains(skip, c) {
			continue
		}
		e.walk(c, scope, container)
	}
}

func skipContains(skip []*ts.Node, c *ts.Node) bool {
	for _, s := range skip {
		if s != nil && s.Id() == c.Id() {
			return true
		}
	}
	return false
}

func (e *extractor) walk(n *ts.Node, scope, container string) {
	if n == nil {
		return
	}
	switch e.lang {
	case "go":
		e.walkGo(n, scope, container)
	case "python":
		e.walkPython(n, scope, container)
	case "typescript", "tsx", "javascript":
		e.walkJS(n, scope, container)
	}
}

func (e *extractor) walkGo(n *ts.Node, scope, container string) {
	kind := n.Kind()
	switch kind {
	case "function_declaration":
		name := e.text(e.field(n, "name"))
		ns := qualify(scope, name)
		e.addSymbol(n, name, "function", container)
		e.walkChildren(n, ns, ns, e.field(n, "name"))
	case "method_declaration":
		name := e.text(e.field(n, "name"))
		recv := goReceiverType(e.field(n, "receiver"), e.text)
		if recv == "" {
			recv = container
		}
		ns := qualify(recv, name)
		e.addSymbol(n, name, "method", recv)
		e.walkChildren(n, ns, ns, e.field(n, "name"))
	case "type_declaration":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			e.walkGo(n.NamedChild(i), scope, container)
		}
	case "type_spec", "type_alias":
		nameNode := e.field(n, "name")
		name := e.text(nameNode)
		kind := "type"
		if ty := e.field(n, "type"); ty != nil {
			switch ty.Kind() {
			case "struct_type":
				kind = "struct"
			case "interface_type":
				kind = "interface"
			}
		}
		if kind == "type" && n.Kind() == "type_alias" {
			kind = "type"
		}
		e.addSymbol(n, name, kind, container)
		e.walkChildren(n, scope, container, nameNode)
	case "const_spec", "var_spec":
		name := e.text(e.field(n, "name"))
		if name == "" {
			// Go 的 const/var 分组里一个 spec 可能有多个名字。
			for i := uint(0); i < n.NamedChildCount(); i++ {
				c := n.NamedChild(i)
				if c.Kind() == "identifier" {
					e.addSymbol(n, e.text(c), kind[:len(kind)-5], container)
				}
			}
		} else {
			e.addSymbol(n, name, kind[:len(kind)-5], container)
		}
		e.walkChildren(n, scope, container, e.field(n, "name"))
	case "import_declaration":
		e.goImports(n)
	case "call_expression":
		e.goCallRef(n, scope, container)
		e.walkChildren(n, scope, container)
	case "type_identifier":
		if !e.isGoTypeDeclName(n) {
			e.addRef(n, e.text(n), "type", scope)
		}
	default:
		e.walkChildren(n, scope, container)
	}
}

func (e *extractor) isGoTypeDeclName(n *ts.Node) bool {
	p := n.Parent()
	if p == nil {
		return false
	}
	if p.Kind() != "type_spec" && p.Kind() != "type_alias" {
		return false
	}
	name := p.ChildByFieldName("name")
	return name != nil && name.Id() == n.Id()
}

func goReceiverType(n *ts.Node, text func(*ts.Node) string) string {
	if n == nil {
		return ""
	}
	var recv *ts.Node
	if n.Kind() == "parameter_list" {
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if c.Kind() == "parameter_declaration" {
				recv = c
				break
			}
		}
	} else {
		recv = n
	}
	if recv == nil {
		return ""
	}
	ty := recv.ChildByFieldName("type")
	for ty != nil {
		switch ty.Kind() {
		case "type_identifier":
			return text(ty)
		case "generic_type":
			ty = ty.NamedChild(0)
		case "pointer_type":
			if ty.NamedChildCount() == 0 {
				return ""
			}
			ty = ty.NamedChild(0)
		default:
			for i := uint(0); i < ty.NamedChildCount(); i++ {
				if ty.NamedChild(i).Kind() == "type_identifier" {
					return text(ty.NamedChild(i))
				}
			}
			return ""
		}
	}
	return ""
}

func (e *extractor) goImports(n *ts.Node) {
	var visit func(*ts.Node)
	visit = func(x *ts.Node) {
		if x == nil {
			return
		}
		if x.Kind() == "import_spec" {
			p := e.field(x, "path")
			if p == nil {
				return
			}
			raw := e.text(p)
			mod := raw
			if u, err := strconv.Unquote(raw); err == nil {
				mod = u
			} else {
				mod = strings.Trim(raw, "`\"")
			}
			e.addImport(x, mod)
			return
		}
		for i := uint(0); i < x.NamedChildCount(); i++ {
			visit(x.NamedChild(i))
		}
	}
	visit(n)
}

func goCalleeName(n *ts.Node, text func(*ts.Node) string) string {
	if n == nil {
		return ""
	}
	switch n.Kind() {
	case "identifier", "field_identifier":
		return text(n)
	case "selector_expression":
		if f := n.ChildByFieldName("field"); f != nil {
			return text(f)
		}
		if n.NamedChildCount() > 0 {
			return text(n.NamedChild(n.NamedChildCount() - 1))
		}
	case "parenthesized_expression":
		if n.NamedChildCount() > 0 {
			return goCalleeName(n.NamedChild(0), text)
		}
	case "index_expression":
		if n.NamedChildCount() > 0 {
			return goCalleeName(n.NamedChild(0), text)
		}
	}
	return ""
}

func (e *extractor) goCallRef(n *ts.Node, scope, container string) {
	fn := e.field(n, "function")
	name := goCalleeName(fn, e.text)
	if name != "" {
		e.addRef(n, name, "call", scope)
	}
}

func (e *extractor) walkPython(n *ts.Node, scope, container string) {
	switch n.Kind() {
	case "function_definition":
		name := e.text(e.field(n, "name"))
		ns := qualify(scope, name)
		e.addSymbol(n, name, "function", container)
		e.walkChildren(n, ns, ns, e.field(n, "name"))
	case "class_definition":
		name := e.text(e.field(n, "name"))
		ns := qualify(scope, name)
		e.addSymbol(n, name, "class", container)
		e.walkChildren(n, ns, ns, e.field(n, "name"))
	case "decorated_definition":
		e.walkChildren(n, scope, container)
	case "import_statement":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			switch c.Kind() {
			case "dotted_name":
				e.addImport(c, strings.TrimSpace(e.text(c)))
			case "aliased_import":
				nameNode := e.field(c, "name")
				if nameNode == nil {
					nameNode = c
				}
				e.addImport(nameNode, strings.TrimSpace(e.text(nameNode)))
			}
		}
	case "import_from_statement":
		modNode := e.field(n, "module_name")
		if modNode == nil {
			for i := uint(0); i < n.NamedChildCount(); i++ {
				if c := n.NamedChild(i); c.Kind() == "dotted_name" {
					modNode = c
					break
				}
			}
		}
		if modNode != nil {
			e.addImport(modNode, strings.TrimSpace(e.text(modNode)))
		}
		// relative import 的 module_name 可能缺失或只有点号，用原文兜底。
		if modNode == nil {
			raw := strings.TrimSpace(e.text(n))
			if strings.HasPrefix(raw, "from ") {
				rest := strings.TrimSpace(strings.TrimPrefix(raw, "from "))
				if i := strings.Index(rest, " import"); i > 0 {
					e.addImport(n, strings.TrimSpace(rest[:i]))
				}
			}
		}
	case "call":
		fn := e.field(n, "function")
		name := pyCalleeName(fn, e.text)
		if name != "" {
			e.addRef(n, name, "call", scope)
		}
		e.walkChildren(n, scope, container)
	default:
		e.walkChildren(n, scope, container)
	}
}

func pyCalleeName(n *ts.Node, text func(*ts.Node) string) string {
	if n == nil {
		return ""
	}
	switch n.Kind() {
	case "identifier":
		return text(n)
	case "attribute":
		if a := n.ChildByFieldName("attribute"); a != nil {
			return text(a)
		}
		if n.NamedChildCount() > 0 {
			return text(n.NamedChild(n.NamedChildCount() - 1))
		}
	case "subscript":
		if n.NamedChildCount() > 0 {
			return pyCalleeName(n.NamedChild(0), text)
		}
	}
	return ""
}

func isJSFuncValue(kind string) bool {
	switch kind {
	case "arrow_function", "function_expression", "function", "generator_function", "function_declaration":
		return true
	}
	return false
}

func jsCalleeName(n *ts.Node, text func(*ts.Node) string) string {
	if n == nil {
		return ""
	}
	switch n.Kind() {
	case "identifier", "property_identifier", "field_identifier":
		return text(n)
	case "member_expression":
		if p := n.ChildByFieldName("property"); p != nil {
			return text(p)
		}
		if n.NamedChildCount() > 0 {
			return text(n.NamedChild(n.NamedChildCount() - 1))
		}
	case "parenthesized_expression", "non_null_expression":
		if n.NamedChildCount() > 0 {
			return jsCalleeName(n.NamedChild(0), text)
		}
	}
	return ""
}

func (e *extractor) isJSTypeDeclName(n *ts.Node) bool {
	p := n.Parent()
	if p == nil {
		return false
	}
	switch p.Kind() {
	case "interface_declaration", "class_declaration", "abstract_class_declaration", "type_alias_declaration", "enum_declaration":
		name := p.ChildByFieldName("name")
		return name != nil && name.Id() == n.Id()
	}
	return false
}

func (e *extractor) walkJS(n *ts.Node, scope, container string) {
	switch n.Kind() {
	case "function_declaration", "generator_function_declaration":
		name := e.text(e.field(n, "name"))
		ns := qualify(scope, name)
		e.addSymbol(n, name, "function", container)
		e.walkChildren(n, ns, ns, e.field(n, "name"))
	case "class_declaration", "abstract_class_declaration":
		name := e.text(e.field(n, "name"))
		ns := qualify(scope, name)
		e.addSymbol(n, name, "class", container)
		e.walkChildren(n, ns, ns, e.field(n, "name"))
	case "interface_declaration":
		name := e.text(e.field(n, "name"))
		ns := qualify(scope, name)
		e.addSymbol(n, name, "interface", container)
		e.walkChildren(n, ns, ns, e.field(n, "name"))
	case "type_alias_declaration":
		name := e.text(e.field(n, "name"))
		e.addSymbol(n, name, "type", container)
		e.walkChildren(n, scope, container, e.field(n, "name"))
	case "enum_declaration":
		name := e.text(e.field(n, "name"))
		ns := qualify(scope, name)
		e.addSymbol(n, name, "enum", container)
		e.walkChildren(n, ns, ns, e.field(n, "name"))
	case "method_definition":
		name := e.text(e.field(n, "name"))
		ns := qualify(scope, name)
		e.addSymbol(n, name, "method", scope)
		e.walkChildren(n, ns, ns, e.field(n, "name"))
	case "public_field_definition", "field_definition":
		name := e.text(e.field(n, "name"))
		e.addSymbol(n, name, "field", scope)
		e.walkChildren(n, scope, container, e.field(n, "name"))
	case "variable_declarator":
		nameNode := e.field(n, "name")
		name := e.text(nameNode)
		val := e.field(n, "value")
		kind := "variable"
		if val != nil && isJSFuncValue(val.Kind()) {
			kind = "function"
		}
		ns := qualify(scope, name)
		e.addSymbol(n, name, kind, container)
		e.walkChildren(n, ns, ns, nameNode)
	case "import_statement":
		src := e.field(n, "source")
		if src == nil {
			for i := uint(0); i < n.NamedChildCount(); i++ {
				if c := n.NamedChild(i); c.Kind() == "string" {
					src = c
					break
				}
			}
		}
		if src != nil {
			mod := strings.Trim(strings.TrimSpace(e.text(src)), "'\"`")
			e.addImport(n, mod)
		}
	case "call_expression":
		name := jsCalleeName(e.field(n, "function"), e.text)
		if name != "" {
			e.addRef(n, name, "call", scope)
		}
		e.walkChildren(n, scope, container)
	case "new_expression":
		name := jsCalleeName(e.field(n, "constructor"), e.text)
		if name != "" {
			e.addRef(n, name, "call", scope)
		}
		e.walkChildren(n, scope, container)
	case "type_identifier":
		if !e.isJSTypeDeclName(n) {
			e.addRef(n, e.text(n), "type", scope)
		}
	default:
		e.walkChildren(n, scope, container)
	}
}
