package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FengQiZihang/VoiceBridge/internal/protocol"
)

type fixture struct {
	t       *testing.T
	relay   *Server
	server  *httptest.Server
	session protocol.Session
	phone   string
}

func (f *fixture) call(method, path, token string, body any) (int, []byte) {
	f.t.Helper()
	var data []byte
	if body != nil {
		data, _ = json.Marshal(body)
	}
	req, _ := http.NewRequest(method, f.server.URL+"/api/"+path, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	r, e := f.server.Client().Do(req)
	if e != nil {
		f.t.Fatal(e)
	}
	defer r.Body.Close()
	var out bytes.Buffer
	_, _ = out.ReadFrom(r.Body)
	return r.StatusCode, out.Bytes()
}
func setup(t *testing.T) *fixture {
	t.Helper()
	s := New()
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	f := &fixture{t: t, relay: s, server: server}
	code, b := f.call("POST", "sessions", "", struct{}{})
	if code != 201 {
		t.Fatalf("create %d %s", code, b)
	}
	_ = json.Unmarshal(b, &f.session)
	return f
}
func (f *fixture) pair() {
	f.t.Helper()
	code, b := f.call("POST", "pair", "", map[string]string{"invite": f.session.Invite, "label": "测试手机"})
	if code != 201 {
		f.t.Fatalf("pair %d %s", code, b)
	}
	var out map[string]string
	_ = json.Unmarshal(b, &out)
	f.phone = out["phone_token"]
	code, b = f.call("POST", "desktop/approve", f.session.DesktopToken, map[string]any{"phone_token": f.phone, "approve": true})
	if code != 200 {
		f.t.Fatalf("approve %d %s", code, b)
	}
}
func (f *fixture) poll() <-chan protocol.Event {
	f.t.Helper()
	ch := make(chan protocol.Event, 1)
	go func() {
		code, b := f.call("POST", "desktop/poll", f.session.DesktopToken, struct{}{})
		var event protocol.Event
		if code != 200 {
			event.Kind = "error"
		}
		_ = json.Unmarshal(b, &event)
		ch <- event
	}()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		f.relay.mu.Lock()
		waiting := f.relay.sessions[f.session.ID].waiter != nil
		f.relay.mu.Unlock()
		if waiting {
			return ch
		}
		time.Sleep(time.Millisecond)
	}
	f.t.Fatal("poll not waiting")
	return ch
}

func TestDeliveryRequiresApprovalAndLiveReceiver(t *testing.T) {
	f := setup(t)
	if code, _ := f.call("POST", "phone/send", "bad", map[string]string{"id": strings.Repeat("a", 32), "text": "hello"}); code != 401 {
		t.Fatal(code)
	}
	f.pair()
	body := map[string]string{"id": strings.Repeat("a", 32), "text": "中文 English 🙂\n第二行"}
	if code, _ := f.call("POST", "phone/send", f.phone, body); code != 409 {
		t.Fatalf("offline %d", code)
	}
	events := f.poll()
	if code, b := f.call("POST", "phone/send", f.phone, body); code != 202 {
		t.Fatalf("send %d %s", code, b)
	}
	event := <-events
	if event.Kind != "text" || event.Text != body["text"] {
		t.Fatalf("event %+v", event)
	}
	if code, b := f.call("POST", "phone/send", f.phone, body); code != 200 || !bytes.Contains(b, []byte("pending")) {
		t.Fatalf("retry %d %s", code, b)
	}
	result := protocol.Result{ID: body["id"], State: "done", Detail: "已执行"}
	if code, _ := f.call("POST", "desktop/result", f.session.DesktopToken, result); code != 200 {
		t.Fatal(code)
	}
	if code, b := f.call("GET", "phone/result?id="+body["id"], f.phone, nil); code != 200 || !bytes.Contains(b, []byte("done")) {
		t.Fatalf("result %d %s", code, b)
	}
	if code, b := f.call("POST", "phone/send", f.phone, body); code != 200 || !bytes.Contains(b, []byte("done")) {
		t.Fatalf("done retry %d %s", code, b)
	}
	body["text"] = "不同正文"
	if code, _ := f.call("POST", "phone/send", f.phone, body); code != 409 {
		t.Fatalf("id collision %d", code)
	}
}
func TestConcurrentRetriesDispatchOnce(t *testing.T) {
	f := setup(t)
	f.pair()
	events := f.poll()
	body := map[string]string{"id": strings.Repeat("b", 32), "text": "once"}
	var wg sync.WaitGroup
	codes := make(chan int, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); code, _ := f.call("POST", "phone/send", f.phone, body); codes <- code }()
	}
	wg.Wait()
	close(codes)
	created := 0
	for c := range codes {
		if c == 202 {
			created++
		} else if c != 200 {
			t.Fatal(c)
		}
	}
	if created != 1 {
		t.Fatalf("created %d", created)
	}
	if e := <-events; e.Text != "once" {
		t.Fatal(e)
	}
}
func TestUnknownResultIsNeverRequeued(t *testing.T) {
	f := setup(t)
	f.pair()
	events := f.poll()
	body := map[string]string{"id": strings.Repeat("c", 32), "text": "once"}
	_, _ = f.call("POST", "phone/send", f.phone, body)
	<-events
	f.relay.mu.Lock()
	f.relay.sessions[f.session.ID].messages[body["id"]].deadline = time.Now().Add(-time.Second)
	f.relay.mu.Unlock()
	if code, b := f.call("POST", "phone/send", f.phone, body); code != 200 || !bytes.Contains(b, []byte("unknown")) {
		t.Fatalf("%d %s", code, b)
	}
	result := protocol.Result{ID: body["id"], State: "done", Detail: "late acknowledgement"}
	_, _ = f.call("POST", "desktop/result", f.session.DesktopToken, result)
	if _, b := f.call("GET", "phone/result?id="+body["id"], f.phone, nil); !bytes.Contains(b, []byte("done")) {
		t.Fatal(string(b))
	}
}
func TestResetAndExpirationRevokeCredentials(t *testing.T) {
	f := setup(t)
	f.pair()
	code, b := f.call("POST", "desktop/reset", f.session.DesktopToken, struct{}{})
	if code != 200 {
		t.Fatal(code, string(b))
	}
	if code, _ := f.call("GET", "pair/status", f.phone, nil); code != 401 {
		t.Fatal(code)
	}
	if code, _ := f.call("POST", "pair", "", map[string]string{"invite": f.session.Invite}); code != 404 {
		t.Fatal(code)
	}
	f.relay.mu.Lock()
	f.relay.sessions[f.session.ID].expires = time.Now().Add(-time.Second)
	f.relay.mu.Unlock()
	if code, _ := f.call("POST", "desktop/poll", f.session.DesktopToken, struct{}{}); code != 401 {
		t.Fatal(code)
	}
}
func TestPairRejectionAndRoleSeparation(t *testing.T) {
	f := setup(t)
	_, b := f.call("POST", "pair", "", map[string]string{"invite": f.session.Invite})
	var p map[string]string
	_ = json.Unmarshal(b, &p)
	phone := p["phone_token"]
	if code, _ := f.call("POST", "phone/send", phone, map[string]string{"id": strings.Repeat("x", 32), "text": "no"}); code != 401 {
		t.Fatal(code)
	}
	if code, _ := f.call("POST", "desktop/poll", phone, struct{}{}); code != 401 {
		t.Fatal(code)
	}
	if code, _ := f.call("POST", "desktop/approve", f.session.DesktopToken, map[string]any{"phone_token": phone, "approve": false}); code != 200 {
		t.Fatal(code)
	}
	if code, _ := f.call("GET", "pair/status", phone, nil); code != 401 {
		t.Fatal(code)
	}
}
func TestBoundariesAndOrigin(t *testing.T) {
	f := setup(t)
	f.pair()
	for _, text := range []string{" ", "nul\x00text", strings.Repeat("中", 60001)} {
		code, _ := f.call("POST", "phone/send", f.phone, map[string]string{"id": strings.Repeat("d", 32), "text": text})
		if code != 400 {
			t.Fatalf("size %d => %d", len(text), code)
		}
	}
	req := httptest.NewRequest("POST", "http://relay/api/sessions", strings.NewReader("{}"))
	req.Header.Set("Origin", "http://attacker")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.relay.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	for i := 0; i < 21; i++ {
		req := httptest.NewRequest("POST", "http://relay/api/sessions", strings.NewReader("{}"))
		req.RemoteAddr = fmt.Sprintf("192.0.2.1:%d", 4000+i)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		f.relay.ServeHTTP(w, req)
		if i == 20 && w.Code != 429 {
			t.Fatalf("rate limit %d", w.Code)
		}
	}
}
func TestCanceledPollDoesNotRemainOnline(t *testing.T) {
	f := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "POST", f.server.URL+"/api/desktop/poll", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+f.session.DesktopToken)
	req.Header.Set("Content-Type", "application/json")
	done := make(chan struct{})
	go func() {
		defer close(done)
		r, e := f.server.Client().Do(req)
		if e == nil {
			r.Body.Close()
		}
	}()
	for i := 0; i < 100; i++ {
		f.relay.mu.Lock()
		waiting := f.relay.sessions[f.session.ID].waiter != nil
		f.relay.mu.Unlock()
		if waiting {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	for i := 0; i < 100; i++ {
		f.relay.mu.Lock()
		waiting := f.relay.sessions[f.session.ID].waiter != nil
		f.relay.mu.Unlock()
		if !waiting {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("canceled poll left online")
}

func TestServiceAccessKeyIsRequiredBeforeCreatingSessions(t *testing.T) {
	key := strings.Repeat("k", 64)
	s := NewWithAccessKey(key)
	for _, supplied := range []string{"", "wrong", key} {
		r := httptest.NewRequest("POST", "https://relay/api/sessions", strings.NewReader("{}"))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-VoiceBridge-Key", supplied)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		want := 401
		if supplied == key {
			want = 201
		}
		if w.Code != want {
			t.Fatalf("status=%d want=%d", w.Code, want)
		}
		if strings.Contains(w.Body.String(), key) {
			t.Fatal("service key leaked in response")
		}
		if supplied != key && len(s.sessions) != 0 {
			t.Fatal("unauthorized caller allocated a session")
		}
	}
}
