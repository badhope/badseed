package router

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// Task 是分类结果。fast=闲聊快模型，smart=要动脑/长文，vision=带图。
type Task string

const (
	Fast   Task = "fast"
	Smart  Task = "smart"
	Vision Task = "vision"
)

// Classifier 负责按任务挑模型。
// 线上目标是「小模型分类器」，这里先给规则兜底，并预留外部分类器接口：
// 配置了 BS_CLASSIFIER_URL（OpenAI 兼容 /chat/completions）就先问它，挂了退回规则。
type Classifier struct {
	URL   string
	Key   string
	HTTP  *http.Client
	Debug bool
}

func New(url, key string) *Classifier {
	return &Classifier{URL: url, Key: key, HTTP: &http.Client{Timeout: 4 * time.Second}}
}

func (c *Classifier) Classify(ctx context.Context, text string, hasImage bool) (Task, string) {
	if hasImage {
		return Vision, "rule:has_image"
	}
	if c.URL != "" {
		if t, ok := c.askModel(ctx, text); ok {
			return t, "classifier"
		}
	}
	return rules(text), "rule"
}

func (c *Classifier) askModel(ctx context.Context, text string) (Task, bool) {
	body, _ := json.Marshal(map[string]any{
		"model": "classifier",
		"messages": []map[string]string{
			{"role": "system", "content": "把用户问题分成 fast（闲聊/简单问答）或 smart（写作、推理、长文、代码）。只回一个词。"},
			{"role": "user", "content": text},
		},
		"temperature": 0,
		"max_tokens":  5,
	})
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(c.URL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return Fast, false
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Key != "" {
		req.Header.Set("Authorization", "Bearer "+c.Key)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Fast, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return Fast, false
	}
	var out struct {
		Choices []struct {
			Message struct{ Content string } `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || len(out.Choices) == 0 {
		return Fast, false
	}
	v := strings.ToLower(strings.TrimSpace(out.Choices[0].Message.Content))
	if strings.Contains(v, "smart") {
		return Smart, true
	}
	if strings.Contains(v, "fast") {
		return Fast, true
	}
	return Fast, false
}

var smartHints = []string{"写", "总结", "翻译", "方案", "计划", "分析", "代码", "函数", "为什么", "比较", "论文", "报告", "ppt", "excel", "word"}

func rules(text string) Task {
	if len([]rune(text)) > 400 {
		return Smart
	}
	low := strings.ToLower(text)
	for _, h := range smartHints {
		if strings.Contains(low, h) {
			return Smart
		}
	}
	return Fast
}

// Intent 暴露规则意图识别结果，供 CLI、SDK 与测试复用。
func Intent(text string, opt IntentOptions) IntentResult { return ParseIntent(text, opt) }
