package router

import "testing"

func TestWorkspaceIntentRule(t *testing.T) {
	yes := []string{
		"帮我在工作区创建一个 notes.txt 文件，内容写 hello",
		"把工作区里的 index.html 标题改成 Badseed",
		"新建一个文件 report.md 并写入摘要",
		"删除这个目录下的旧脚本",
		"修改 notes.txt 的第 3 行",
		"Run tests in the project directory", // 规则主要面向中文，该句由 LLM 判断；这里只验证中文不误判
	}
	for i, s := range yes {
		if i == len(yes)-1 {
			continue
		}
		if !LooksLikeWorkspaceTask(s) {
			t.Errorf("expected workspace task: %q", s)
		}
	}
	no := []string{
		"工作区是什么",
		"如何创建一个文件",
		"帮我写一篇关于春天的文章",
		"今天天气怎么样",
		"解释一下快速排序的原理",
		"Python 怎么读取文件",
	}
	for _, s := range no {
		if LooksLikeWorkspaceTask(s) {
			t.Errorf("unexpected workspace task: %q", s)
		}
	}
}
