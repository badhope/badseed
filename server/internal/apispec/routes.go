// Package apispec 提供 Badseed HTTP API 的 OpenAPI 3.1 契约。
// 路由清单由 cmd/openapi 从 internal/api/api.go 的 mux 注册扫描生成（routes_gen.go），
// 测试会再次扫描 api.go 与生成结果比对，防止契约和真实路由漂移。
package apispec

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type Route struct {
	Method  string `json:"method"`
	Path    string `json:"path"`
	Handler string `json:"handler,omitempty"`
	Auth    string `json:"auth"` // public | login | admin
}

// TaskSSESchema 是任务事件流契约版本；响应头 X-Badseed-SSE-Schema 返回这个值。
const TaskSSESchema = "badseed.sse.v1"

// Routes 返回随源码提交的路由清单副本。
func Routes() []Route {
	out := make([]Route, len(scannedRoutes))
	copy(out, scannedRoutes)
	return out
}

// ScanRoutes 解析 api.go 中 a.mux.HandleFunc 注册的路由；跳过 /api/ 兜底 404 路由。
func ScanRoutes(apiGoPath string) ([]Route, error) {
	src, err := os.ReadFile(apiGoPath)
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, apiGoPath, src, 0)
	if err != nil {
		return nil, err
	}
	seen := map[string]Route{}
	add := func(r Route) {
		if r.Path == "/api/" || r.Path == "" || r.Method == "" {
			return
		}
		seen[r.Method+" "+r.Path] = r
	}
	slice := func(n ast.Node) string {
		if n == nil {
			return ""
		}
		start := fset.Position(n.Pos()).Offset
		end := fset.Position(n.End()).Offset
		if start < 0 || end > len(src) || start >= end {
			return ""
		}
		return strings.TrimSpace(string(src[start:end]))
	}
	authOf := func(handler string) string {
		switch {
		case strings.Contains(handler, "a.admin("):
			return "admin"
		case strings.Contains(handler, "a.loginOnly(") || strings.Contains(handler, "a.auth("):
			return "login"
		default:
			return "public"
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 2 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "HandleFunc" {
			return true
		}
		handler := slice(call.Args[1])
		if len(handler) > 200 {
			handler = handler[:200]
		}
		switch a := call.Args[0].(type) {
		case *ast.BasicLit:
			if a.Kind != token.STRING {
				return true
			}
			raw, err := strconv.Unquote(a.Value)
			if err != nil {
				return true
			}
			method, path, ok := strings.Cut(raw, " ")
			if !ok {
				return true
			}
			path = strings.TrimSpace(path)
			if path == "/api/" || strings.HasPrefix(handler, "func(w http.ResponseWriter, r *http.Request) { writeErr(w, 404") {
				return true
			}
			add(Route{Method: strings.TrimSpace(method), Path: path, Handler: handler, Auth: authOf(handler)})
		case *ast.BinaryExpr:
			// for _, method := range []string{"GET", "POST", "DELETE"} { a.mux.HandleFunc(method+" /api/mcp", ...) }
			if bl, ok := a.Y.(*ast.BasicLit); ok {
				raw, _ := strconv.Unquote(bl.Value)
				if strings.TrimSpace(raw) == "/api/mcp" {
					for _, m := range []string{"GET", "POST", "DELETE"} {
						add(Route{Method: m, Path: "/api/mcp", Handler: handler, Auth: authOf(handler)})
					}
				}
			}
		}
		return true
	})
	out := make([]Route, 0, len(seen))
	for _, r := range seen {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Method < out[j].Method
	})
	return out, nil
}

var pathParamRE = regexp.MustCompile(`\{([^}]+)\}`)

func pathParams(path string) []map[string]any {
	matches := pathParamRE.FindAllStringSubmatch(path, -1)
	out := make([]map[string]any, 0, len(matches))
	for _, m := range matches {
		name := strings.TrimSuffix(strings.TrimSpace(m[1]), "...")
		if name == "" {
			continue
		}
		out = append(out, map[string]any{
			"name": name, "in": "path", "required": true,
			"schema": map[string]any{"type": "string"}, "description": "路径参数 " + name,
		})
	}
	return out
}

func openAPIPath(path string) string {
	return strings.ReplaceAll(path, "{path...}", "{path}")
}

func operationID(method, path string) string {
	p := strings.TrimPrefix(path, "/api/")
	p = strings.TrimPrefix(p, "/")
	r := strings.NewReplacer("/", "_", "{", "", "}", "", "...", "", "-", "_", ".", "_")
	id := strings.ToLower(method) + "_" + r.Replace(p)
	if id == strings.ToLower(method)+"_" {
		id = strings.ToLower(method) + "_root"
	}
	return id
}

func fmtRoute(r Route) string { return fmt.Sprintf("%s %s", r.Method, r.Path) }
