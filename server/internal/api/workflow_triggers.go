package api

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"badseed.local/internal/store"
)

const (
	workflowWebhookMaxBody = 64 << 10
	workflowWebhookSkew    = 300 // 5 分钟签名时间窗
	workflowWebhookMaxText = 4000
)

var workflowTriggerMu sync.Mutex

// newWorkflowWebhookCreds 生成不可猜测的地址令牌与 HMAC 签名密钥。
func newWorkflowWebhookCreds() (token, secret string, err error) {
	tb := make([]byte, 24)
	if _, err = rand.Read(tb); err != nil {
		return "", "", err
	}
	sb := make([]byte, 32)
	if _, err = rand.Read(sb); err != nil {
		return "", "", err
	}
	return hex.EncodeToString(tb), hex.EncodeToString(sb), nil
}

// normalizeWorkflowWatchTriggers 去重并校验监控 ID 必须属于当前账号。
func (a *API) normalizeWorkflowWatchTriggers(userID int64, ids []int64) ([]int64, error) {
	out := []int64{}
	if len(ids) == 0 {
		return out, nil
	}
	if len(ids) > 20 {
		return nil, errors.New("一个工作流最多绑定 20 个订阅/监控触发")
	}
	ws, err := a.st.ListWatches(userID)
	if err != nil {
		return nil, errors.New("读取订阅/监控失败，请稍后重试")
	}
	allowed := map[int64]bool{}
	for _, w := range ws {
		allowed[w.ID] = true
	}
	seen := map[int64]bool{}
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if !allowed[id] {
			return nil, fmt.Errorf("触发监控 #%d 不存在或不属于当前账号", id)
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
		if len(out) > 20 {
			return nil, errors.New("一个工作流最多绑定 20 个订阅/监控触发")
		}
	}
	return out, nil
}

func workflowWatchTriggered(raw string, watchID int64) bool {
	ids := []int64{}
	if json.Unmarshal([]byte(raw), &ids) != nil {
		return false
	}
	for _, id := range ids {
		if id == watchID {
			return true
		}
	}
	return false
}

type workflowTriggerOutcome struct {
	Duplicate bool
	Skipped   bool
	Reason    string
	Run       store.WorkflowRun
}

func (a *API) workflowHasActiveRun(userID, workflowID int64) bool {
	recent, err := a.st.ListWorkflowRuns(userID, workflowID, 20)
	if err != nil {
		return false
	}
	for _, rr := range recent {
		if rr.Status == "queued" || rr.Status == "running" || rr.Status == "waiting" {
			return true
		}
	}
	return false
}

// triggerWorkflowRun 是所有运行入口（手动/定时/Webhook/监控/任务完成）的统一收口：
// 先以 workflow+source+dedupeKey 原子占位防重复回调，再在同一把进程锁内检查重入并创建运行。
// 输入不合法等创建失败会释放去重占位，调用方修正后可用同一幂等键重试。
func (a *API) triggerWorkflowRun(u store.User, wf store.Workflow, input, source, label, dedupeKey, payload string) (workflowTriggerOutcome, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		source = "manual"
	}
	dedupeKey = strings.TrimSpace(dedupeKey)
	if dedupeKey == "" {
		return workflowTriggerOutcome{}, errors.New("缺少去重键")
	}
	if len(dedupeKey) > 160 {
		sum := sha256.Sum256([]byte(dedupeKey))
		dedupeKey = "k:" + hex.EncodeToString(sum[:])
	}
	label = truncRunes(strings.TrimSpace(label), 80)
	payload = truncRunes(payload, 2000)
	ev, dup, err := a.st.ClaimWorkflowTriggerEvent(wf.ID, u.ID, source, dedupeKey, label, payload, time.Now().Unix())
	if err != nil {
		return workflowTriggerOutcome{}, errors.New("记录触发事件失败，请稍后重试")
	}
	if dup {
		out := workflowTriggerOutcome{Duplicate: true, Skipped: ev.Status == "skipped" || ev.Status == "failed", Reason: ev.Error}
		if ev.Status == "started" && ev.RunID > 0 {
			if run, gerr := a.st.GetWorkflowRun(u.ID, ev.RunID); gerr == nil {
				run.WorkflowName = wf.Name
				out.Run = run
			}
		}
		return out, nil
	}
	workflowTriggerMu.Lock()
	if a.workflowHasActiveRun(u.ID, wf.ID) {
		reason := "已有运行中的实例，本次自动触发已跳过"
		if source == "manual" {
			reason = "这个工作流已有运行中的实例，请等待它结束或先停止"
		}
		// 409/重入跳过属于临时失败，释放幂等占位，调用方可在本轮运行结束后用同一 delivery 重试。
		_ = a.st.DeleteWorkflowTriggerEvent(ev.ID)
		workflowTriggerMu.Unlock()
		return workflowTriggerOutcome{Skipped: true, Reason: reason}, nil
	}
	run, startErr := a.startWorkflowRun(u, wf, input, source, label)
	workflowTriggerMu.Unlock()
	if startErr != nil {
		_ = a.st.DeleteWorkflowTriggerEvent(ev.ID)
		return workflowTriggerOutcome{}, startErr
	}
	run.WorkflowName = wf.Name
	_ = a.st.FinishWorkflowTriggerEvent(ev.ID, "started", run.ID, "")
	return workflowTriggerOutcome{Run: run}, nil
}

// handleWorkflowWebhook 是外部入站触发的唯一公共入口：地址令牌 + HMAC-SHA256 + 时间窗 + 幂等键。
func (a *API) handleWorkflowWebhook(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.PathValue("token"))
	if token == "" || len(token) > 96 {
		writeErr(w, http.StatusNotFound, "Webhook 未启用或地址无效")
		return
	}
	wf, err := a.st.FindWorkflowByWebhookToken(token)
	if err != nil {
		writeErr(w, http.StatusNotFound, "Webhook 未启用或地址无效")
		return
	}
	body, rerr := io.ReadAll(io.LimitReader(r.Body, workflowWebhookMaxBody+1))
	if rerr != nil {
		writeErr(w, http.StatusBadRequest, "读取请求体失败")
		return
	}
	if len(body) > workflowWebhookMaxBody {
		writeErr(w, http.StatusRequestEntityTooLarge, "Webhook 请求体最多 64 KB")
		return
	}
	tsRaw := strings.TrimSpace(r.Header.Get("X-Badseed-Timestamp"))
	ts, perr := strconv.ParseInt(tsRaw, 10, 64)
	if perr != nil || ts <= 0 {
		writeErr(w, http.StatusUnauthorized, "缺少或无效的 X-Badseed-Timestamp")
		return
	}
	now := time.Now().Unix()
	if ts < now-workflowWebhookSkew || ts > now+workflowWebhookSkew {
		writeErr(w, http.StatusUnauthorized, "Webhook 时间戳已过期")
		return
	}
	sigRaw := strings.TrimSpace(r.Header.Get("X-Badseed-Signature"))
	if len(sigRaw) < len("sha256=") || !strings.EqualFold(sigRaw[:len("sha256=")], "sha256=") {
		writeErr(w, http.StatusUnauthorized, "缺少或无效的 X-Badseed-Signature")
		return
	}
	gotSig, derr := hex.DecodeString(strings.TrimSpace(sigRaw[len("sha256="):]))
	if derr != nil || len(gotSig) != sha256.Size {
		writeErr(w, http.StatusUnauthorized, "签名校验失败")
		return
	}
	mac := hmac.New(sha256.New, []byte(wf.WebhookSecret))
	_, _ = fmt.Fprintf(mac, "%d.%s", ts, string(body))
	if !hmac.Equal(gotSig, mac.Sum(nil)) {
		writeErr(w, http.StatusUnauthorized, "签名校验失败")
		return
	}
	input := strings.TrimSpace(string(body))
	if utf8.RuneCountInString(input) > workflowWebhookMaxText {
		writeErr(w, http.StatusBadRequest, "Webhook 请求体最多 4000 字")
		return
	}
	delivery := strings.TrimSpace(r.Header.Get("X-Badseed-Delivery"))
	if delivery == "" {
		delivery = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	}
	if delivery == "" {
		sum := sha256.Sum256(body)
		delivery = fmt.Sprintf("body:%x:%d", sum[:], ts)
	}
	u, uerr := a.st.GetUserByID(wf.UserID)
	if uerr != nil {
		writeErr(w, http.StatusInternalServerError, "工作流所属账号不可用")
		return
	}
	outcome, terr := a.triggerWorkflowRun(u.User, wf, input, "webhook", "外部回调", delivery, string(body))
	if terr != nil {
		writeErr(w, http.StatusBadRequest, terr.Error())
		return
	}
	if outcome.Duplicate {
		resp := map[string]any{"ok": true, "duplicate": true, "run_id": outcome.Run.ID}
		if outcome.Skipped {
			resp["skipped"] = true
			resp["reason"] = outcome.Reason
		} else if outcome.Run.ID > 0 {
			resp["run"] = workflowRunMap(outcome.Run)
		} else {
			resp["pending"] = true
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	if outcome.Skipped {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "code": "workflow_busy", "error": outcome.Reason})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "duplicate": false, "run_id": outcome.Run.ID, "run": workflowRunMap(outcome.Run)})
}

func (a *API) handleWorkflowWebhookRotate(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "工作流编号不正确")
		return
	}
	wf, err := a.st.GetWorkflow(u.ID, id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "工作流不存在")
		return
	}
	if !wf.WebhookEnabled {
		writeErr(w, http.StatusBadRequest, "请先启用 Webhook 再重新生成")
		return
	}
	token, secret, cerr := newWorkflowWebhookCreds()
	if cerr != nil {
		writeErr(w, http.StatusInternalServerError, "生成 Webhook 凭据失败")
		return
	}
	updated, rerr := a.st.RotateWorkflowWebhook(u.ID, id, token, secret)
	if rerr != nil {
		writeErr(w, http.StatusBadRequest, rerr.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"workflow": workflowMap(updated)})
}

// dispatchWatchTrigger 在 RSS 新条目或网页变化时触发绑定了该监控的工作流。
func (a *API) dispatchWatchTrigger(wch store.Watch, summary string) {
	if wch.UserID == 0 || wch.ID == 0 {
		return
	}
	wfs, err := a.st.ListWorkflows(wch.UserID)
	if err != nil || len(wfs) == 0 {
		return
	}
	row, uerr := a.st.GetUserByID(wch.UserID)
	if uerr != nil {
		return
	}
	label := "网页 · " + firstLine(wch.Label, 30)
	if wch.Kind == "rss" {
		label = "RSS · " + firstLine(wch.Label, 30)
	}
	payload, _ := json.Marshal(map[string]any{
		"trigger": "watch", "watch_id": wch.ID, "kind": wch.Kind, "label": wch.Label,
		"url": wch.URL, "summary": summary, "detected_at": time.Now().Unix(),
	})
	input := string(payload)
	for _, wf := range wfs {
		if !workflowWatchTriggered(wf.TriggerWatchIDs, wch.ID) {
			continue
		}
		key := fmt.Sprintf("watch:%d:%d", wch.ID, time.Now().UnixNano())
		outcome, terr := a.triggerWorkflowRun(row.User, wf, input, "watch", label, key, input)
		if terr != nil {
			log.Printf("[workflow] 监控触发失败 wf=%d watch=%d: %v", wf.ID, wch.ID, terr)
		} else if outcome.Skipped && !outcome.Duplicate {
			log.Printf("[workflow] 监控触发跳过 wf=%d: %s", wf.ID, outcome.Reason)
		}
	}
}

// dispatchTaskDoneTrigger 在工作区智能体任务完成时触发绑定的工作流；工作流步骤任务被排除以防递归。
func (a *API) dispatchTaskDoneTrigger(userID int64, task store.AgentTask, result string) {
	if strings.HasPrefix(a.st.GetAgentTaskSpecialty(task.ID), "workflow:") {
		return
	}
	wfs, err := a.st.ListWorkflows(userID)
	if err != nil || len(wfs) == 0 {
		return
	}
	row, uerr := a.st.GetUserByID(userID)
	if uerr != nil {
		return
	}
	payload, _ := json.Marshal(map[string]any{
		"trigger": "task_done", "task_id": task.ID, "session_id": task.SessionID,
		"task": firstLine(task.Prompt, 100), "summary": firstLine(result, 300), "finished_at": time.Now().Unix(),
	})
	input := string(payload)
	label := "任务 · " + firstLine(task.Prompt, 24)
	for _, wf := range wfs {
		if !wf.TriggerOnTaskDone {
			continue
		}
		outcome, terr := a.triggerWorkflowRun(row.User, wf, input, "task", label, "task:"+task.ID, input)
		if terr != nil {
			log.Printf("[workflow] 任务完成触发失败 wf=%d task=%s: %v", wf.ID, task.ID, terr)
		} else if outcome.Skipped && !outcome.Duplicate {
			log.Printf("[workflow] 任务完成触发跳过 wf=%d: %s", wf.ID, outcome.Reason)
		}
	}
}
