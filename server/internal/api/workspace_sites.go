package api

import (
	"database/sql"
	"errors"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

// cleanSitePath 把用户给出的站点目录规范成工作区相对路径；根目录用 "." 表示。
func cleanSitePath(raw string) (string, error) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if raw == "" || raw == "/" || raw == "." {
		return ".", nil
	}
	if strings.HasPrefix(raw, "/") || strings.Contains(raw, "..") {
		return "", errors.New("站点目录必须是工作区内的相对路径")
	}
	c := path.Clean(raw)
	if c == "." {
		return ".", nil
	}
	if strings.HasPrefix(c, "../") || c == ".." || strings.HasPrefix(c, ".badseed") {
		return "", errors.New("站点目录不合法")
	}
	return c, nil
}

// handleListWorkspaceSites 列出当前用户发布的静态网站。
func (a *API) handleListWorkspaceSites(w http.ResponseWriter, r *http.Request, u store.User) {
	list, err := a.st.ListWorkspaceSites(u.ID)
	if err != nil {
		writeErr(w, 500, "读取网站列表失败")
		return
	}
	writeJSON(w, 200, map[string]any{"sites": list})
}

// handlePublishWorkspaceSite 把工作区里包含 index.html 的目录发布成公开链接 /sites/<slug>/。
// 发布不复制文件，后续对目录的修改会立即在公开链接生效；取消发布只删除记录，不影响工作区文件。
func (a *API) handlePublishWorkspaceSite(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Path  string `json:"path"`
		Title string `json:"title"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	sitePath, err := cleanSitePath(in.Path)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	mainRoot := workspace.Root(a.cfg.DataDir, u.ID)
	wsRoot, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	_ = workspace.EnsureRoot(wsRoot)
	dir, cleanDir, err := workspace.Resolve(wsRoot, sitePath)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	localPath := cleanDir
	sitePath = cleanDir
	titleBase := localPath
	// 站点表里的 Path 统一存相对用户主工作区根的路径，项目内发布的站点自动带上项目目录前缀。
	if wsRoot != mainRoot {
		projRel, rerr := filepath.Rel(mainRoot, wsRoot)
		if rerr != nil {
			writeErr(w, 500, "解析项目目录失败")
			return
		}
		projRel = filepath.ToSlash(projRel)
		if sitePath == "." || sitePath == "" {
			sitePath = projRel
		} else {
			sitePath = path.Join(projRel, sitePath)
		}
	}
	if st, serr := os.Stat(dir); serr != nil || !st.IsDir() {
		writeErr(w, 400, "站点目录不存在")
		return
	}
	indexRel := "index.html"
	if localPath != "." && localPath != "" {
		indexRel = path.Join(localPath, "index.html")
	}
	indexFull, _, ierr := workspace.Resolve(wsRoot, indexRel)
	if ierr != nil {
		writeErr(w, 400, "这个目录里没有可用的 index.html，无法作为网站发布；请先生成首页文件")
		return
	}
	if st, serr := os.Stat(indexFull); serr != nil || !st.Mode().IsRegular() {
		writeErr(w, 400, "这个目录里没有 index.html，无法作为网站发布；请先生成首页文件")
		return
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		if titleBase == "." {
			title = "我的网站"
		} else {
			title = path.Base(titleBase)
		}
	}
	if len([]rune(title)) > 60 {
		title = string([]rune(title)[:60])
	}
	var site store.WorkspaceSite
	for i := 0; i < 5; i++ {
		slug := "site-" + strings.ToLower(store.NewID()[:8])
		site, err = a.st.CreateWorkspaceSite(u.ID, slug, title, sitePath)
		if err == nil {
			break
		}
	}
	if err != nil {
		writeErr(w, 500, "发布失败，请稍后重试")
		return
	}
	writeJSON(w, 200, map[string]any{"site": site, "url": "/sites/" + site.Slug + "/"})
}

// handleRenameWorkspaceSite 修改已发布网站的名称（链接和目录不变）。
func (a *API) handleRenameWorkspaceSite(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	var in struct {
		Title string `json:"title"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		writeErr(w, 400, "网站名称不能为空")
		return
	}
	if len([]rune(title)) > 60 {
		writeErr(w, 400, "网站名称最多 60 个字")
		return
	}
	if err := a.st.UpdateWorkspaceSiteTitle(u.ID, id, title); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, 404, "网站不存在")
			return
		}
		writeErr(w, 500, "保存失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "title": title})
}

// handleDeleteWorkspaceSite 取消发布。
func (a *API) handleDeleteWorkspaceSite(w http.ResponseWriter, r *http.Request, u store.User) {
	if err := a.st.DeleteWorkspaceSite(u.ID, r.PathValue("id")); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, 404, "网站不存在或已取消发布")
			return
		}
		writeErr(w, 500, "取消发布失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleWorkspaceSitePage 公开访问已发布的静态网站：/sites/<slug>/...，无需登录。
func (a *API) handleWorkspaceSitePage(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	rel := r.PathValue("path")
	if rel == "" && !strings.HasSuffix(r.URL.Path, "/") {
		http.Redirect(w, r, "/sites/"+slug+"/", http.StatusFound)
		return
	}
	site, err := a.st.GetWorkspaceSiteBySlug(slug)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	wsRoot := workspace.Root(a.cfg.DataDir, site.UserID)
	base, _, berr := workspace.Resolve(wsRoot, site.Path)
	if berr != nil {
		http.NotFound(w, r)
		return
	}
	// 清洗访问路径，禁止穿越到站点目录之外；每次请求都重新解析符号链接，
	// 防止发布后把目录替换成指向工作区外的符号链接。
	clean := path.Clean("/" + strings.ReplaceAll(rel, "\\", "/"))
	clean = strings.TrimPrefix(clean, "/")
	if clean == "" || strings.HasSuffix(rel, "/") {
		clean = path.Join(clean, "index.html")
	}
	full, _, rerr := workspace.Resolve(base, clean)
	if rerr != nil {
		http.NotFound(w, r)
		return
	}
	st, serr := os.Stat(full)
	if serr == nil && st.IsDir() {
		indexFull, _, ierr := workspace.Resolve(base, path.Join(clean, "index.html"))
		if ierr != nil {
			http.NotFound(w, r)
			return
		}
		full = indexFull
		st, serr = os.Stat(full)
	}
	if serr != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	f, oerr := os.Open(full)
	if oerr != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	ctype := mime.TypeByExtension(filepath.Ext(full))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	if strings.HasPrefix(ctype, "text/") && !strings.Contains(ctype, "charset") {
		ctype += "; charset=utf-8"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-cache")
	// 用户发布的页面与主站同域，必须放进不透明源沙箱：允许脚本、表单与弹窗，
	// 但不给 allow-same-origin，页面无法读取登录 Cookie 或调用 /api/* 接口。
	w.Header().Set("Content-Security-Policy", "sandbox allow-scripts allow-forms allow-popups allow-modals allow-downloads; frame-ancestors 'none'")
	// 沙箱页面读取自己的静态资源（fetch 相对 JSON 等）时是跨源请求，开放只读公共资源的 CORS。
	w.Header().Set("Access-Control-Allow-Origin", "*")
	http.ServeContent(w, r, filepath.Base(full), st.ModTime(), f)
}
