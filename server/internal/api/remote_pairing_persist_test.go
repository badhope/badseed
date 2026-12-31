package api

import (
	"net/http"
	"testing"
	"time"

	"badseed.local/internal/store"
)

func TestRemotePairingPersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	u := store.User{ID: 501}
	a := &API{st: st}
	rec := pairingRequest(t, http.MethodPost, "", u, map[string]any{"workspace": "持久化项目"}, a.handleCreateRemotePairing)
	if rec.Code != 200 {
		t.Fatalf("create=%d %s", rec.Code, rec.Body.String())
	}
	created := decodePairing(t, rec)
	tok := created.Token
	rec = pairingRequest(t, http.MethodPost, tok, u, map[string]any{"device_name": "手机 A"}, a.handleRequestRemotePairing)
	if rec.Code != 200 || decodePairing(t, rec).Status != "requested" {
		t.Fatalf("request=%d %s", rec.Code, rec.Body.String())
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// 模拟进程重启：重新打开同一个库，旧内存状态已不存在，但配对状态仍在。
	st2, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	a2 := &API{st: st2}
	rec = pairingRequest(t, http.MethodGet, tok, u, nil, a2.handleGetRemotePairing)
	if rec.Code != 200 {
		t.Fatalf("get after restart=%d %s", rec.Code, rec.Body.String())
	}
	got := decodePairing(t, rec)
	if got.Status != "requested" || got.DeviceName != "手机 A" || got.Workspace != "持久化项目" {
		t.Fatalf("pairing state lost after restart: %+v", got)
	}
	rec = pairingRequest(t, http.MethodPost, tok, u, nil, a2.handleApproveRemotePairing)
	if rec.Code != 200 || decodePairing(t, rec).Status != "approved" {
		t.Fatalf("approve after restart=%d %s", rec.Code, rec.Body.String())
	}
	// 新建配对仍会清掉旧的未批准配对，但已批准连接不受影响；断开已批准连接后应删除记录。
	rec = pairingRequest(t, http.MethodPost, tok, u, nil, a2.handleRejectRemotePairing)
	if rec.Code != 200 {
		t.Fatalf("disconnect=%d %s", rec.Code, rec.Body.String())
	}
	if _, err := st2.GetRemotePairing(tok); err == nil {
		t.Fatal("disconnected pairing should be deleted from store")
	}
	rec = pairingRequest(t, http.MethodGet, tok, u, nil, a2.handleGetRemotePairing)
	if rec.Code != 410 {
		t.Fatalf("get after disconnect=%d", rec.Code)
	}
}

func TestRemotePairingExpiresFromStore(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u := store.User{ID: 502}
	a := &API{st: st}
	rec := pairingRequest(t, http.MethodPost, "", u, nil, a.handleCreateRemotePairing)
	if rec.Code != 200 {
		t.Fatalf("create=%d %s", rec.Code, rec.Body.String())
	}
	tok := decodePairing(t, rec).Token
	p, err := st.GetRemotePairing(tok)
	if err != nil {
		t.Fatal(err)
	}
	p.ExpiresAt = time.Now().Add(-time.Second).Unix()
	if err := st.UpdateRemotePairing(p); err != nil {
		t.Fatal(err)
	}
	if r := pairingRequest(t, http.MethodGet, tok, u, nil, a.handleGetRemotePairing); r.Code != 410 {
		t.Fatalf("expired get=%d", r.Code)
	}
	if _, err := st.GetRemotePairing(tok); err == nil {
		t.Fatal("expired pairing should be swept from store")
	}
}
