package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"badseed.local/internal/store"
)

// 题目提取可能耗时 1-3 分钟（大图 OCR + 模型整理）；外部网关对非流式请求有 30 秒上限，
// 所以改成「上传即返回任务号 → 前端每 1.5 秒轮询」，任务不随请求断开而取消。
type examExtractJob struct {
	ID        string
	UserID    int64
	Status    string // running | done | error
	Draft     *examExtractDraft
	Err       string
	CreatedAt time.Time
}

var (
	examExtractJobsMu sync.Mutex
	examExtractJobs   = map[string]*examExtractJob{}
)

const examExtractJobTTL = 30 * time.Minute

func newExamExtractJobID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "ex" + hex.EncodeToString(b)
}

func examExtractJobGC() {
	for id, j := range examExtractJobs {
		if time.Since(j.CreatedAt) > examExtractJobTTL {
			delete(examExtractJobs, id)
		}
	}
}

func readExamExtractUpload(w http.ResponseWriter, r *http.Request, maxBytes int64) (string, []byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+2<<20)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		return "", nil, &examExtractInputError{400, "文件太大或上传表单不正确"}
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		return "", nil, &examExtractInputError{400, "请选择试卷或答案文件"}
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || int64(len(data)) > maxBytes {
		return "", nil, &examExtractInputError{400, fmt.Sprintf("单个文件不能超过 %dMB", maxBytes>>20)}
	}
	name := filepath.Base(hdr.Filename)
	if name == "" || name == "." {
		name = "试卷答案.jpg"
	}
	kind := kindOf(name)
	if kind != "image" && kind != "pdf" && kind != "doc" && kind != "text" {
		return "", nil, &examExtractInputError{400, "只支持图片、PDF、Word 或文本格式的试卷/答案"}
	}
	return name, data, nil
}

// handleExamExtractKeyJob 上传文件后立即返回任务号，后台完成 OCR 与模型整理。
func (a *API) handleExamExtractKeyJob(w http.ResponseWriter, r *http.Request, u store.User) {
	name, data, err := readExamExtractUpload(w, r, a.cfg.MaxUploadBytes)
	if err != nil {
		writeExamExtractErr(w, err)
		return
	}
	id := newExamExtractJobID()
	examExtractJobsMu.Lock()
	examExtractJobGC()
	examExtractJobs[id] = &examExtractJob{ID: id, UserID: u.ID, Status: "running", CreatedAt: time.Now()}
	examExtractJobsMu.Unlock()
	go func() {
		res, err := a.buildExamExtractResult(context.Background(), u, name, data)
		examExtractJobsMu.Lock()
		defer examExtractJobsMu.Unlock()
		j := examExtractJobs[id]
		if j == nil {
			return
		}
		if err != nil {
			j.Status = "error"
			var ie *examExtractInputError
			if errors.As(err, &ie) {
				j.Err = ie.Msg
			} else {
				j.Err = "提取题目失败：" + err.Error()
			}
			return
		}
		j.Status = "done"
		j.Draft = &res
	}()
	writeJSON(w, 202, map[string]any{"id": id, "status": "running"})
}

// handleExamExtractKeyJobGet 轮询提取任务。
func (a *API) handleExamExtractKeyJobGet(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	examExtractJobsMu.Lock()
	j := examExtractJobs[id]
	var snapshot examExtractJob
	if j != nil {
		snapshot = *j
	}
	examExtractJobsMu.Unlock()
	if j == nil || snapshot.UserID != u.ID {
		writeErr(w, 404, "识别任务不存在或已过期，请重新上传")
		return
	}
	switch snapshot.Status {
	case "done":
		writeJSON(w, 200, map[string]any{"status": "done", "draft": snapshot.Draft})
	case "error":
		writeJSON(w, 200, map[string]any{"status": "error", "error": snapshot.Err})
	default:
		writeJSON(w, 200, map[string]any{"status": "running"})
	}
}
