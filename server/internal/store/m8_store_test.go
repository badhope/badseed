package store

import (
	"testing"
	"time"
)

func TestCompareShareExpiryAndRevoke(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, err := st.UpsertUser("m8-store@example.com")
	if err != nil {
		t.Fatal(err)
	}
	rec, err := st.CreateCompareRecord(CompareRecord{UserID: u.ID, Question: "问题", LeftModel: "a", LeftContent: "左", RightModel: "b", RightContent: "右"})
	if err != nil {
		t.Fatal(err)
	}
	// 有效分享可读，且 owner 视角能看到 share 信息
	got, err := st.SetCompareRecordShare(u.ID, rec.ID, "tok-valid-m8", time.Now().Add(time.Hour).Unix())
	if err != nil || got.Share == nil || got.Share.Path != "/compare-share/tok-valid-m8" {
		t.Fatalf("set share: %+v err=%v", got.Share, err)
	}
	pub, err := st.GetCompareRecordByShare("tok-valid-m8")
	if err != nil || pub.ID != rec.ID {
		t.Fatalf("get valid share: %+v err=%v", pub.ID, err)
	}
	// 过期后公开读取失败，同时 owner 列表里的 share 也消失
	if _, err := st.SetCompareRecordShare(u.ID, rec.ID, "tok-expired-m8", time.Now().Add(-time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetCompareRecordByShare("tok-expired-m8"); err == nil {
		t.Fatal("expired share must not be readable")
	}
	got, _ = st.GetCompareRecord(u.ID, rec.ID)
	if got.Share != nil {
		t.Fatalf("expired share should be hidden from owner: %+v", got.Share)
	}
	// 撤回后 token 失效
	if _, err := st.SetCompareRecordShare(u.ID, rec.ID, "tok-revoke-m8", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeCompareRecordShare(u.ID, rec.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetCompareRecordByShare("tok-revoke-m8"); err == nil {
		t.Fatal("revoked share must not be readable")
	}
	// 另一个用户不能轮换/撤回/删除
	other, _ := st.UpsertUser("m8-store-other@example.com")
	if _, err := st.SetCompareRecordShare(other.ID, rec.ID, "tok-hijack-m8", time.Now().Add(time.Hour).Unix()); err == nil {
		t.Fatal("other user must not set share")
	}
	if err := st.DeleteCompareRecord(other.ID, rec.ID); err == nil {
		t.Fatal("other user must not delete record")
	}
}
