package api

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"badseed.local/internal/safehttp"
	"badseed.local/internal/search"
	"badseed.local/internal/store"
)

var watchClient = safehttp.NewClient(15 * time.Second)

// ---------- 订阅与监控：RSS 更新 / 网页变化 ----------

func (a *API) handleListWatches(w http.ResponseWriter, r *http.Request, u store.User) {
	ws, _ := a.st.ListWatches(u.ID)
	writeJSON(w, 200, map[string]any{"watches": ws, "mail_configured": a.mailReady()})
}

func (a *API) handleAddWatch(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Kind, Label, URL string
		Keyword          string
		Email            bool
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	raw := strings.TrimSpace(in.URL)
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		writeErr(w, 400, "请填 http:// 或 https:// 开头的地址")
		return
	}
	pu, err := url.Parse(raw)
	if err != nil || pu.Host == "" {
		writeErr(w, 400, "地址格式不对")
		return
	}
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind != "rss" && kind != "page" {
		l := strings.ToLower(raw)
		if strings.Contains(l, "rss") || strings.Contains(l, "feed") || strings.Contains(l, "atom") || strings.HasSuffix(l, ".xml") {
			kind = "rss"
		} else {
			kind = "page"
		}
	}
	label := strings.TrimSpace(in.Label)
	if label == "" {
		label = pu.Host
	}
	if len([]rune(label)) > 40 {
		label = string([]rune(label)[:40])
	}
	kw := strings.TrimSpace(in.Keyword)
	if len([]rune(kw)) > 40 {
		kw = string([]rune(kw)[:40])
	}
	wch, err := a.st.AddWatch(u.ID, kind, label, raw, kw, in.Email)
	if err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	// 立即做一次基线抓取，这样用户能确认地址可用，也不会在首轮误报
	go a.checkOneWatch(wch)
	writeJSON(w, 200, map[string]any{"watch": wch})
}

func (a *API) handleDeleteWatch(w http.ResponseWriter, r *http.Request, u store.User) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	_ = a.st.DeleteWatch(u.ID, id)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) checkWatches() {
	for _, wch := range a.st.AllWatches() {
		a.checkOneWatch(wch)
	}
}

func (a *API) checkOneWatch(wch store.Watch) {
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	defer cancel()
	label := wch.Label
	if label == "" {
		label = wch.URL
	}
	switch wch.Kind {
	case "rss":
		fp, title, err := fetchFeed(ctx, wch.URL)
		if err != nil {
			_ = a.st.UpdateWatch(wch.ID, wch.LastValue, wch.LastSeen)
			return
		}
		seen := wch.LastSeen
		if wch.LastValue != "" && wch.LastValue != fp && title != "" {
			a.notifyUser(wch.UserID, fmt.Sprintf("订阅更新 · %s：%s", label, title), wch.Email)
			a.dispatchWatchTrigger(wch, "订阅更新："+title)
			seen = title
		} else if seen == "" && title != "" {
			seen = "最新：" + title
		}
		_ = a.st.UpdateWatch(wch.ID, fp, seen)
	default:
		txt, err := search.FetchPage(ctx, wch.URL, 20000)
		if err != nil || strings.TrimSpace(txt) == "" {
			_ = a.st.UpdateWatch(wch.ID, wch.LastValue, wch.LastSeen)
			return
		}
		sum := sha1.Sum([]byte(txt))
		h := hex.EncodeToString(sum[:])
		prevH := strings.Split(wch.LastValue, "|")[0]
		kw := strings.TrimSpace(wch.Keyword)
		hasKW := kw != "" && strings.Contains(txt, kw)
		val := h
		if kw != "" {
			if hasKW {
				val = h + "|kw=1"
			} else {
				val = h + "|kw=0"
			}
		}
		seen := wch.LastSeen
		changed := wch.LastValue != "" && prevH != h
		if changed && kw == "" {
			a.notifyUser(wch.UserID, fmt.Sprintf("网页有变化 · %s", label), wch.Email)
			a.dispatchWatchTrigger(wch, "检测到网页内容发生变化")
			seen = "检测到变化：" + time.Now().Format("01-02 15:04")
		} else if changed && kw != "" && hasKW && !strings.Contains(wch.LastValue, "|kw=1") {
			a.notifyUser(wch.UserID, fmt.Sprintf("网页出现关键词「%s」 · %s", kw, label), wch.Email)
			a.dispatchWatchTrigger(wch, "网页出现关键词「"+kw+"」")
			seen = "出现关键词：" + kw + " · " + time.Now().Format("01-02 15:04")
		} else if seen == "" {
			if kw != "" && hasKW {
				seen = "已记录基线（当前已包含关键词「" + kw + "」）"
			} else if kw != "" {
				seen = "已记录基线（等待关键词「" + kw + "」）"
			} else {
				seen = "已记录基线：" + time.Now().Format("01-02 15:04")
			}
		}
		_ = a.st.UpdateWatch(wch.ID, val, seen)
	}
}

type rssFeed struct {
	Channel struct {
		Title string `xml:"title"`
		Items []struct {
			Title   string `xml:"title"`
			Link    string `xml:"link"`
			GUID    string `xml:"guid"`
			PubDate string `xml:"pubDate"`
		} `xml:"item"`
	} `xml:"channel"`
}

type atomFeed struct {
	Title   string `xml:"title"`
	Entries []struct {
		Title   string `xml:"title"`
		ID      string `xml:"id"`
		Link    string `xml:"link"`
		Updated string `xml:"updated"`
	} `xml:"entry"`
}

// fetchFeed 取 RSS 2.0 或 Atom，返回「最新一条」的指纹和标题。
func fetchFeed(ctx context.Context, feedURL string) (fp, title string, err error) {
	req, err := http.NewRequestWithContext(ctx, "GET", feedURL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; BadseedWatch/1.0)")
	resp, err := watchClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", "", err
	}
	var rf rssFeed
	if xml.Unmarshal(body, &rf) == nil && len(rf.Channel.Items) > 0 {
		it := rf.Channel.Items[0]
		key := it.GUID
		if key == "" {
			key = it.Link
		}
		if key == "" {
			key = it.Title
		}
		return key + "|" + it.Title, strings.TrimSpace(it.Title), nil
	}
	var af atomFeed
	if xml.Unmarshal(body, &af) == nil && len(af.Entries) > 0 {
		it := af.Entries[0]
		key := it.ID
		if key == "" {
			key = it.Link
		}
		if key == "" {
			key = it.Title
		}
		return key + "|" + it.Title, strings.TrimSpace(it.Title), nil
	}
	return "", "", fmt.Errorf("不是有效的 RSS/Atom 源")
}
