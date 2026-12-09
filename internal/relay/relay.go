package relay

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/FengQiZihang/VoiceBridge/internal/protocol"
)

const MaxMessages = 1024

type message struct {
	hash     [32]byte
	result   protocol.Result
	deadline time.Time
}
type session struct {
	info                    protocol.Session
	expires                 time.Time
	phone, candidate, label string
	approved                bool
	waiter                  chan protocol.Event
	lastPair                time.Time
	messages                map[string]*message
}
type bucket struct {
	count int
	since time.Time
}
type Server struct {
	mu               sync.Mutex
	sessions         map[string]*session
	limits           map[string]bucket
	now              func() time.Time
	accessKeyHash    [32]byte
	requireAccessKey bool
}

func New() *Server {
	return &Server{sessions: map[string]*session{}, limits: map[string]bucket{}, now: time.Now}
}

func NewWithAccessKey(key string) *Server {
	s := New()
	s.accessKeyHash = sha256.Sum256([]byte(key))
	s.requireAccessKey = true
	return s
}
func Token() string {
	b := make([]byte, 24)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}
func write(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, code int, detail string) {
	write(w, code, map[string]string{"error": detail})
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		fail(w, 415, "需要 JSON 请求")
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		fail(w, 400, "请求无效或内容过长")
		return false
	}
	if err := d.Decode(new(any)); err != io.EOF {
		fail(w, 400, "请求必须只有一个 JSON 对象")
		return false
	}
	return true
}
func (s *Server) clean() {
	now := s.now()
	for k, v := range s.sessions {
		if now.After(v.expires) {
			if v.waiter != nil {
				select {
				case v.waiter <- protocol.Event{Kind: "expired"}:
				default:
				}
			}
			delete(s.sessions, k)
		}
	}
	for k, v := range s.limits {
		if now.Sub(v.since) > time.Minute {
			delete(s.limits, k)
		}
	}
}
func (s *Server) allow(key string, max int) bool {
	if _, exists := s.limits[key]; !exists && len(s.limits) >= 8192 {
		return false
	}
	b := s.limits[key]
	if s.now().Sub(b.since) > time.Minute {
		b = bucket{since: s.now()}
	}
	b.count++
	s.limits[key] = b
	return b.count <= max
}

func remoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if forwarded := net.ParseIP(r.Header.Get("X-Real-IP")); forwarded != nil {
			return forwarded.String()
		}
	}
	return host
}
func (s *Server) auth(r *http.Request, phone bool) *session {
	t := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if len(t) != 48 {
		return nil
	}
	for _, v := range s.sessions {
		if (!phone && v.info.DesktopToken == t) || (phone && v.phone == t && v.approved) {
			return v
		}
	}
	return nil
}

// ServeHTTP deliberately never logs request bodies, authorization or invitation values.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != "GET" && r.Method != "POST" && r.Method != "DELETE" {
		fail(w, 405, "不支持的方法")
		return
	}
	if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host && o != "https://"+r.Host {
		fail(w, 403, "拒绝跨站请求")
		return
	}
	if r.Method == "GET" && r.URL.Path == "/api/health" {
		write(w, 200, map[string]string{"status": "ok"})
		return
	}
	if r.URL.Path == "/api/sessions" && s.requireAccessKey {
		provided := sha256.Sum256([]byte(r.Header.Get("X-VoiceBridge-Key")))
		if subtle.ConstantTimeCompare(provided[:], s.accessKeyHash[:]) != 1 {
			fail(w, http.StatusUnauthorized, "需要有效的中继接入密钥")
			return
		}
	}
	s.mu.Lock()
	s.clean()
	defer s.mu.Unlock()
	if r.URL.Path == "/api/sessions" && r.Method == "POST" {
		if !s.allow("create:"+remoteHost(r), 20) || len(s.sessions) >= 256 {
			fail(w, 429, "会话较多，请稍后重试")
			return
		}
		var body struct{}
		if !decode(w, r, &body) {
			return
		}
		exp := s.now().Add(12 * time.Hour)
		info := protocol.Session{ID: Token(), DesktopToken: Token(), Invite: Token(), ExpiresAt: exp.UTC().Format(time.RFC3339)}
		s.sessions[info.ID] = &session{info: info, expires: exp, messages: map[string]*message{}}
		write(w, 201, info)
		return
	}
	if r.URL.Path == "/api/pair" && r.Method == "POST" {
		if !s.allow("pair:"+remoteHost(r), 30) {
			fail(w, 429, "申请过于频繁，请稍后重试")
			return
		}
		var b struct {
			Invite string `json:"invite"`
			Label  string `json:"label"`
		}
		if !decode(w, r, &b) {
			return
		}
		for _, v := range s.sessions {
			if v.info.Invite == b.Invite {
				if v.phone != "" || v.candidate != "" {
					fail(w, 409, "已有手机配对或等待确认，请在电脑重置绑定")
					return
				}
				if len(b.Label) > 120 {
					fail(w, 400, "设备名称过长")
					return
				}
				v.candidate = Token()
				v.label = b.Label
				if v.waiter != nil {
					select {
					case v.waiter <- protocol.Event{Kind: "pair", PhoneToken: v.candidate, Label: v.label}:
					default:
					}
				}
				write(w, 201, map[string]string{"phone_token": v.candidate})
				return
			}
		}
		fail(w, 404, "邀请无效或会话已结束")
		return
	}
	if r.URL.Path == "/api/pair/status" && r.Method == "GET" {
		t := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		for _, v := range s.sessions {
			if len(t) == 48 && v.candidate == t {
				write(w, 200, map[string]any{"paired": false, "online": v.waiter != nil})
				return
			}
			if len(t) == 48 && v.phone == t && v.approved {
				write(w, 200, map[string]any{"paired": true, "online": v.waiter != nil})
				return
			}
		}
		fail(w, 401, "配对已结束，请重新扫码")
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/desktop/") {
		v := s.auth(r, false)
		if v == nil {
			fail(w, 401, "电脑会话已失效")
			return
		}
		switch {
		case r.URL.Path == "/api/desktop/poll" && r.Method == "POST":
			var b struct{}
			if !decode(w, r, &b) {
				return
			}
			if v.waiter != nil {
				fail(w, 409, "接收请求已存在")
				return
			}
			if v.candidate != "" && s.now().Sub(v.lastPair) > 2*time.Second {
				v.lastPair = s.now()
				write(w, 200, protocol.Event{Kind: "pair", PhoneToken: v.candidate, Label: v.label})
				return
			}
			ch := make(chan protocol.Event, 1)
			v.waiter = ch
			started := time.Now()
			s.mu.Unlock()
			var event protocol.Event
			select {
			case event = <-ch:
			case <-r.Context().Done():
				event.Kind = "idle"
			case <-time.After(20 * time.Second):
				event.Kind = "idle"
			}
			s.mu.Lock()
			if v.waiter == ch {
				v.waiter = nil
			}
			if event.Kind == "text" {
				event.WaitMS = time.Since(started).Milliseconds()
				if m := v.messages[event.ID]; m != nil {
					event.ValidForMS = m.deadline.Add(-10 * time.Second).Sub(s.now()).Milliseconds()
				}
			}
			write(w, 200, event)
			return
		case r.URL.Path == "/api/desktop/approve" && r.Method == "POST":
			var b struct {
				PhoneToken string `json:"phone_token"`
				Approve    bool   `json:"approve"`
			}
			if !decode(w, r, &b) {
				return
			}
			if b.PhoneToken == "" || b.PhoneToken != v.candidate {
				fail(w, 409, "申请已变化")
				return
			}
			if b.Approve {
				v.phone = v.candidate
				v.approved = true
			}
			v.candidate = ""
			v.label = ""
			write(w, 200, map[string]bool{"ok": true})
			return
		case r.URL.Path == "/api/desktop/reset" && r.Method == "POST":
			var b struct{}
			if !decode(w, r, &b) {
				return
			}
			v.phone = ""
			v.candidate = ""
			v.approved = false
			v.info.Invite = Token()
			write(w, 200, map[string]string{"invite": v.info.Invite})
			return
		case r.URL.Path == "/api/desktop/result" && r.Method == "POST":
			var b protocol.Result
			if !decode(w, r, &b) {
				return
			}
			m := v.messages[b.ID]
			if m == nil {
				fail(w, 404, "未知消息")
				return
			}
			if b.State != "done" && b.State != "failed" && b.State != "unknown" {
				fail(w, 400, "无效结果")
				return
			}
			if len(b.Detail) > 1024 {
				fail(w, 400, "结果过长")
				return
			}
			if m.result.State == "pending" || m.result.State == "unknown" {
				m.result = b
			}
			write(w, 200, m.result)
			return
		case r.URL.Path == "/api/desktop/session" && r.Method == "DELETE":
			delete(s.sessions, v.info.ID)
			if v.waiter != nil {
				select {
				case v.waiter <- protocol.Event{Kind: "expired"}:
				default:
				}
			}
			write(w, 200, map[string]bool{"ok": true})
			return
		}
	}
	if strings.HasPrefix(r.URL.Path, "/api/phone/") {
		v := s.auth(r, true)
		if v == nil {
			fail(w, 401, "手机尚未绑定或会话已结束")
			return
		}
		switch {
		case r.URL.Path == "/api/phone/send" && r.Method == "POST":
			var b struct {
				ID   string `json:"id"`
				Text string `json:"text"`
			}
			if !decode(w, r, &b) {
				return
			}
			if len(b.ID) < 16 || len(b.ID) > 80 || strings.TrimSpace(b.Text) == "" || !utf8.ValidString(b.Text) || strings.ContainsRune(b.Text, 0) || len(b.Text) > 180000 {
				fail(w, 400, "发送编号或文字无效，正文最多 180000 字节")
				return
			}
			hash := sha256.Sum256([]byte(b.Text))
			if m := v.messages[b.ID]; m != nil {
				if m.hash != hash {
					fail(w, 409, "同一发送编号不能更换正文")
					return
				}
				write(w, 200, s.result(m))
				return
			}
			if len(v.messages) >= MaxMessages {
				fail(w, 409, "本次会话已达消息上限，请重启电脑端重新配对")
				return
			}
			for _, m := range v.messages {
				if s.result(m).State == "pending" {
					fail(w, 409, "上一条消息仍在处理，请先核对结果")
					return
				}
			}
			if v.waiter == nil {
				fail(w, 409, "电脑暂时离线或正在处理，请稍后发送；原文已保留")
				return
			}
			m := &message{hash: hash, result: protocol.Result{ID: b.ID, State: "pending", Detail: "等待电脑执行"}, deadline: s.now().Add(25 * time.Second)}
			select {
			case v.waiter <- protocol.Event{Kind: "text", ID: b.ID, Text: b.Text}:
				v.messages[b.ID] = m
				write(w, 202, m.result)
			default:
				fail(w, 409, "电脑正忙，请稍后发送")
			}
			return
		case r.URL.Path == "/api/phone/result" && r.Method == "GET":
			m := v.messages[r.URL.Query().Get("id")]
			if m == nil {
				fail(w, 404, "查不到此编号；请先查看电脑，不能据此认定未粘贴")
				return
			}
			write(w, 200, s.result(m))
			return
		}
	}
	fail(w, 404, "接口不存在")
}
func (s *Server) result(m *message) protocol.Result {
	if m.result.State == "pending" && s.now().After(m.deadline) {
		m.result.State = "unknown"
		m.result.Detail = "执行结果未知，请先查看电脑，勿直接重复发送"
	}
	return m.result
}

func (s *Server) RunCleanup(stop <-chan struct{}) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			s.mu.Lock()
			s.clean()
			s.mu.Unlock()
		case <-stop:
			return
		}
	}
}
