package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/FengQiZihang/VoiceBridge/internal/protocol"
	"github.com/FengQiZihang/VoiceBridge/internal/relay"
	"github.com/FengQiZihang/VoiceBridge/web"
	qrcode "github.com/skip2/go-qrcode"
)

type Sink func(text, mode string) (state, detail string)
type View struct {
	Online    bool            `json:"online"`
	Paired    bool            `json:"paired"`
	Paused    bool            `json:"paused"`
	Mode      string          `json:"mode"`
	InviteURL string          `json:"invite_url"`
	Pending   *protocol.Event `json:"pending"`
	Last      string          `json:"last"`
}
type Client struct {
	mu                          sync.Mutex
	base, localToken, localHost string
	accessKey                   string
	HTTP                        *http.Client
	info                        protocol.Session
	view                        View
	sink                        Sink
	cache                       map[string]protocol.Result
	Cancel                      context.CancelFunc
	Open                        func(string)
	URL                         string
}
type remoteError struct {
	code   int
	detail string
}

func (e *remoteError) Error() string { return e.detail }
func New(base string, sink Sink) (*Client, error) {
	return NewWithAccessKey(base, "", sink)
}
func NewWithAccessKey(base, accessKey string, sink Sink) (*Client, error) {
	u, e := url.Parse(strings.TrimRight(base, "/"))
	if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("请填写有效的 http:// 或 https:// 中继地址")
	}
	return &Client{base: u.String(), accessKey: accessKey, localToken: relay.Token(), HTTP: &http.Client{Timeout: 27 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, sink: sink, cache: map[string]protocol.Result{}, view: View{Mode: "paste"}}, nil
}
func (c *Client) remote(ctx context.Context, path, method, token string, body, out any) error {
	var reader io.Reader
	if body != nil {
		b, e := json.Marshal(body)
		if e != nil {
			return e
		}
		reader = bytes.NewReader(b)
	}
	req, e := http.NewRequestWithContext(ctx, method, c.base+"/api/"+path, reader)
	if e != nil {
		return e
	}
	req.Header.Set("Content-Type", "application/json")
	if path == "sessions" && c.accessKey != "" {
		req.Header.Set("X-VoiceBridge-Key", c.accessKey)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	r, e := c.HTTP.Do(req)
	if e != nil {
		return errors.New("无法连接中继，请检查网络")
	}
	defer r.Body.Close()
	if r.StatusCode >= 300 {
		var b struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b)
		return &remoteError{r.StatusCode, b.Error}
	}
	if out != nil {
		return json.NewDecoder(io.LimitReader(r.Body, 256<<10)).Decode(out)
	}
	_, _ = io.Copy(io.Discard, r.Body)
	return nil
}
func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
func (c *Client) setInvite() { c.view.InviteURL = c.base + "/#i=" + url.QueryEscape(c.info.Invite) }
func (c *Client) Loop(ctx context.Context) {
	defer func() {
		c.mu.Lock()
		token := c.info.DesktopToken
		c.mu.Unlock()
		if token != "" {
			quit, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = c.remote(quit, "desktop/session", "DELETE", token, nil, nil)
		}
	}()
	for ctx.Err() == nil {
		c.mu.Lock()
		info := c.info
		c.mu.Unlock()
		if info.DesktopToken == "" {
			var next protocol.Session
			if e := c.remote(ctx, "sessions", "POST", "", struct{}{}, &next); e != nil {
				c.mu.Lock()
				c.view.Last = "连接中继失败，正在重试。"
				var re *remoteError
				if errors.As(e, &re) && re.code == http.StatusUnauthorized {
					c.view.Last = "接入密钥无效，请检查配置后重新启动客户端。"
				}
				c.mu.Unlock()
				if !sleep(ctx, 3*time.Second) {
					return
				}
				continue
			}
			c.mu.Lock()
			c.info = next
			c.view.Online = true
			c.view.Paired = false
			c.view.Pending = nil
			c.setInvite()
			c.cache = map[string]protocol.Result{}
			info = next
			c.mu.Unlock()
		}
		var event protocol.Event
		started := time.Now()
		e := c.remote(ctx, "desktop/poll", "POST", info.DesktopToken, struct{}{}, &event)
		elapsed := time.Since(started)
		if e != nil {
			c.mu.Lock()
			c.view.Online = false
			var re *remoteError
			if errors.As(e, &re) && re.code == 401 {
				c.info = protocol.Session{}
				c.view.InviteURL = ""
				c.view.Pending = nil
				c.view.Paired = false
			}
			c.mu.Unlock()
			if !sleep(ctx, time.Second) {
				return
			}
			continue
		}
		c.mu.Lock()
		c.view.Online = true
		c.mu.Unlock()
		switch event.Kind {
		case "expired":
			c.mu.Lock()
			c.info = protocol.Session{}
			c.view.Online = false
			c.view.Paired = false
			c.view.Pending = nil
			c.view.InviteURL = ""
			c.mu.Unlock()
		case "pair":
			c.mu.Lock()
			c.view.Pending = &event
			c.mu.Unlock()
		case "text":
			c.mu.Lock()
			result, found := c.cache[event.ID]
			paused, mode := c.view.Paused, c.view.Mode
			c.mu.Unlock()
			if !found {
				result = protocol.Result{ID: event.ID}
				// Subtract time spent waiting at the relay from the measured round
				// trip. Wall clocks on the PC and relay need not agree.
				transit := elapsed - time.Duration(event.WaitMS)*time.Millisecond
				if event.ValidForMS <= 0 || event.ValidForMS > 15000 || event.WaitMS < 0 || transit > time.Duration(event.ValidForMS)*time.Millisecond {
					result.State = "failed"
					result.Detail = "文字投递已过期，未执行输入；请核对电脑后重新发送"
				} else if paused {
					result.State = "failed"
					result.Detail = "电脑已暂停接收，未执行输入"
				} else {
					result.State, result.Detail = c.sink(event.Text, mode)
				}
				c.mu.Lock()
				c.cache[event.ID] = result
				c.view.Last = result.Detail
				c.mu.Unlock()
			}
			// Retry acknowledgements only. Never re-execute the input operation.
			for ctx.Err() == nil {
				e = c.remote(ctx, "desktop/result", "POST", info.DesktopToken, result, nil)
				if e == nil {
					c.mu.Lock()
					c.view.Online = true
					c.mu.Unlock()
					break
				}
				var re *remoteError
				if errors.As(e, &re) && (re.code == 401 || re.code == 404) {
					break
				}
				c.mu.Lock()
				c.view.Online = false
				c.mu.Unlock()
				if !sleep(ctx, time.Second) {
					return
				}
			}
		}
	}
}
func (c *Client) TogglePause() { c.mu.Lock(); c.view.Paused = !c.view.Paused; c.mu.Unlock() }
func (c *Client) Snapshot() View {
	c.mu.Lock()
	defer c.mu.Unlock()
	v := c.view
	if v.Pending != nil {
		p := *v.Pending
		v.Pending = &p
	}
	return v
}

func (c *Client) Listen(ctx context.Context) error {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		return e
	}
	c.localHost = l.Addr().String()
	c.URL = "http://" + c.localHost + "/#t=" + c.localToken
	assets, _ := fs.Sub(web.Files, "desktop")
	files := http.FileServer(http.FS(assets))
	srv := &http.Server{ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' blob:; frame-ancestors 'none'; form-action 'none'; base-uri 'none'")
		if r.Host != c.localHost {
			http.Error(w, "invalid host", 403)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+c.localHost {
			http.Error(w, "invalid origin", 403)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			files.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Header.Get("Authorization") != "Bearer "+c.localToken {
			w.WriteHeader(401)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "请从托盘重新打开连接页"})
			return
		}
		fail := func(e error) {
			w.WriteHeader(400)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": e.Error()})
		}
		if r.URL.Path == "/api/state" && r.Method == "GET" {
			_ = json.NewEncoder(w).Encode(c.Snapshot())
			return
		}
		if r.URL.Path == "/api/qr" && r.Method == "GET" {
			v := c.Snapshot()
			if v.InviteURL == "" {
				fail(errors.New("正在连接中继"))
				return
			}
			png, e := qrcode.Encode(v.InviteURL, qrcode.Medium, 256)
			if e != nil {
				fail(e)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(png)
			return
		}
		if r.Method != "POST" || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			fail(errors.New("需要 JSON POST 请求"))
			return
		}
		c.mu.Lock()
		token := c.info.DesktopToken
		c.mu.Unlock()
		switch r.URL.Path {
		case "/api/approve":
			var b struct {
				PhoneToken string `json:"phone_token"`
				Approve    bool   `json:"approve"`
			}
			if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&b); e != nil {
				fail(e)
				return
			}
			if e := c.remote(r.Context(), "desktop/approve", "POST", token, b, nil); e != nil {
				fail(e)
				return
			}
			c.mu.Lock()
			c.view.Paired = b.Approve
			c.view.Pending = nil
			c.mu.Unlock()
		case "/api/settings":
			var b struct {
				Paused bool   `json:"paused"`
				Mode   string `json:"mode"`
			}
			if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&b); e != nil {
				fail(e)
				return
			}
			if b.Mode != "paste" && b.Mode != "clipboard" {
				fail(errors.New("无效的接收方式"))
				return
			}
			c.mu.Lock()
			c.view.Mode = b.Mode
			c.view.Paused = b.Paused
			c.mu.Unlock()
		case "/api/reset":
			var next struct {
				Invite string `json:"invite"`
			}
			if e := c.remote(r.Context(), "desktop/reset", "POST", token, struct{}{}, &next); e != nil {
				fail(e)
				return
			}
			c.mu.Lock()
			c.info.Invite = next.Invite
			c.view.Paired = false
			c.view.Pending = nil
			c.setInvite()
			c.mu.Unlock()
		case "/api/quit":
			if c.Cancel != nil {
				time.AfterFunc(100*time.Millisecond, c.Cancel)
			}
		default:
			w.WriteHeader(404)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
	})}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	go func() { _ = srv.Serve(l) }()
	return nil
}
func (c *Client) String() string { return fmt.Sprintf("VoiceBridge (%s)", c.base) }
