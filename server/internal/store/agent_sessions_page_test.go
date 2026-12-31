package store

import "testing"

func TestListAgentSessionsPageOffset(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, err := st.UpsertUser("sessions-page@example.com")
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, 5)
	for i := 0; i < 5; i++ {
		sess, err := st.CreateSession(u.ID, "mock")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.CreateAgentTask(u.ID, sess.ID, "任务", "m", "M", "auto"); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, sess.ID)
	}
	page1, err := st.ListAgentSessionsPage(u.ID, "", "0", 2, 0)
	if err != nil || len(page1) != 2 {
		t.Fatalf("第一页异常：%+v %v", page1, err)
	}
	// 最新任务在前的排序下，第一页是最后创建的两个会话（倒序）。
	if page1[0].SessionID != ids[4] || page1[1].SessionID != ids[3] {
		t.Fatalf("第一页顺序异常：%+v", page1)
	}
	page2, err := st.ListAgentSessionsPage(u.ID, "", "0", 2, 2)
	if err != nil || len(page2) != 2 || page2[0].SessionID != ids[2] || page2[1].SessionID != ids[1] {
		t.Fatalf("第二页异常：%+v %v", page2, err)
	}
	page3, err := st.ListAgentSessionsPage(u.ID, "", "0", 2, 4)
	if err != nil || len(page3) != 1 || page3[0].SessionID != ids[0] {
		t.Fatalf("第三页异常：%+v %v", page3, err)
	}
	if empty, err := st.ListAgentSessionsPage(u.ID, "", "0", 2, 99); err != nil || len(empty) != 0 {
		t.Fatalf("越界 offset 应返回空列表：%+v %v", empty, err)
	}
}
