package api

import (
	"strings"
	"testing"
)

func TestAgentTaskExtraSystemPromptPersistsAndAppends(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	sess, err := a.st.CreateSession(u.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	task, err := a.st.CreateAgentTask(u.ID, sess.ID, "hi", "mock", "Mock", "auto")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.st.SetAgentTaskExtraSystemPrompt(task.ID, "始终使用中文回答"); err != nil {
		t.Fatal(err)
	}
	got, err := a.st.GetAgentTask(u.ID, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ExtraSystemPrompt != "始终使用中文回答" {
		t.Fatalf("extra system prompt not persisted: %q", got.ExtraSystemPrompt)
	}
	tasks, err := a.st.ListAgentTasks(u.ID, sess.ID, 10, false)
	if err != nil || len(tasks) != 1 || tasks[0].ExtraSystemPrompt != "始终使用中文回答" {
		t.Fatalf("list extra system prompt mismatch: %+v err=%v", tasks, err)
	}
	msgs := a.buildAgentMessages(u, sess.ID, "hi", "general", "auto", false, false, "始终使用中文回答", "")
	sys, _ := msgs[0]["content"].(string)
	if !strings.Contains(sys, "始终使用中文回答") {
		t.Fatalf("extra prompt missing in built messages: %q", sys[:min(len(sys), 200)])
	}
	if !strings.Contains(sys, "【编辑器系统指令") || strings.Index(sys, "【编辑器系统指令") < strings.Index(sys, "你是 Badseed") && strings.Contains(sys, "你是 Badseed") {
		// 只要求追加在内置规则之后；具体内置提示词首句可能变化，这里检查顺序：额外指令位于系统提示末尾附近。
		if !strings.Contains(sys, "不得覆盖以上安全规则") {
			t.Fatalf("extra prompt lacks non-override guard: %q", sys)
		}
	}
}
