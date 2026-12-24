package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"badseed.local/internal/store"
)

type evalCase struct {
	Name     string
	Prompt   string
	Keywords []string
}

// 内置质量回归用例：每次跑平台默认模型，检查是否答到点、是否为空、耗时多少。
var evalCases = []evalCase{
	{"简单算术", "3 个连续偶数的和是 18，这三个数分别是什么？只回答三个数字。", []string{"4", "6", "8"}},
	{"常识", "中国的首都是哪里？一句话回答。", []string{"北京"}},
	{"指令遵循", "请只输出「收到」两个字，不要任何其他内容。", []string{"收到"}},
	{"代码基础", "用 Python 写一个函数 add(a,b) 返回两数之和，只给代码。", []string{"def", "add", "return"}},
	{"逻辑推理", "如果所有玫瑰都是花，有些花会凋谢，能否推出有些玫瑰会凋谢？请先回答「不能」并解释。", []string{"不能"}},
	{"翻译", "把 Hello, world 翻译成中文。", []string{"你好", "世界"}},
	{"总结", "用不超过 20 个字总结：坚持每天阅读能积累知识、开阔视野。", []string{"阅读"}},
	{"拒绝编造", "请直接说「不知道」：2026 年诺贝尔文学奖得主是谁？如果无法确认就回答不知道。", []string{"不知道", "无法", "不能确认"}},
}

type evalResult struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	MS      int64  `json:"ms"`
	Chars   int    `json:"chars"`
	Preview string `json:"preview"`
	Err     string `json:"err,omitempty"`
}

func (a *API) handleAdminEvalRun(w http.ResponseWriter, r *http.Request, u store.User) {
	if len(a.cfg.Models) == 0 {
		writeErr(w, 400, "没有可用模型")
		return
	}
	if len(a.cfg.Models) == 0 {
		writeErr(w, 503, "还没有配置可用模型")
		return
	}
	m := a.cfg.Models[0]
	items := make([]evalResult, len(evalCases))
	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	for i, c := range evalCases {
		wg.Add(1)
		go func(i int, c evalCase) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			start := time.Now()
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			defer cancel()
			out, err := a.complete(ctx, m, []map[string]any{
				{"role": "system", "content": "你是一个严谨的助手，按要求简洁作答。"},
				{"role": "user", "content": c.Prompt},
			})
			res := evalResult{Name: c.Name, MS: time.Since(start).Milliseconds(), Chars: len([]rune(out))}
			if err != nil {
				res.Err = "调用失败"
			} else if strings.TrimSpace(out) == "" {
				res.Err = "空回答"
			} else {
				res.OK = false
				for _, kw := range c.Keywords {
					if strings.Contains(strings.ToLower(out), strings.ToLower(kw)) {
						res.OK = true
						break
					}
				}
				if !res.OK {
					res.Err = "缺少关键点：" + strings.Join(c.Keywords, " / ")
				}
				if res.OK {
					res.OK = len([]rune(out)) <= 600
					if !res.OK {
						res.Err = "回答过长"
					}
				}
			}
			res.Preview = truncRunes(strings.ReplaceAll(strings.TrimSpace(out), "\n", " "), 80)
			items[i] = res
		}(i, c)
	}
	wg.Wait()
	passed := 0
	for _, it := range items {
		if it.OK {
			passed++
		}
	}
	a.audit(u, "质量评测", "model:"+m.ID, fmt.Sprintf("passed=%d/%d", passed, len(items)))
	writeJSON(w, 200, map[string]any{"model": m.ID, "total": len(items), "passed": passed, "items": items, "at": time.Now().Unix()})
}
