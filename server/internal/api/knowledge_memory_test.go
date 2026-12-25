package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"badseed.local/internal/store"
)

func TestKnowledgeIndexLifecycleSearchRebuildAndBulk(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	for i := 0; i < 50; i++ {
		id := "f" + strconv.Itoa(i)
		_, err := st.AddFile(store.FileRow{
			ID: id, UserID: u.ID, Name: "资料" + strconv.Itoa(i) + ".md", Kind: "text", Size: 100, RelPath: "files/" + id + ".md",
			Text: "第 " + strconv.Itoa(i) + " 份资料：季度复盘里反复提到登录限流策略与数据备份方案。",
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	note, err := st.AddNote(u.ID, "登录限流笔记", "认证接口采用令牌桶限流，每个账号每分钟最多 20 次，并记录审计日志。", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	mem, err := st.AddMemoryMeta(u.ID, store.MemoryInput{Kind: "long", Text: "我偏好登录限流采用令牌桶策略，失败后冷却 5 分钟", Source: "manual"})
	if err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	a.handleKnowledgeIndexGet(rec, httptest.NewRequest("GET", "/api/knowledge/index", nil), u)
	if rec.Code != 200 {
		t.Fatalf("index status failed: %d %s", rec.Code, rec.Body.String())
	}
	var view struct {
		Status    store.KnowledgeIndexStatus `json:"status"`
		Embedding map[string]any             `json:"embedding"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Status.FilesTotal != 50 || view.Status.FilesIndexed != 50 || view.Status.NotesIndexed != 1 || view.Status.MemoriesIndexed != 1 || view.Status.Chunks < 50 {
		t.Fatalf("unexpected index status: %+v", view.Status)
	}
	if view.Embedding["enabled"] != false {
		t.Fatalf("embedding should default off: %+v", view.Embedding)
	}

	// 跨资料/笔记/记忆检索与融合分组
	rec = httptest.NewRecorder()
	a.handleKnowledgeSearch(rec, httptest.NewRequest("GET", "/api/knowledge/search?q=令牌桶&mode=keyword&types=file,note,memory&limit=8", nil), u)
	if rec.Code != 200 {
		t.Fatalf("search failed: %d %s", rec.Code, rec.Body.String())
	}
	var rep store.KnowledgeSearchReport
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Mode != "keyword" || len(rep.Results) < 2 {
		t.Fatalf("expected note + memory hits, got %+v", rep)
	}
	var sawNote, sawMemory bool
	for _, h := range rep.Results {
		if h.SourceType == "note" && h.NoteID == note.ID && strings.Contains(h.Snippet, "令牌桶") && h.Offset >= 0 {
			sawNote = true
		}
		if h.SourceType == "memory" && h.MemoryID == mem.ID && strings.Contains(h.Snippet, "令牌桶") {
			sawMemory = true
		}
	}
	if !sawNote || !sawMemory || len(rep.Groups["note"]) == 0 || len(rep.Groups["memory"]) == 0 {
		t.Fatalf("cross-source hits missing: sawNote=%v sawMemory=%v groups=%v", sawNote, sawMemory, rep.Groups)
	}

	// 删除文件/笔记后不残留命中
	unique, err := a.saveUserFile(u, "unique.txt", "", []byte("蓝鲸计划：这是一段只属于已删除文件的独特检索词。"))
	if err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	a.handleKnowledgeSearch(rec, httptest.NewRequest("GET", "/api/knowledge/search?q=蓝鲸计划&types=file", nil), u)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), unique.ID) {
		t.Fatalf("unique file should be searchable: %d %s", rec.Code, rec.Body.String())
	}
	if err := st.DeleteFile(u.ID, unique.ID); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	a.handleKnowledgeSearch(rec, httptest.NewRequest("GET", "/api/knowledge/search?q=蓝鲸计划&types=file", nil), u)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), unique.ID) {
		t.Fatalf("deleted file still hit: %s", rec.Body.String())
	}
	if err := st.DeleteNote(u.ID, note.ID); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	a.handleKnowledgeSearch(rec, httptest.NewRequest("GET", "/api/knowledge/search?q=令牌桶&types=note", nil), u)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), `"source_type":"note"`) {
		t.Fatalf("deleted note still hit: %s", rec.Body.String())
	}

	// 分块配置与重建
	longText := strings.Repeat("知识管理段落需要被拆分以便精确引用。", 40)
	if _, err := a.saveUserFile(u, "long.md", "", []byte(longText)); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	req := httptest.NewRequest("PUT", "/api/knowledge/index", bytes.NewBufferString(`{"chunk_size":300}`))
	req.Header.Set("Content-Type", "application/json")
	a.handleKnowledgeIndexPut(rec, req, u)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"chunk_size":300`) {
		t.Fatalf("chunk size update failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	a.handleKnowledgeIndexRebuild(rec, httptest.NewRequest("POST", "/api/knowledge/index/rebuild", nil), u)
	if rec.Code != 200 {
		t.Fatalf("rebuild failed: %d %s", rec.Code, rec.Body.String())
	}
	// 长文尾部关键词应能定位到 >0 的字符偏移
	tailText := longText + "【尾部定位词：星海灯塔】"
	if _, err := a.saveUserFile(u, "long-tail.md", "", []byte(tailText)); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	a.handleKnowledgeSearch(rec, httptest.NewRequest("GET", "/api/knowledge/search?q=星海灯塔&types=file", nil), u)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"offset":`) {
		t.Fatalf("tail search failed: %d %s", rec.Code, rec.Body.String())
	}
	var tailRep store.KnowledgeSearchReport
	_ = json.Unmarshal(rec.Body.Bytes(), &tailRep)
	if len(tailRep.Results) == 0 || tailRep.Results[0].Offset <= 0 {
		t.Fatalf("expected precise non-zero offset, got %+v", tailRep.Results)
	}

	// HTML 兜底抽取与批量整理/删除
	htmlFile, err := a.saveUserFile(u, "page.html", "", []byte("<html><head><style>x{}</style></head><body><h1>海风观测</h1><script>evil()</script><p>潮汐数据与灯塔记录</p></body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	if htmlFile.TextLen == 0 || strings.Contains(htmlFile.Text, "<h1>") || strings.Contains(htmlFile.Text, "evil") {
		t.Fatalf("html fallback extraction failed: %q", htmlFile.Text)
	}
	f1, _ := a.saveUserFile(u, "批量一.txt", "", []byte("批量整理一"))
	f2, _ := a.saveUserFile(u, "批量二.txt", "", []byte("批量整理二"))
	rec = httptest.NewRecorder()
	bulkBody := `{"ids":["` + f1.ID + `","` + f2.ID + `"],"action":"meta","folder":"归档/项目","tags":"重点,待读","tags_mode":"append"}`
	req = httptest.NewRequest("POST", "/api/files/bulk", bytes.NewBufferString(bulkBody))
	req.Header.Set("Content-Type", "application/json")
	a.handleBulkFiles(rec, req, u)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"updated":2`) {
		t.Fatalf("bulk meta failed: %d %s", rec.Code, rec.Body.String())
	}
	got1, _ := st.GetFile(u.ID, f1.ID)
	if got1.Folder != "归档/项目" || got1.Tags != "重点,待读" {
		t.Fatalf("bulk meta not saved: %+v", got1)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/files/bulk", bytes.NewBufferString(`{"ids":["`+f1.ID+`","`+f2.ID+`"],"action":"delete"}`))
	req.Header.Set("Content-Type", "application/json")
	a.handleBulkFiles(rec, req, u)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"deleted":2`) {
		t.Fatalf("bulk delete failed: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := st.GetFile(u.ID, f1.ID); err == nil {
		t.Fatal("bulk deleted file still exists")
	}
}

func TestKnowledgeHybridEmbeddingAndFallback(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	embSrv, _, embFail := newFakeEmbeddingServer(t)
	um, err := st.AddUserModel(store.UserModel{UserID: u.ID, Name: "embedding", BaseURL: embSrv.URL + "/v1", Key: "sk-test-key", Model: "chat"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetCodeSearchSettings(store.CodeSearchSettings{UserID: u.ID, Enabled: true, UserModelID: um.ID, EmbeddingModel: "fake-embed"}); err != nil {
		t.Fatal(err)
	}
	loginFile, err := a.saveUserFile(u, "login.txt", "", []byte("Strict login rate limit protects the endpoint."))
	if err != nil {
		t.Fatal(err)
	}
	orderFile, err := a.saveUserFile(u, "order.txt", "", []byte("订单服务会在创建订单时保存客户地址与发货信息。"))
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/knowledge/embed", bytes.NewBufferString(`{"limit":64}`))
	req.Header.Set("Content-Type", "application/json")
	a.handleKnowledgeEmbed(rec, req, u)
	if rec.Code != 200 {
		t.Fatalf("knowledge embed failed: %d %s", rec.Code, rec.Body.String())
	}
	var embOut struct {
		OK     bool                       `json:"ok"`
		Report store.KnowledgeEmbedReport `json:"report"`
		Index  map[string]any             `json:"index"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &embOut); err != nil || !embOut.OK || embOut.Report.Embedded < 2 || embOut.Report.Pending != 0 {
		t.Fatalf("unexpected embed report: %s err=%v", rec.Body.String(), err)
	}
	// 查询「登录」在 login.txt 正文中没有中文关键词，但向量维度一致，应通过混合检索命中。
	rec = httptest.NewRecorder()
	a.handleKnowledgeSearch(rec, httptest.NewRequest("GET", "/api/knowledge/search?q=登录&mode=hybrid&types=file&limit=4", nil), u)
	if rec.Code != 200 {
		t.Fatalf("hybrid search failed: %d %s", rec.Code, rec.Body.String())
	}
	var rep store.KnowledgeSearchReport
	_ = json.Unmarshal(rec.Body.Bytes(), &rep)
	if rep.Mode != "hybrid" || len(rep.Results) == 0 || rep.Results[0].FileID != loginFile.ID {
		t.Fatalf("hybrid search should hit login file via vector: %+v", rep)
	}
	if rep.Results[0].Source != "vector" && rep.Results[0].Source != "hybrid" {
		t.Fatalf("expected vector/hybrid source, got %+v", rep.Results[0])
	}

	// embedding 上游失败时自动退回关键词检索，不阻塞搜索。
	embFail.Store(true)
	rec = httptest.NewRecorder()
	a.handleKnowledgeSearch(rec, httptest.NewRequest("GET", "/api/knowledge/search?q=订单&mode=hybrid&types=file&limit=4", nil), u)
	if rec.Code != 200 {
		t.Fatalf("fallback search failed: %d %s", rec.Code, rec.Body.String())
	}
	rep = store.KnowledgeSearchReport{}
	_ = json.Unmarshal(rec.Body.Bytes(), &rep)
	if rep.Mode != "keyword" || !strings.Contains(rep.Warning, "向量查询失败") || len(rep.Results) == 0 || rep.Results[0].FileID != orderFile.ID {
		t.Fatalf("expected keyword fallback with warning, got %+v", rep)
	}
}

func TestMemoryGovernanceSourcesVersionsAndProjectIsolation(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	projA, err := st.CreateProject(u.ID, "项目甲")
	if err != nil {
		t.Fatal(err)
	}
	projB, err := st.CreateProject(u.ID, "项目乙")
	if err != nil {
		t.Fatal(err)
	}
	srcFile, err := a.saveUserFile(u, "来源资料.md", "", []byte("项目甲启动会资料"))
	if err != nil {
		t.Fatal(err)
	}
	globalMem, err := st.AddMemoryMeta(u.ID, store.MemoryInput{Kind: "long", Text: "我偏好结构化、简洁的回答", Source: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	memA, err := st.AddMemoryMeta(u.ID, store.MemoryInput{
		Kind: "long", Text: "项目甲的部署窗口固定在每周三晚上", Source: "auto", ProjectID: projA.ID,
		Confidence: 0.75, SourceSessionID: "sess-a", SourceMessageID: 12,
		SourceLabel: "对话《甲项目启动会》", SourceFileID: srcFile.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	memB, err := st.AddMemoryMeta(u.ID, store.MemoryInput{Kind: "long", Text: "项目乙偏好蓝色主题", Source: "manual", ProjectID: projB.ID})
	if err != nil {
		t.Fatal(err)
	}

	// 项目提示注入：项目甲包含全局 + 甲，不包含乙；全局会话只有全局。
	promptA, _ := st.MemoryForPromptWithQueryScoped(u.ID, "部署偏好", projA.ID)
	if !strings.Contains(promptA, globalMem.Text) || !strings.Contains(promptA, memA.Text) || strings.Contains(promptA, memB.Text) {
		t.Fatalf("project prompt isolation failed: %s", promptA)
	}
	promptGlobal, _ := st.MemoryForPromptWithQueryScoped(u.ID, "偏好", "")
	if !strings.Contains(promptGlobal, globalMem.Text) || strings.Contains(promptGlobal, memA.Text) || strings.Contains(promptGlobal, memB.Text) {
		t.Fatalf("global prompt isolation failed: %s", promptGlobal)
	}

	// GET /api/memory?project_id=甲 只返回甲项目条目，并带出来源文件名
	rec := httptest.NewRecorder()
	a.handleGetMemory(rec, httptest.NewRequest("GET", "/api/memory?project_id="+projA.ID, nil), u)
	if rec.Code != 200 {
		t.Fatalf("get memory failed: %d %s", rec.Code, rec.Body.String())
	}
	var memView struct {
		Items      []store.Memory               `json:"items"`
		Duplicates []store.MemoryDuplicateGroup `json:"duplicates"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &memView); err != nil {
		t.Fatal(err)
	}
	if len(memView.Items) != 1 || memView.Items[0].ID != memA.ID || memView.Items[0].SourceFileName != "来源资料.md" || memView.Items[0].SourceSessionID != "sess-a" {
		t.Fatalf("project scope/source view unexpected: %+v", memView.Items)
	}

	// 重复合并建议与合并
	dupA, err := st.AddMemoryMeta(u.ID, store.MemoryInput{Kind: "long", Text: "项目甲的部署窗口固定在每周三晚上。", Source: "manual", ProjectID: projA.ID})
	if err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	a.handleGetMemory(rec, httptest.NewRequest("GET", "/api/memory?project_id="+projA.ID, nil), u)
	memView = struct {
		Items      []store.Memory               `json:"items"`
		Duplicates []store.MemoryDuplicateGroup `json:"duplicates"`
	}{}
	_ = json.Unmarshal(rec.Body.Bytes(), &memView)
	if len(memView.Duplicates) == 0 || len(memView.Duplicates[0].IDs) < 2 {
		t.Fatalf("duplicate suggestions missing: %s", rec.Body.String())
	}
	mergeBody, _ := json.Marshal(map[string]any{"ids": []int64{memA.ID, dupA.ID}, "text": "项目甲部署窗口固定在每周三晚"})
	rec = httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/memory/merge", bytes.NewReader(mergeBody))
	req.Header.Set("Content-Type", "application/json")
	a.handleMergeMemories(rec, req, u)
	if rec.Code != 200 {
		t.Fatalf("merge failed: %d %s", rec.Code, rec.Body.String())
	}
	merged, _ := st.GetMemory(u.ID, memA.ID)
	if merged.Text != "项目甲部署窗口固定在每周三晚" {
		t.Fatalf("merge text not saved: %+v", merged)
	}
	trashed, _ := st.GetMemory(u.ID, dupA.ID)
	if trashed.Status != "trash" {
		t.Fatalf("merged duplicate should go to trash: %+v", trashed)
	}

	// 置信度编辑与版本历史 / 恢复版本
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("PUT", "/api/memory/items/"+strconv.FormatInt(memA.ID, 10), bytes.NewBufferString(`{"kind":"long","text":"项目甲部署窗口固定在每周四晚","confidence":0.6}`))
	req.Header.Set("Content-Type", "application/json")
	req.SetPathValue("id", strconv.FormatInt(memA.ID, 10))
	a.handleUpdateMemoryItem(rec, req, u)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"confidence":0.6`) {
		t.Fatalf("update confidence failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/api/memory/items/"+strconv.FormatInt(memA.ID, 10)+"/versions", nil)
	req.SetPathValue("id", strconv.FormatInt(memA.ID, 10))
	a.handleMemoryVersions(rec, req, u)
	var verView struct {
		Versions []store.MemoryVersion `json:"versions"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &verView) != nil || len(verView.Versions) < 3 {
		t.Fatalf("versions missing: %d %s", rec.Code, rec.Body.String())
	}
	oldest := verView.Versions[len(verView.Versions)-1]
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/memory/items/"+strconv.FormatInt(memA.ID, 10)+"/versions/"+strconv.FormatInt(oldest.ID, 10)+"/restore", nil)
	req.SetPathValue("id", strconv.FormatInt(memA.ID, 10))
	req.SetPathValue("version_id", strconv.FormatInt(oldest.ID, 10))
	a.handleRestoreMemoryVersion(rec, req, u)
	if rec.Code != 200 {
		t.Fatalf("restore version failed: %d %s", rec.Code, rec.Body.String())
	}
	restored, _ := st.GetMemory(u.ID, memA.ID)
	if restored.Text != memA.Text {
		t.Fatalf("version restore text mismatch: %q vs %q", restored.Text, memA.Text)
	}

	// 归档、恢复、软删除回收站与永久清理
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/memory/items/"+strconv.FormatInt(memA.ID, 10)+"/archive", nil)
	req.SetPathValue("id", strconv.FormatInt(memA.ID, 10))
	a.handleArchiveMemoryItem(rec, req, u)
	if rec.Code != 200 {
		t.Fatalf("archive failed: %d %s", rec.Code, rec.Body.String())
	}
	archived, _ := st.ListMemoriesByScope(u.ID, projA.ID, "archived")
	if len(archived) != 1 || archived[0].ID != memA.ID {
		t.Fatalf("archive list wrong: %+v", archived)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/memory/items/"+strconv.FormatInt(memA.ID, 10)+"/restore", nil)
	req.SetPathValue("id", strconv.FormatInt(memA.ID, 10))
	a.handleRestoreMemoryItem(rec, req, u)
	if rec.Code != 200 {
		t.Fatalf("restore failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("DELETE", "/api/memory/items/"+strconv.FormatInt(memA.ID, 10), nil)
	req.SetPathValue("id", strconv.FormatInt(memA.ID, 10))
	a.handleDeleteMemoryItem(rec, req, u)
	if rec.Code != 200 {
		t.Fatalf("soft delete failed: %d %s", rec.Code, rec.Body.String())
	}
	if m, _ := st.GetMemory(u.ID, memA.ID); m.Status != "trash" {
		t.Fatalf("deleted memory should be trash: %+v", m)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/memory/items/"+strconv.FormatInt(memA.ID, 10)+"/restore", nil)
	req.SetPathValue("id", strconv.FormatInt(memA.ID, 10))
	a.handleRestoreMemoryItem(rec, req, u)
	if rec.Code != 200 {
		t.Fatalf("restore from trash failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("DELETE", "/api/memory/items/"+strconv.FormatInt(memA.ID, 10), nil)
	req.SetPathValue("id", strconv.FormatInt(memA.ID, 10))
	a.handleDeleteMemoryItem(rec, req, u)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("DELETE", "/api/memory/trash/"+strconv.FormatInt(memA.ID, 10), nil)
	req.SetPathValue("id", strconv.FormatInt(memA.ID, 10))
	a.handlePurgeMemoryItem(rec, req, u)
	if rec.Code != 200 {
		t.Fatalf("purge failed: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := st.GetMemory(u.ID, memA.ID); err == nil {
		t.Fatal("purged memory still exists")
	}

	// 删除项目乙后，其记忆移入回收站且不污染全局
	if err := st.DeleteProject(u.ID, projB.ID); err != nil {
		t.Fatal(err)
	}
	if mb, _ := st.GetMemory(u.ID, memB.ID); mb.Status != "trash" {
		t.Fatalf("project delete should trash project memory: %+v", mb)
	}
	promptAfter, _ := st.MemoryForPromptWithQueryScoped(u.ID, "蓝色主题", "")
	if strings.Contains(promptAfter, memB.Text) {
		t.Fatalf("deleted project memory leaked into global prompt: %s", promptAfter)
	}
}

func TestChatSelectedFilesReturnClickableCitations(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	var promptSeen strings.Builder
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		promptSeen.Write(raw)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"综合三份资料：登录限流采用令牌桶策略。\"}}],\"usage\":{\"prompt_tokens\":20,\"completion_tokens\":8}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer upstream.Close()
	um, err := st.AddUserModel(store.UserModel{UserID: u.ID, Name: "对话模型", BaseURL: upstream.URL + "/v1", Key: "sk-chat", Model: "mock-chat", Context: 32000})
	if err != nil {
		t.Fatal(err)
	}
	f1, _ := a.saveUserFile(u, "登录策略.md", "", []byte("登录限流采用令牌桶策略，每分钟 20 次。"))
	f2, _ := a.saveUserFile(u, "部署记录.md", "", []byte("部署窗口固定在每周三晚。"))
	f3, _ := a.saveUserFile(u, "备份清单.md", "", []byte("每天凌晨 2 点执行一次加密备份。"))
	body, _ := json.Marshal(map[string]any{
		"message": "请综合这三份资料回答：登录限流和部署、备份怎么安排？", "model": um.ID, "force_intent": "chat",
		"files": []string{f1.ID, f2.ID, f3.ID},
	})
	req := httptest.NewRequest("POST", "/api/chat", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(sessionCookieForUser(t, a, u.Email))
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("chat failed: %d %s", rec.Code, rec.Body.String())
	}
	events := []map[string]any{}
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var ev map[string]any
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev) == nil {
			events = append(events, ev)
		}
	}
	var kbItems []map[string]any
	done := false
	for _, ev := range events {
		switch ev["type"] {
		case "kb":
			if arr, ok := ev["items"].([]any); ok {
				for _, it := range arr {
					if m, ok := it.(map[string]any); ok {
						kbItems = append(kbItems, m)
					}
				}
			}
		case "done":
			done = true
		}
	}
	if !done {
		t.Fatalf("chat done event missing: %s", rec.Body.String())
	}
	if len(kbItems) != 3 {
		t.Fatalf("expected 3 clickable attached file citations, got %d: %v", len(kbItems), kbItems)
	}
	seen := map[string]bool{}
	for _, it := range kbItems {
		id, _ := it["file_id"].(string)
		seen[id] = true
		if it["source_type"] != "file" || it["name"] == "" || it["snippet"] == "" {
			t.Fatalf("citation item incomplete: %v", it)
		}
	}
	if !seen[f1.ID] || !seen[f2.ID] || !seen[f3.ID] {
		t.Fatalf("citation ids mismatch: %v", seen)
	}
	prompt := promptSeen.String()
	if !strings.Contains(prompt, "登录限流采用令牌桶策略") || !strings.Contains(prompt, "部署窗口固定在每周三晚") || !strings.Contains(prompt, "引用时请注明出自") {
		t.Fatalf("prompt missing attached files or citation instruction: %s", prompt[:min(len(prompt), 400)])
	}
}
