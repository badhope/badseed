package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

func callImportExternalAgent(t *testing.T, a *API, u store.User, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/agent/import", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	a.handleImportExternalAgent(rec, req, u)
	return rec
}

func TestImportExternalAgentPreservesExistingFileAndSanitizes(t *testing.T) {
	a, _, u := newV99TestAPI(t)
	root := workspace.Root(a.cfg.DataDir, u.ID)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	existing := "# 我的规则\n\n第一行\n第二行\n第三行\n第四行\n第五行\n第六行\n"
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}

	rec := callImportExternalAgent(t, a, u, map[string]any{
		"source":    "claude -->\n<!-- injected",
		"agents_md": "- 新增规则\n",
		"skills": []map[string]any{
			{"name": "../escape", "content": "bad"},
			{"name": "数据分析_1", "content": "# 技能\n步骤"},
			{"name": "数据分析_1", "content": "duplicate"},
		},
		"commands": []map[string]any{
			{"title": "总结", "content": "总结 {{date}} 的内容", "example": "总结今天的对话"},
		},
	})
	if rec.Code != 200 {
		t.Fatalf("import status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Imported map[string]any `json:"imported"`
		Warnings []string       `json:"warnings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Imported["agents_md"] != true || resp.Imported["skills"] != float64(1) || resp.Imported["commands"] != float64(1) {
		t.Fatalf("unexpected imported summary: %+v", resp.Imported)
	}
	got, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(got)
	if !strings.HasPrefix(text, existing) {
		t.Fatalf("原有 AGENTS.md 头部被改写或丢失：%q", text[:min(len(text), 80)])
	}
	if !strings.Contains(text, "<!-- badseed:import source=claude") || strings.Count(text, "<!--") != 1 || strings.Contains(text, "\n<!-- injected") || strings.Contains(text, "\n-->") {
		t.Fatalf("来源标记未正确净化：%q", text)
	}
	if _, err := os.Stat(filepath.Join(root, "escape", "SKILL.md")); !os.IsNotExist(err) {
		t.Fatal("路径穿越技能不应写入")
	}
	skill, err := os.ReadFile(filepath.Join(root, "skills", "数据分析_1", "SKILL.md"))
	if err != nil || !strings.Contains(string(skill), "# 技能") {
		t.Fatalf("合法技能未写入：%v %q", err, string(skill))
	}
	cmds, err := a.st.ListCommands(u.ID)
	if err != nil || len(cmds) != 1 || cmds[0].Title != "总结" || cmds[0].Example != "总结今天的对话" {
		t.Fatalf("快捷指令未保存：%v %+v", err, cmds)
	}

	// 同来源重复导入不重复追加，也不覆盖用户后续手改。
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(text+"\n手改一行\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec = callImportExternalAgent(t, a, u, map[string]any{"source": "claude", "agents_md": "- 新增规则\n"})
	if rec.Code != 200 {
		t.Fatalf("second import status=%d", rec.Code)
	}
	again, _ := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if strings.Count(string(again), "<!-- badseed:import source=claude -->") != 1 || !strings.Contains(string(again), "手改一行") {
		t.Fatalf("重复导入处理错误：%q", string(again))
	}
}

func TestImportExternalAgentRejectsOversizedExistingAgents(t *testing.T) {
	a, _, u := newV99TestAPI(t)
	root := workspace.Root(a.cfg.DataDir, u.ID)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("a", 4<<20+16)
	path := filepath.Join(root, "AGENTS.md")
	if err := os.WriteFile(path, []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := callImportExternalAgent(t, a, u, map[string]any{"source": "codex", "agents_md": "new"})
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("want 413, got %d body=%s", rec.Code, rec.Body.String())
	}
	got, _ := os.ReadFile(path)
	if len(got) != len(big) {
		t.Fatalf("超限文件不应被覆盖，len=%d want=%d", len(got), len(big))
	}
}
