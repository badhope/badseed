package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"badseed.local/internal/store"
)

func resetRemotePairingsForTest(t *testing.T) {
	t.Helper()
	remotePairingMu.Lock()
	remotePairings = map[string]*remotePairing{}
	remotePairingMu.Unlock()
	t.Cleanup(func() {
		remotePairingMu.Lock()
		remotePairings = map[string]*remotePairing{}
		remotePairingMu.Unlock()
	})
}

func pairingRequest(t *testing.T, method, token string, u store.User, body any, fn func(http.ResponseWriter, *http.Request, store.User)) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, "/api/remote/pairing/"+token, &buf)
	if token != "" {
		req.SetPathValue("token", token)
	}
	req.Header.Set("Content-Type", "application/json")
	req.ContentLength = int64(buf.Len())
	rec := httptest.NewRecorder()
	fn(rec, req, u)
	return rec
}

func decodePairing(t *testing.T, rec *httptest.ResponseRecorder) remotePairing {
	t.Helper()
	var resp struct {
		Pairing remotePairing `json:"pairing"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad json %q: %v", rec.Body.String(), err)
	}
	return resp.Pairing
}

func TestRemotePairingFullLifecycleAndIsolation(t *testing.T) {
	resetRemotePairingsForTest(t)
	a := &API{}
	owner := store.User{ID: 101}
	other := store.User{ID: 202}

	rec := pairingRequest(t, http.MethodPost, "", owner, map[string]any{"workspace": "项目 A"}, a.handleCreateRemotePairing)
	if rec.Code != 200 {
		t.Fatalf("create status=%d body=%s", rec.Code, rec.Body.String())
	}
	created := decodePairing(t, rec)
	if created.Status != "waiting" || created.Workspace != "项目 A" || len(created.Token) != 48 || len(created.Code) != 6 {
		t.Fatalf("unexpected pairing: %+v", created)
	}
	tok := created.Token

	// 其他账号不能读取/审批
	if r := pairingRequest(t, http.MethodGet, tok, other, nil, a.handleGetRemotePairing); r.Code != 403 {
		t.Fatalf("cross-user get=%d", r.Code)
	}
	// 未请求前不能直接审批
	if r := pairingRequest(t, http.MethodPost, tok, owner, nil, a.handleApproveRemotePairing); r.Code != 409 {
		t.Fatalf("approve before request=%d", r.Code)
	}

	// 手机端请求配对
	rec = pairingRequest(t, http.MethodPost, tok, owner, map[string]any{"device_name": "手机 · Android"}, a.handleRequestRemotePairing)
	if rec.Code != 200 || decodePairing(t, rec).Status != "requested" || decodePairing(t, rec).DeviceName != "手机 · Android" {
		t.Fatalf("request status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 电脑端批准，重复请求保持已批准
	rec = pairingRequest(t, http.MethodPost, tok, owner, nil, a.handleApproveRemotePairing)
	if rec.Code != 200 || decodePairing(t, rec).Status != "approved" {
		t.Fatalf("approve=%d %s", rec.Code, rec.Body.String())
	}
	rec = pairingRequest(t, http.MethodPost, tok, owner, map[string]any{"device_name": "again"}, a.handleRequestRemotePairing)
	if rec.Code != 200 || decodePairing(t, rec).Status != "approved" {
		t.Fatalf("idempotent request=%d %s", rec.Code, rec.Body.String())
	}

	// 已连接后断开：删除配对，后续轮询 410
	rec = pairingRequest(t, http.MethodPost, tok, owner, nil, a.handleRejectRemotePairing)
	if rec.Code != 200 {
		t.Fatalf("disconnect=%d", rec.Code)
	}
	if r := pairingRequest(t, http.MethodGet, tok, owner, nil, a.handleGetRemotePairing); r.Code != 410 {
		t.Fatalf("after disconnect get=%d", r.Code)
	}
}

func TestRemotePairingRejectWaitingAndExpiry(t *testing.T) {
	resetRemotePairingsForTest(t)
	a := &API{}
	u := store.User{ID: 303}
	rec := pairingRequest(t, http.MethodPost, "", u, nil, a.handleCreateRemotePairing)
	if rec.Code != 200 {
		t.Fatalf("create=%d", rec.Code)
	}
	tok := decodePairing(t, rec).Token
	if tok == "" {
		t.Fatal("empty token")
	}

	rec = pairingRequest(t, http.MethodPost, tok, u, nil, a.handleRejectRemotePairing)
	if rec.Code != 200 || decodePairing(t, rec).Status != "rejected" {
		t.Fatalf("reject=%d %s", rec.Code, rec.Body.String())
	}
	if r := pairingRequest(t, http.MethodPost, tok, u, map[string]any{"device_name": "手机"}, a.handleRequestRemotePairing); r.Code != 409 {
		t.Fatalf("request after reject=%d", r.Code)
	}

	// 同一账号新建配对会清掉旧的未批准配对
	rec = pairingRequest(t, http.MethodPost, "", u, nil, a.handleCreateRemotePairing)
	tok2 := decodePairing(t, rec).Token
	if r := pairingRequest(t, http.MethodGet, tok, u, nil, a.handleGetRemotePairing); r.Code != 410 {
		t.Fatalf("old token after recreate=%d", r.Code)
	}

	// 过期后返回 410，并从内存清理
	remotePairingMu.Lock()
	remotePairings[tok2].ExpiresAt = time.Now().Add(-time.Second).Unix()
	remotePairingMu.Unlock()
	if r := pairingRequest(t, http.MethodGet, tok2, u, nil, a.handleGetRemotePairing); r.Code != 410 {
		t.Fatalf("expired get=%d", r.Code)
	}
	remotePairingMu.Lock()
	_, still := remotePairings[tok2]
	remotePairingMu.Unlock()
	if still {
		t.Fatal("expired pairing should be swept")
	}
}

func TestRemotePairingConcurrentApprove(t *testing.T) {
	resetRemotePairingsForTest(t)
	a := &API{}
	u := store.User{ID: 404}
	rec := pairingRequest(t, http.MethodPost, "", u, nil, a.handleCreateRemotePairing)
	tok := decodePairing(t, rec).Token
	pairingRequest(t, http.MethodPost, tok, u, map[string]any{"device_name": "手机"}, a.handleRequestRemotePairing)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := pairingRequest(t, http.MethodGet, tok, u, nil, a.handleGetRemotePairing)
			if r.Code != 200 {
				t.Errorf("concurrent get=%d", r.Code)
			}
		}()
	}
	wg.Wait()
	rec = pairingRequest(t, http.MethodPost, tok, u, nil, a.handleApproveRemotePairing)
	if rec.Code != 200 || decodePairing(t, rec).Status != "approved" {
		t.Fatalf("approve=%d %s", rec.Code, rec.Body.String())
	}
}
