package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FengQiZihang/VoiceBridge/internal/protocol"
	"github.com/FengQiZihang/VoiceBridge/internal/relay"
)

func TestAcknowledgementRetryDoesNotRepeatInput(t *testing.T) {
	api := relay.New()
	var acknowledgements, inputs atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/desktop/result" && acknowledgements.Add(1) == 1 {
			http.Error(w, "temporary failure", 503)
			return
		}
		api.ServeHTTP(w, r)
	}))
	defer srv.Close()
	c, e := New(srv.URL, func(text, mode string) (string, string) {
		inputs.Add(1)
		if text != "中文 🙂\ntext" {
			t.Errorf("text %q", text)
		}
		return "done", "verified"
	})
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); c.Loop(ctx) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(3 * time.Second)
	var info protocol.Session
	for time.Now().Before(deadline) {
		c.mu.Lock()
		info = c.info
		c.mu.Unlock()
		if info.Invite != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if info.Invite == "" {
		t.Fatal("no session")
	}
	var paired struct {
		PhoneToken string `json:"phone_token"`
	}
	if e = c.remote(ctx, "pair", "POST", "", map[string]string{"invite": info.Invite, "label": "test"}, &paired); e != nil {
		t.Fatal(e)
	}
	if e = c.remote(ctx, "desktop/approve", "POST", info.DesktopToken, map[string]any{"phone_token": paired.PhoneToken, "approve": true}, nil); e != nil {
		t.Fatal(e)
	}
	body := map[string]string{"id": strings.Repeat("a", 32), "text": "中文 🙂\ntext"}
	var result protocol.Result
	deadline = time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		e = c.remote(ctx, "phone/send", "POST", paired.PhoneToken, body, &result)
		if e == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if e != nil {
		t.Fatal(e)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_ = c.remote(ctx, "phone/result?id="+body["id"], "GET", paired.PhoneToken, nil, &result)
		if result.State == "done" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if result.State != "done" || inputs.Load() != 1 || acknowledgements.Load() < 2 {
		t.Fatalf("result %+v inputs %d acks %d", result, inputs.Load(), acknowledgements.Load())
	}
	_ = c.remote(ctx, "phone/send", "POST", paired.PhoneToken, body, &result)
	if inputs.Load() != 1 {
		t.Fatal("duplicate input")
	}
}
func TestLocalControlRequiresTokenHostAndOrigin(t *testing.T) {
	c, _ := New("http://127.0.0.1:1", func(text, mode string) (string, string) { return "done", "ok" })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if e := c.Listen(ctx); e != nil {
		t.Fatal(e)
	}
	base := "http://" + c.localHost
	for _, tc := range []struct {
		token, host, origin string
		want                int
	}{{"", "", "", 401}, {c.localToken, "attacker.test", "", 403}, {c.localToken, "", "http://attacker.test", 403}, {c.localToken, "", "", 200}} {
		req, _ := http.NewRequest("GET", base+"/api/state", nil)
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		if tc.host != "" {
			req.Host = tc.host
		}
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		r, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		_, _ = io.Copy(io.Discard, r.Body)
		r.Body.Close()
		if r.StatusCode != tc.want {
			t.Fatalf("%+v got %d", tc, r.StatusCode)
		}
	}
	body, _ := json.Marshal(map[string]any{"paused": true, "mode": "clipboard"})
	req, _ := http.NewRequest("POST", base+"/api/settings", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+c.localToken)
	req.Header.Set("Content-Type", "application/json")
	r, e := http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	r.Body.Close()
	v := c.Snapshot()
	if !v.Paused || v.Mode != "clipboard" {
		t.Fatal(v)
	}
}

func TestExpiredDeliveryNeverCallsInput(t *testing.T) {
	api := relay.New()
	var delivered, inputs atomic.Int32
	results := make(chan protocol.Result, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/desktop/poll":
			if delivered.Add(1) == 1 {
				_ = json.NewEncoder(w).Encode(protocol.Event{Kind: "text", ID: strings.Repeat("e", 32), Text: "expired", ValidForMS: -1})
			} else {
				<-r.Context().Done()
			}
		case "/api/desktop/result":
			var result protocol.Result
			_ = json.NewDecoder(r.Body).Decode(&result)
			results <- result
			_, _ = w.Write([]byte("{}"))
		default:
			api.ServeHTTP(w, r)
		}
	}))
	defer srv.Close()
	c, _ := New(srv.URL, func(text, mode string) (string, string) { inputs.Add(1); return "done", "unexpected" })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); c.Loop(ctx) }()
	defer func() { cancel(); <-done }()
	select {
	case result := <-results:
		if result.State != "failed" || inputs.Load() != 0 {
			t.Fatalf("%+v inputs=%d", result, inputs.Load())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no expiry result")
	}
}

func TestRelayWaitIsExcludedFromTransitTime(t *testing.T) {
	api := relay.New()
	var delivered, inputs atomic.Int32
	results := make(chan protocol.Result, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/desktop/poll":
			if delivered.Add(1) == 1 {
				time.Sleep(1100 * time.Millisecond)
				_ = json.NewEncoder(w).Encode(protocol.Event{Kind: "text", ID: strings.Repeat("w", 32), Text: "valid after long wait", ValidForMS: 1000, WaitMS: 1100})
			} else {
				<-r.Context().Done()
			}
		case "/api/desktop/result":
			var result protocol.Result
			_ = json.NewDecoder(r.Body).Decode(&result)
			results <- result
			_, _ = w.Write([]byte("{}"))
		default:
			api.ServeHTTP(w, r)
		}
	}))
	defer srv.Close()
	c, _ := New(srv.URL, func(text, mode string) (string, string) { inputs.Add(1); return "done", "verified" })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); c.Loop(ctx) }()
	defer func() { cancel(); <-done }()
	select {
	case result := <-results:
		if result.State != "done" || inputs.Load() != 1 {
			t.Fatalf("%+v inputs=%d", result, inputs.Load())
		}
	case <-time.After(4 * time.Second):
		t.Fatal("no result")
	}
}

func TestHTTPSRelayAndAccessKey(t *testing.T) {
	key := strings.Repeat("s", 64)
	api := relay.NewWithAccessKey(key)
	var unexpectedKey atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sessions" && r.Header.Get("X-VoiceBridge-Key") != "" {
			unexpectedKey.Store(true)
		}
		api.ServeHTTP(w, r)
	}))
	defer srv.Close()
	c, err := NewWithAccessKey(srv.URL, key, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.HTTP.Transport = srv.Client().Transport
	var info protocol.Session
	if err = c.remote(context.Background(), "sessions", "POST", "", struct{}{}, &info); err != nil {
		t.Fatal(err)
	}
	if info.DesktopToken == "" {
		t.Fatal("no desktop token")
	}
	if err = c.remote(context.Background(), "health", "GET", "", nil, nil); err != nil {
		t.Fatal(err)
	}
	if unexpectedKey.Load() {
		t.Fatal("service key sent on an unrelated endpoint")
	}
	view, _ := json.Marshal(c.Snapshot())
	if bytes.Contains(view, []byte(key)) {
		t.Fatal("key leaked to local dashboard")
	}
	bad, _ := NewWithAccessKey(srv.URL, "wrong", nil)
	bad.HTTP.Transport = srv.Client().Transport
	if err = bad.remote(context.Background(), "sessions", "POST", "", struct{}{}, nil); err == nil {
		t.Fatal("wrong key accepted")
	}
}

func TestRedirectCannotForwardAccessKey(t *testing.T) {
	var reached atomic.Bool
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached.Store(true) }))
	defer destination.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	c, _ := NewWithAccessKey(source.URL, strings.Repeat("x", 64), nil)
	if err := c.remote(context.Background(), "sessions", "POST", "", struct{}{}, nil); err == nil {
		t.Fatal("redirect accepted")
	}
	if reached.Load() {
		t.Fatal("followed redirect while carrying credentials")
	}
}
