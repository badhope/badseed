package api

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"time"

	"badseed.local/internal/safehttp"
	"badseed.local/internal/store"
)

// 任务完成回调：只允许公网 http/https，带 HMAC-SHA256 签名，失败重试。
var taskCallbackClient = safehttp.NewClient(12 * time.Second)
var taskCallbackRetryDelays = []time.Duration{time.Second, 3 * time.Second}

func newCallbackSecret() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func signCallback(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	_, _ = m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

// deliverTaskCallback 在任务进入终态后投递一次回调。ClaimTaskCallback 保证取消与完成竞争时只投一次。
func (a *API) deliverTaskCallback(userID int64, taskID string) {
	cbURL, secret, ok := a.st.ClaimTaskCallback(taskID)
	if !ok {
		return
	}
	task, err := a.st.GetAgentTask(userID, taskID)
	if err != nil {
		a.st.SetTaskCallbackError(taskID, "任务读取失败")
		return
	}
	payload, err := json.Marshal(map[string]any{
		"event":        "task.finished",
		"delivered_at": time.Now().Unix(),
		"task":         a.agentTaskMap(store.User{ID: userID}, task),
	})
	if err != nil {
		a.st.SetTaskCallbackError(taskID, "回调负载序列化失败")
		return
	}
	sig := signCallback(secret, payload)
	var lastErr string
	attempts := 1 + len(taskCallbackRetryDelays)
	for i := 0; i < attempts; i++ {
		req, err := http.NewRequest(http.MethodPost, cbURL, bytes.NewReader(payload))
		if err != nil {
			lastErr = "回调地址不合法"
			break
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "badseed-callback/1.0")
		req.Header.Set("X-Badseed-Event", "task.finished")
		req.Header.Set("X-Badseed-Task", taskID)
		req.Header.Set("X-Badseed-Signature", sig)
		resp, err := taskCallbackClient.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				a.st.SetTaskCallbackError(taskID, "")
				return
			}
			lastErr = "回调接收方返回 HTTP " + resp.Status
		} else {
			lastErr = err.Error()
		}
		if i < len(taskCallbackRetryDelays) {
			time.Sleep(taskCallbackRetryDelays[i])
		}
	}
	log.Printf("[callback] task %s 回调失败: %s", taskID, lastErr)
	a.st.SetTaskCallbackError(taskID, truncRunes(lastErr, 300))
}
