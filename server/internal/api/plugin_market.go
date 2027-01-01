package api

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	msemver "github.com/Masterminds/semver/v3"
	"golang.org/x/mod/semver"

	"badseed.local/internal/agentplugin"
	"badseed.local/internal/safehttp"
	"badseed.local/internal/store"
	"badseed.local/internal/version"
	"badseed.local/internal/workspace"
)

const pluginMarketStateRel = ".badseed/plugin-market.json"

type pluginMarketSource struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	PublicKey string `json:"public_key,omitempty"`
	AddedAt   int64  `json:"added_at"`
}

type pluginInstallRecord struct {
	Name           string                  `json:"name"`
	Version        string                  `json:"version"`
	SourceID       string                  `json:"source_id,omitempty"`
	SourceName     string                  `json:"source_name,omitempty"`
	Checksum       string                  `json:"checksum,omitempty"`
	Permissions    agentplugin.Permissions `json:"permissions"`
	PermissionKeys []string                `json:"permission_keys,omitempty"`
	InstalledAt    int64                   `json:"installed_at"`
	UpdatedAt      int64                   `json:"updated_at"`
}

type pluginMarketState struct {
	Sources   []pluginMarketSource           `json:"sources"`
	Installed map[string]pluginInstallRecord `json:"installed"`
}

func loadPluginMarketState(root string) pluginMarketState {
	state := pluginMarketState{Installed: map[string]pluginInstallRecord{}}
	raw, _, err := workspace.ResolveInternal(root, pluginMarketStateRel)
	if err != nil {
		return state
	}
	b, err := os.ReadFile(raw)
	if err != nil || len(b) == 0 || len(b) > 512<<10 {
		return state
	}
	var loaded pluginMarketState
	if json.Unmarshal(b, &loaded) != nil {
		return state
	}
	if loaded.Sources == nil {
		loaded.Sources = []pluginMarketSource{}
	}
	if loaded.Installed == nil {
		loaded.Installed = map[string]pluginInstallRecord{}
	}
	return loaded
}

func savePluginMarketState(root string, state pluginMarketState) error {
	if state.Sources == nil {
		state.Sources = []pluginMarketSource{}
	}
	if state.Installed == nil {
		state.Installed = map[string]pluginInstallRecord{}
	}
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	_, err = workspace.WriteInternal(root, pluginMarketStateRel, string(raw)+"\n")
	return err
}

func removePluginInstallMetadata(root, name string) {
	state := loadPluginMarketState(root)
	if _, ok := state.Installed[name]; ok {
		delete(state.Installed, name)
		_ = savePluginMarketState(root, state)
	}
}

// pluginCatalogEntry 是远程目录 JSON 里的单个插件条目。
type pluginCatalogEntry struct {
	Name              string                   `json:"name"`
	Title             string                   `json:"title,omitempty"`
	Description       string                   `json:"description,omitempty"`
	Author            string                   `json:"author,omitempty"`
	Version           string                   `json:"version"`
	CompatibleVersion string                   `json:"compatible_version,omitempty"`
	Category          string                   `json:"category,omitempty"`
	Tags              []string                 `json:"tags,omitempty"`
	Homepage          string                   `json:"homepage,omitempty"`
	Screenshots       []string                 `json:"screenshots,omitempty"`
	DownloadURL       string                   `json:"download_url"`
	Checksum          string                   `json:"checksum"`
	Signature         string                   `json:"signature,omitempty"`
	Permissions       *agentplugin.Permissions `json:"permissions,omitempty"`

	// 以下为服务端补充的展示/状态字段。
	SourceID                string                   `json:"source_id,omitempty"`
	SourceName              string                   `json:"source_name,omitempty"`
	ResolvedDownloadURL     string                   `json:"resolved_download_url,omitempty"`
	Installed               bool                     `json:"installed"`
	InstalledVersion        string                   `json:"installed_version,omitempty"`
	UpdateAvailable         bool                     `json:"update_available"`
	Compatible              bool                     `json:"compatible"`
	CompatibilityMessage    string                   `json:"compatibility_message,omitempty"`
	PermissionKeys          []string                 `json:"permission_keys,omitempty"`
	InstalledPermissions    *agentplugin.Permissions `json:"installed_permissions,omitempty"`
	InstalledPermissionKeys []string                 `json:"installed_permission_keys,omitempty"`
}

type pluginCatalogDoc struct {
	SchemaVersion int                  `json:"schema_version,omitempty"`
	Plugins       []pluginCatalogEntry `json:"plugins"`
}

var sha256HexRE = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func validPluginSourceURL(raw string, allowPrivate bool) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("目录地址不能为空")
	}
	if allowPrivate {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			return errors.New("目录地址必须是合法的 http/https 地址")
		}
		return nil
	}
	if err := safehttp.ValidPublicURL(raw); err != nil {
		return fmt.Errorf("目录地址不允许：%w", err)
	}
	return nil
}

func resolvePluginURL(baseURL, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", errors.New("缺少下载地址")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		return "", errors.New("目录地址格式错误")
	}
	target, err := base.Parse(ref)
	if err != nil {
		return "", errors.New("下载地址格式错误")
	}
	if target.Scheme != "http" && target.Scheme != "https" {
		return "", errors.New("下载地址仅支持 http/https")
	}
	return target.String(), nil
}

func validateCatalogEntry(e *pluginCatalogEntry) error {
	e.Name = strings.TrimSpace(e.Name)
	if !agentplugin.ValidName(e.Name) {
		return fmt.Errorf("目录条目名称不合法：%q", e.Name)
	}
	if strings.TrimSpace(e.Version) == "" || len(e.Version) > 32 {
		return fmt.Errorf("插件 %s 缺少合法版本号", e.Name)
	}
	if len([]rune(e.Description)) > 1024 {
		return fmt.Errorf("插件 %s 描述过长", e.Name)
	}
	e.Checksum = normalizeChecksum(e.Checksum)
	if !sha256HexRE.MatchString(e.Checksum) {
		return fmt.Errorf("插件 %s 缺少合法 checksum（sha256:<64位十六进制>）", e.Name)
	}
	if strings.TrimSpace(e.DownloadURL) == "" {
		return fmt.Errorf("插件 %s 缺少 download_url", e.Name)
	}
	if e.CompatibleVersion != "" {
		if err := validateVersionConstraint(e.CompatibleVersion); err != nil {
			return fmt.Errorf("插件 %s 的 compatible_version 不合法：%v", e.Name, err)
		}
	}
	return nil
}

func parseCatalogBytes(raw []byte, sourceURL string) ([]pluginCatalogEntry, error) {
	var doc pluginCatalogDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("目录不是合法 JSON：%w", err)
	}
	if len(doc.Plugins) == 0 {
		return []pluginCatalogEntry{}, nil
	}
	if len(doc.Plugins) > 200 {
		return nil, errors.New("目录条目超过 200 个上限")
	}
	seen := map[string]bool{}
	out := make([]pluginCatalogEntry, 0, len(doc.Plugins))
	for i := range doc.Plugins {
		e := doc.Plugins[i]
		if err := validateCatalogEntry(&e); err != nil {
			return nil, err
		}
		if seen[e.Name] {
			return nil, fmt.Errorf("目录里重复出现插件 %s", e.Name)
		}
		seen[e.Name] = true
		resolved, err := resolvePluginURL(sourceURL, e.DownloadURL)
		if err != nil {
			return nil, fmt.Errorf("插件 %s：%v", e.Name, err)
		}
		e.ResolvedDownloadURL = resolved
		e.Signature = strings.TrimSpace(e.Signature)
		out = append(out, e)
	}
	return out, nil
}

func (a *API) pluginMarketClient() *http.Client {
	if a != nil && a.pluginMarketHTTP != nil {
		return a.pluginMarketHTTP
	}
	return safehttp.NewClient(15 * time.Second)
}

func (a *API) fetchPluginMarketURL(rawURL string, limit int64) ([]byte, error) {
	rawURL = strings.TrimSpace(rawURL)
	if a == nil || a.pluginMarketHTTP == nil {
		if err := safehttp.ValidPublicURL(rawURL); err != nil {
			return nil, fmt.Errorf("地址不允许：%w", err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, errors.New("地址格式错误")
	}
	req.Header.Set("User-Agent", "badseed/"+version.Version)
	req.Header.Set("Accept", "application/json, application/zip, application/octet-stream;q=0.8, */*;q=0.5")
	resp, err := a.pluginMarketClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("拉取失败：%v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("远端返回 HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("读取远端内容失败：%v", err)
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("远端内容超过 %d KB 上限", limit/1024)
	}
	return raw, nil
}

func (a *API) fetchPluginCatalog(source pluginMarketSource) ([]pluginCatalogEntry, error) {
	raw, err := a.fetchPluginMarketURL(source.URL, 512<<10)
	if err != nil {
		return nil, err
	}
	return parseCatalogBytes(raw, source.URL)
}

func verifyPluginPackageSignature(data []byte, signature, publicKey string) (bool, error) {
	publicKey = strings.TrimSpace(publicKey)
	signature = strings.TrimSpace(signature)
	if publicKey == "" {
		if signature != "" {
			return false, errors.New("目录源未配置公钥，无法校验条目签名")
		}
		return false, nil
	}
	if signature == "" {
		return false, errors.New("目录源已配置公钥，但条目缺少 signature")
	}
	pub, err := base64.StdEncoding.DecodeString(publicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return false, errors.New("目录源公钥不是合法的 Ed25519 公钥（base64，32 字节）")
	}
	sig, err := base64.StdEncoding.DecodeString(signature)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return false, errors.New("条目签名不是合法的 Ed25519 签名（base64，64 字节）")
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), data, sig) {
		return false, errors.New("插件包签名校验失败，已拒绝安装")
	}
	return true, nil
}

func normalizeSemver(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("版本号为空")
	}
	if !strings.HasPrefix(s, "v") {
		s = "v" + s
	}
	c := semver.Canonical(s)
	if c == "" {
		return "", errors.New("版本号需要符合语义化版本（如 1.2.3 或 v1.2.3-beta.1）")
	}
	return c, nil
}

func compareVersions(a, b string) int {
	va, ea := normalizeSemver(a)
	vb, eb := normalizeSemver(b)
	if ea != nil || eb != nil {
		return strings.Compare(strings.TrimSpace(a), strings.TrimSpace(b))
	}
	return semver.Compare(va, vb)
}

// bareVersionConstraintRE 匹配历史兼容写法：只有版本号、没有运算符时按最低版本（>=）处理。
var bareVersionConstraintRE = regexp.MustCompile(`^[vV]?[0-9]+(?:\.[0-9]+){0,2}(?:[-+][0-9A-Za-z.-]+)?$`)

// normalizeConstraint 把 compatible_version 规整为 Masterminds/semver 可解析的约束：
// 支持 >=1.0 <2.0、>=1.0 || <0.9、~1.2、^1.2、1.2.x 等完整语义，同时保留旧写法 1.16.0 表示 >=1.16.0。
func normalizeConstraint(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("版本约束为空")
	}
	if bareVersionConstraintRE.MatchString(s) {
		s = ">=" + s
	}
	if _, err := msemver.NewConstraint(s); err != nil {
		return "", err
	}
	return s, nil
}

// validateVersionConstraint 校验目录条目里的 compatible_version 是否能被正确解析。
func validateVersionConstraint(raw string) error {
	_, err := normalizeConstraint(raw)
	return err
}

// pluginCompatible 用 Masterminds/semver 完整约束语法判断当前 Badseed 版本是否满足插件要求。
func pluginCompatible(constraint, current string) (bool, string) {
	constraint = strings.TrimSpace(constraint)
	if constraint == "" || constraint == "*" {
		return true, ""
	}
	norm, err := normalizeConstraint(constraint)
	if err != nil {
		return false, fmt.Sprintf("版本约束不合法：%s", constraint)
	}
	c, err := msemver.NewConstraint(norm)
	if err != nil {
		return false, fmt.Sprintf("版本约束不合法：%s", constraint)
	}
	cur, err := msemver.NewVersion(strings.TrimSpace(current))
	if err != nil {
		return false, fmt.Sprintf("当前版本号不合法：%s", current)
	}
	if c.Check(cur) {
		return true, ""
	}
	return false, fmt.Sprintf("需要 Badseed %s 当前版本 %s", constraint, current)
}

type pluginSourceView struct {
	pluginMarketSource
	PublicKeySet bool   `json:"public_key_set"`
	Error        string `json:"error,omitempty"`
	PluginCount  int    `json:"plugin_count"`
}

type pluginInstalledView struct {
	Name           string                  `json:"name"`
	Title          string                  `json:"title"`
	Tagline        string                  `json:"tagline,omitempty"`
	Version        string                  `json:"version"`
	SourceID       string                  `json:"source_id,omitempty"`
	SourceName     string                  `json:"source_name,omitempty"`
	Checksum       string                  `json:"checksum,omitempty"`
	Permissions    agentplugin.Permissions `json:"permissions"`
	PermissionKeys []string                `json:"permission_keys"`
	InstalledAt    int64                   `json:"installed_at,omitempty"`
	UpdatedAt      int64                   `json:"updated_at,omitempty"`
}

func (a *API) handlePluginMarket(w http.ResponseWriter, r *http.Request, u store.User) {
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)
	state := loadPluginMarketState(root)
	localPkgs := map[string]customPluginPackage{}
	if list, _ := os.ReadDir(customPluginsDir(root)); len(list) > 0 {
		for _, ent := range list {
			if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
				continue
			}
			if pkg, err := loadCustomPlugin(root, ent.Name()); err == nil {
				localPkgs[ent.Name()] = pkg
			}
		}
	}
	sources := make([]pluginSourceView, 0, len(state.Sources))
	entries := []pluginCatalogEntry{}
	errorsList := []string{}
	for _, src := range state.Sources {
		sv := pluginSourceView{pluginMarketSource: src, PublicKeySet: strings.TrimSpace(src.PublicKey) != ""}
		cat, err := a.fetchPluginCatalog(src)
		if err != nil {
			sv.Error = err.Error()
			errorsList = append(errorsList, fmt.Sprintf("%s：%v", src.Name, err))
			sources = append(sources, sv)
			continue
		}
		sv.PluginCount = len(cat)
		sources = append(sources, sv)
		for _, entry := range cat {
			entry.SourceID = src.ID
			entry.SourceName = src.Name
			compat, reason := pluginCompatible(entry.CompatibleVersion, version.Version)
			entry.Compatible = compat
			entry.CompatibilityMessage = reason
			if entry.Permissions != nil {
				entry.PermissionKeys = permissionLabels(effectiveFromDeclared(entry.Permissions, agentplugin.Permissions{}))
			}
			if rec, ok := state.Installed[entry.Name]; ok {
				if _, exists := localPkgs[entry.Name]; exists {
					entry.Installed = true
					entry.InstalledVersion = rec.Version
					if entry.InstalledVersion == "" {
						entry.InstalledVersion = localPkgs[entry.Name].Manifest.Version
					}
					entry.UpdateAvailable = compareVersions(entry.Version, entry.InstalledVersion) > 0
					perms := rec.Permissions
					if perms.Empty() {
						perms = localPkgs[entry.Name].Effective
					}
					entry.InstalledPermissions = &perms
					entry.InstalledPermissionKeys = permissionLabels(perms)
				}
			}
			entries = append(entries, entry)
		}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].SourceName != entries[j].SourceName {
			return entries[i].SourceName < entries[j].SourceName
		}
		return entries[i].Name < entries[j].Name
	})
	installed := make([]pluginInstalledView, 0, len(localPkgs))
	for name, pkg := range localPkgs {
		man := customPluginManifest(pkg)
		rec := state.Installed[name]
		perms := pkg.Effective
		if !rec.Permissions.Empty() {
			perms = rec.Permissions
		}
		versionStr := rec.Version
		if versionStr == "" {
			versionStr = pkg.Manifest.Version
		}
		installed = append(installed, pluginInstalledView{
			Name: name, Title: man.Name, Tagline: man.Tagline, Version: versionStr,
			SourceID: rec.SourceID, SourceName: rec.SourceName, Checksum: rec.Checksum,
			Permissions: perms, PermissionKeys: permissionLabels(perms),
			InstalledAt: rec.InstalledAt, UpdatedAt: rec.UpdatedAt,
		})
	}
	sort.Slice(installed, func(i, j int) bool { return installed[i].Name < installed[j].Name })
	writeJSON(w, 200, map[string]any{
		"sources": sources, "plugins": entries, "installed": installed,
		"errors": errorsList, "server_version": version.Version,
	})
}

func (a *API) handleAddPluginSource(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Name      string `json:"name"`
		URL       string `json:"url"`
		PublicKey string `json:"public_key"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	rawURL := strings.TrimSpace(in.URL)
	if err := validPluginSourceURL(rawURL, a.pluginMarketHTTP != nil); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if u, err := url.Parse(rawURL); err == nil && strings.TrimSpace(in.Name) == "" {
		in.Name = u.Host
	}
	in.Name = strings.TrimSpace(in.Name)
	if len([]rune(in.Name)) > 40 {
		writeErr(w, 400, "目录名称最多 40 个字")
		return
	}
	if in.Name == "" {
		in.Name = "插件目录"
	}
	publicKey := strings.TrimSpace(in.PublicKey)
	if publicKey != "" {
		key, err := base64.StdEncoding.DecodeString(publicKey)
		if err != nil || len(key) != ed25519.PublicKeySize {
			writeErr(w, 400, "公钥需要是 base64 编码的 Ed25519 公钥（32 字节）")
			return
		}
	}
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)
	state := loadPluginMarketState(root)
	if len(state.Sources) >= 8 {
		writeErr(w, 400, "最多添加 8 个插件目录源")
		return
	}
	for _, src := range state.Sources {
		if strings.TrimRight(strings.TrimSpace(src.URL), "/") == strings.TrimRight(rawURL, "/") {
			writeErr(w, 409, "这个目录源已经添加过了")
			return
		}
	}
	src := pluginMarketSource{
		ID: "src_" + store.NewID()[:10], Name: in.Name, URL: rawURL, PublicKey: publicKey, AddedAt: time.Now().Unix(),
	}
	state.Sources = append(state.Sources, src)
	if err := savePluginMarketState(root, state); err != nil {
		writeErr(w, 500, "保存目录源失败："+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "source": pluginSourceView{pluginMarketSource: src, PublicKeySet: publicKey != ""}})
}

func (a *API) handleDeletePluginSource(w http.ResponseWriter, r *http.Request, u store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	root := workspace.Root(a.cfg.DataDir, u.ID)
	state := loadPluginMarketState(root)
	next := state.Sources[:0]
	found := false
	for _, src := range state.Sources {
		if src.ID == id {
			found = true
			continue
		}
		next = append(next, src)
	}
	if !found {
		writeErr(w, 404, "目录源不存在")
		return
	}
	state.Sources = next
	if err := savePluginMarketState(root, state); err != nil {
		writeErr(w, 500, "保存目录源失败："+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "installed_kept": true})
}

func (a *API) handleInstallMarketPlugin(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		SourceID           string `json:"source_id"`
		Name               string `json:"name"`
		ConfirmPermissions bool   `json:"confirm_permissions"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	in.SourceID = strings.TrimSpace(in.SourceID)
	in.Name = strings.TrimSpace(in.Name)
	if in.SourceID == "" || in.Name == "" {
		writeErr(w, 400, "缺少 source_id 或插件名称")
		return
	}
	if !agentplugin.ValidName(in.Name) {
		writeErr(w, 400, "插件名称不合法")
		return
	}
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)
	state := loadPluginMarketState(root)
	var source *pluginMarketSource
	for i := range state.Sources {
		if state.Sources[i].ID == in.SourceID {
			source = &state.Sources[i]
			break
		}
	}
	if source == nil {
		writeErr(w, 404, "目录源不存在或已移除")
		return
	}
	catalog, err := a.fetchPluginCatalog(*source)
	if err != nil {
		writeErr(w, 502, "读取插件目录失败："+err.Error())
		return
	}
	var entry *pluginCatalogEntry
	for i := range catalog {
		if catalog[i].Name == in.Name {
			entry = &catalog[i]
			break
		}
	}
	if entry == nil {
		writeErr(w, 404, "目录中没有这个插件，可能已下架")
		return
	}
	if ok, reason := pluginCompatible(entry.CompatibleVersion, version.Version); !ok {
		writeErr(w, 400, "插件与当前版本不兼容："+reason)
		return
	}
	data, err := a.fetchPluginMarketURL(entry.ResolvedDownloadURL, maxPluginZipBytes)
	if err != nil {
		writeErr(w, 502, "下载插件包失败："+err.Error())
		return
	}
	actual := sha256Checksum(data)
	if actual != entry.Checksum {
		writeErr(w, 400, "插件包 checksum 校验失败，可能已被篡改："+actual)
		return
	}
	signatureOK, err := verifyPluginPackageSignature(data, entry.Signature, source.PublicKey)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	pkg, err := parsePluginZip(data)
	if err != nil {
		writeErr(w, 400, "插件包校验失败："+err.Error())
		return
	}
	if pkg.Manifest.Name != entry.Name {
		writeErr(w, 400, fmt.Sprintf("插件包标识 %s 与目录条目 %s 不一致", pkg.Manifest.Name, entry.Name))
		return
	}
	if strings.TrimSpace(entry.Version) != "" && pkg.Manifest.Version != entry.Version {
		writeErr(w, 400, fmt.Sprintf("插件包版本 %s 与目录条目 %s 不一致", pkg.Manifest.Version, entry.Version))
		return
	}
	prev := state.Installed[in.Name]
	oldEffective := agentplugin.Permissions{}
	prevPkg, prevExists := loadCustomPlugin(root, in.Name)
	if prevExists == nil {
		oldEffective = prevPkg.Effective
	} else if !prev.Permissions.Empty() {
		oldEffective = prev.Permissions
	}
	added := agentplugin.AddedKeys(oldEffective, pkg.Effective)
	removed := agentplugin.RemovedKeys(oldEffective, pkg.Effective)
	sameVersion := prev.Permissions == pkg.Effective && prev.Version == pkg.Manifest.Version && prev.Checksum == actual
	if prevExists == nil && sameVersion {
		writeErr(w, 400, "已安装相同版本，无需重复安装")
		return
	}
	needsConfirm := !in.ConfirmPermissions && (len(added) > 0 || (prevExists == nil && !prev.Permissions.Empty()) || (prevExists == nil && (prev.Version != pkg.Manifest.Version || prev.Checksum != actual)))
	if needsConfirm {
		writeJSON(w, 409, map[string]any{
			"error":                        "安装或升级前请确认插件权限",
			"code":                         "permission_confirmation_required",
			"confirm_permissions_required": true,
			"added_permissions":            added,
			"removed_permissions":          removed,
			"permission_change": map[string]any{
				"added": added, "removed": removed,
				"added_keys": added, "removed_keys": removed,
				"added_labels": permissionLabelsByKeys(added), "removed_labels": permissionLabelsByKeys(removed),
				"previous": permissionLabels(oldEffective), "next": permissionLabels(pkg.Effective),
			},
			"version": pkg.Manifest.Version, "previous_version": prev.Version,
		})
		return
	}
	loaded, err := a.installParsedPlugin(root, pkg)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	now := time.Now().Unix()
	rec := pluginInstallRecord{
		Name: pkg.Manifest.Name, Version: pkg.Manifest.Version, SourceID: source.ID, SourceName: source.Name,
		Checksum: actual, Permissions: pkg.Effective, PermissionKeys: permissionLabels(pkg.Effective),
		InstalledAt: prev.InstalledAt, UpdatedAt: now,
	}
	if rec.InstalledAt == 0 {
		rec.InstalledAt = now
	}
	state.Installed[in.Name] = rec
	if err := savePluginMarketState(root, state); err != nil {
		writeErr(w, 500, "插件已安装但保存来源记录失败："+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok": true, "plugin": customPluginDetail(loaded), "updated": prevExists == nil,
		"previous_version": prev.Version, "version": pkg.Manifest.Version,
		"checksum": actual, "signature_verified": signatureOK,
		"permission_change": map[string]any{
			"added": added, "removed": removed,
			"added_labels": permissionLabelsByKeys(added), "removed_labels": permissionLabelsByKeys(removed),
			"previous": permissionLabels(oldEffective), "next": permissionLabels(pkg.Effective),
		},
	})
}

func permissionLabelsByKeys(keys []string) []string {
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, agentplugin.PermissionLabel(k))
	}
	return out
}
