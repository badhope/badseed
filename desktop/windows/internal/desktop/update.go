package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// DesktopReleasePrefix 是 Windows 桌面端 GitHub Release 标签前缀。
	DesktopReleasePrefix = "desktop-v"
	// DefaultReleasesAPI 是用于检查桌面端更新的 GitHub Releases 接口。
	DefaultReleasesAPI = "https://api.github.com/repos/badhope/badseed/releases?per_page=30"
	// DesktopAssetName 是发布包中 Windows x64 EXE 的文件名。
	DesktopAssetName = "BadseedDesktop-windows-amd64.exe"
)

// UpdateInfo 是检查更新后的结果。
type UpdateInfo struct {
	Current   string `json:"current"`
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
	Tag       string `json:"tag,omitempty"`
	URL       string `json:"url,omitempty"`
	AssetURL  string `json:"asset_url,omitempty"`
}

type releaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type releaseRecord struct {
	TagName    string         `json:"tag_name"`
	HTMLURL    string         `json:"html_url"`
	Draft      bool           `json:"draft"`
	Prerelease bool           `json:"prerelease"`
	Assets     []releaseAsset `json:"assets"`
}

var semverCore = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)`)

// ParseDesktopReleaseTag 从 desktop-vX.Y.Z 标签解析桌面端版本号。
func ParseDesktopReleaseTag(tag string) (string, bool) {
	tag = strings.TrimSpace(tag)
	if !strings.HasPrefix(tag, DesktopReleasePrefix) {
		return "", false
	}
	rest := strings.TrimPrefix(tag, DesktopReleasePrefix)
	return NormalizeVersion(rest)
}

// NormalizeVersion 规范化 vX.Y.Z / X.Y.Z 版本号（允许后缀，如 -beta）。
func NormalizeVersion(v string) (string, bool) {
	v = strings.TrimSpace(v)
	m := semverCore.FindStringSubmatch(v)
	if m == nil {
		return "", false
	}
	core := m[1] + "." + m[2] + "." + m[3]
	suffix := strings.TrimPrefix(v, m[0])
	if suffix != "" && !strings.HasPrefix(suffix, "-") && !strings.HasPrefix(suffix, "+") {
		return "", false
	}
	return core + suffix, true
}

// CompareVersions 比较两个版本号；返回 -1 / 0 / 1。仅比较主.次.修订，忽略后缀。
func CompareVersions(a, b string) int {
	am := semverCore.FindStringSubmatch(strings.TrimSpace(a))
	bm := semverCore.FindStringSubmatch(strings.TrimSpace(b))
	if am == nil || bm == nil {
		return strings.Compare(strings.TrimSpace(a), strings.TrimSpace(b))
	}
	for i := 1; i <= 3; i++ {
		av, _ := strconv.Atoi(am[i])
		bv, _ := strconv.Atoi(bm[i])
		if av < bv {
			return -1
		}
		if av > bv {
			return 1
		}
	}
	return 0
}

// CheckUpdate 查询 Releases 列表，找出最新的正式桌面端版本并与当前版本比较。
func CheckUpdate(ctx context.Context, client *http.Client, apiURL, current string) (UpdateInfo, error) {
	info := UpdateInfo{Current: current}
	if apiURL == "" {
		apiURL = DefaultReleasesAPI
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return info, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "BadseedDesktop/"+current)
	resp, err := client.Do(req)
	if err != nil {
		return info, fmt.Errorf("无法访问更新服务：%v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return info, fmt.Errorf("读取更新信息失败：%w", err)
	}
	if resp.StatusCode == http.StatusForbidden {
		return info, errors.New("GitHub API 返回 403（可能触发匿名调用限流），请稍后再试")
	}
	if resp.StatusCode != http.StatusOK {
		return info, fmt.Errorf("更新服务返回 HTTP %d", resp.StatusCode)
	}
	var releases []releaseRecord
	if err := json.Unmarshal(body, &releases); err != nil {
		return info, errors.New("更新服务返回了无法解析的内容")
	}
	var latest *releaseRecord
	var latestVer string
	for i := range releases {
		r := &releases[i]
		if r.Draft || r.Prerelease {
			continue
		}
		ver, ok := ParseDesktopReleaseTag(r.TagName)
		if !ok {
			continue
		}
		if latest == nil || CompareVersions(ver, latestVer) > 0 {
			latest, latestVer = r, ver
		}
	}
	if latest == nil {
		return info, nil
	}
	info.Version = latestVer
	info.Tag = latest.TagName
	info.URL = latest.HTMLURL
	for _, a := range latest.Assets {
		if strings.EqualFold(a.Name, DesktopAssetName) {
			info.AssetURL = a.BrowserDownloadURL
			break
		}
	}
	info.Available = CompareVersions(latestVer, current) > 0
	return info, nil
}
