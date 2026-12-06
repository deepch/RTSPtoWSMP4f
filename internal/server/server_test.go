package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/deepch/vdk/av"
	"github.com/deepch/vdk/av/relay"
)

// source is a fake relay.Source that loops the fixture until closed.
type source struct {
	f       fixture
	packets chan *av.Packet
	signals chan int
	done    chan struct{}
	once    sync.Once
}

func newSource(f fixture) *source {
	s := &source{f: f, packets: make(chan *av.Packet), signals: make(chan int), done: make(chan struct{})}
	go func() {
		var offset time.Duration
		for {
			for _, p := range f.packets {
				p := p
				p.Time += offset
				select {
				case s.packets <- &p:
				case <-s.done:
					return
				}
				if p.Idx == 0 {
					time.Sleep(5 * time.Millisecond)
				}
			}
			offset += 12 * 40 * time.Millisecond
		}
	}()
	return s
}
func (s *source) Codecs() []av.CodecData     { return s.f.codecs }
func (s *source) Packets() <-chan *av.Packet { return s.packets }
func (s *source) Signals() <-chan int        { return s.signals }
func (s *source) Close()                     { s.once.Do(func() { close(s.done) }) }

type env struct {
	t   *testing.T
	srv *httptest.Server
	hub *relay.Hub
}

func newEnv(t *testing.T, opts Options, streams map[string]relay.Config) *env {
	t.Helper()
	f := loadFixture(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	hub := relay.NewHub(ctx, relay.Options{
		Dial: func(cfg relay.Config) (relay.Source, error) {
			if strings.Contains(cfg.URL, "offline") {
				return nil, errors.New("dial tcp: connection refused")
			}
			return newSource(f), nil
		},
		RetryDelay:   20 * time.Millisecond,
		CodecTimeout: 300 * time.Millisecond,
		Logf:         t.Logf,
	})
	for name, c := range streams {
		if err := hub.Add(name, c); err != nil {
			t.Fatal(err)
		}
	}
	web := os.DirFS("../../web")
	if opts.Web == nil {
		opts.Web = web
	}
	s, err := New(ctx, hub, opts)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s)
	t.Cleanup(func() {
		srv.Close()
		cancel()
		hub.Wait()
	})
	return &env{t: t, srv: srv, hub: hub}
}

func (e *env) get(path string) *http.Response {
	e.t.Helper()
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Get(e.srv.URL + path)
	if err != nil {
		e.t.Fatal(err)
	}
	return res
}

// dial opens the WebSocket and reads n messages.
func (e *env) dial(path string, n int) ([][]byte, *websocket.Conn, error) {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(e.srv.URL, "http")+path, nil)
	if err != nil {
		return nil, nil, err
	}
	c.SetReadLimit(1 << 20)
	var msgs [][]byte
	for len(msgs) < n {
		_, b, err := c.Read(ctx)
		if err != nil {
			c.CloseNow()
			return msgs, nil, err
		}
		msgs = append(msgs, b)
	}
	return msgs, c, nil
}

func TestWebSocket(t *testing.T) {
	e := newEnv(t, Options{}, map[string]relay.Config{
		"cam":  {URL: "rtsp://cam/1"},
		"lazy": {URL: "rtsp://cam/2", OnDemand: true},
	})
	for _, path := range []string{"/stream/ws/cam", "/stream/ws/lazy", "/ws/live?suuid=cam", "/ws/cam", "/stream/ws?url=rtsp%3A%2F%2Fother%2F3"} {
		msgs, c, err := e.dial(path, 6)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		c.Close(websocket.StatusNormalClosure, "")
		if msgs[0][0] != MsgCodecs || !strings.HasPrefix(string(msgs[0][1:]), "avc1.") {
			t.Errorf("%s: codecs message %q", path, msgs[0])
		}
		if string(msgs[1][4:8]) != "ftyp" {
			t.Errorf("%s: no init segment", path)
		}
		for _, m := range msgs[2:] {
			if string(m[4:8]) != "styp" && string(m[4:8]) != "moof" {
				t.Errorf("%s: fragment starts with %q", path, m[4:8])
			}
		}
	}
}

func TestWebSocketErrors(t *testing.T) {
	e := newEnv(t, Options{}, map[string]relay.Config{
		"down": {URL: "rtsp://offline/1"},
		"one":  {URL: "rtsp://cam/1", MaxViewers: 1},
	})
	if res := e.get("/stream/ws/nope"); res.StatusCode != http.StatusNotFound {
		t.Errorf("unknown stream: %d", res.StatusCode)
	}
	if res := e.get("/stream/ws"); res.StatusCode != http.StatusBadRequest {
		t.Errorf("no url: %d", res.StatusCode)
	}
	_, _, err := e.dial("/stream/ws/down", 1)
	if code := websocket.CloseStatus(err); code != 4502 || !strings.Contains(err.Error(), "connection refused") {
		t.Errorf("offline camera: %v", err)
	}

	_, first, err := e.dial("/stream/ws/one", 3)
	if err != nil {
		t.Fatal(err)
	}
	defer first.CloseNow()
	_, _, err = e.dial("/stream/ws/one", 1)
	if code := websocket.CloseStatus(err); code != 4429 {
		t.Errorf("second viewer: %v", err)
	}
	first.Close(websocket.StatusNormalClosure, "")
	eventually(t, "slot freed", func() bool {
		_, c, err := e.dial("/stream/ws/one", 3)
		if c != nil {
			c.CloseNow()
		}
		return err == nil
	})
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestPages(t *testing.T) {
	e := newEnv(t, Options{}, map[string]relay.Config{
		"b": {URL: "rtsp://cam/1", OnDemand: true},
		"a": {URL: "rtsp://cam/2", OnDemand: true},
	})
	if res := e.get("/"); res.StatusCode != http.StatusFound || res.Header.Get("Location") != "/stream/player/a" {
		t.Errorf("/ -> %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	if res := e.get("/player/b"); res.StatusCode != http.StatusFound || res.Header.Get("Location") != "/stream/player/b" {
		t.Errorf("legacy player -> %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	for path, want := range map[string]string{
		"/stream/player/a":         `window.STREAM = "a"`,
		"/stream/player/a?embed=1": "overflow-hidden",
		"/?url=rtsp%3A%2F%2Fx%2F1": `window.RTSP_URL = "rtsp://x/1"`,
		"/grid":                    `/stream/player/b?embed=1`,
		"/grid?streams=b,zz":       "1 camera",
		"/static/js/app.js":        "MediaSource",
		"/static/css/app.css":      "tailwindcss",
	} {
		res := e.get(path)
		var b strings.Builder
		buf := make([]byte, 64<<10)
		for {
			n, err := res.Body.Read(buf)
			b.Write(buf[:n])
			if err != nil {
				break
			}
		}
		if res.StatusCode != http.StatusOK || !strings.Contains(b.String(), want) {
			t.Errorf("%s: %d, no %q", path, res.StatusCode, want)
		}
	}
	if res := e.get("/stream/player/zz"); res.StatusCode != http.StatusNotFound {
		t.Errorf("unknown player: %d", res.StatusCode)
	}

	var list []StreamInfo
	res := e.get("/streams")
	if err := json.NewDecoder(res.Body).Decode(&list); err != nil || len(list) != 2 || list[0].Name != "a" || !list[0].OnDemand {
		t.Errorf("/streams = %+v, %v", list, err)
	}
}

func TestEmptyIndex(t *testing.T) {
	e := newEnv(t, Options{}, nil)
	res := e.get("/")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("/ -> %d", res.StatusCode)
	}
}

func TestCORS(t *testing.T) {
	e := newEnv(t, Options{CORSOrigins: []string{"https://app.example"}}, map[string]relay.Config{"cam": {URL: "rtsp://cam/1"}})
	req, _ := http.NewRequest(http.MethodGet, e.srv.URL+"/streams", nil)
	req.Header.Set("Origin", "https://app.example")
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.Header.Get("Access-Control-Allow-Origin") != "https://app.example" {
		t.Errorf("allowed origin: %v %v", err, res.Header)
	}
	req.Header.Set("Origin", "https://evil.example")
	res, err = http.DefaultClient.Do(req)
	if err != nil || res.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("other origin: %v %v", err, res.Header)
	}

	// the WebSocket checks the origin too
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ws := "ws" + strings.TrimPrefix(e.srv.URL, "http") + "/stream/ws/cam"
	h := http.Header{"Origin": {"https://evil.example"}}
	if _, _, err := websocket.Dial(ctx, ws, &websocket.DialOptions{HTTPHeader: h}); err == nil {
		t.Error("websocket from another origin accepted")
	}
	h.Set("Origin", "https://app.example")
	c, _, err := websocket.Dial(ctx, ws, &websocket.DialOptions{HTTPHeader: h})
	if err != nil {
		t.Fatalf("websocket from the allowed origin: %v", err)
	}
	c.CloseNow()
}

func TestAPIOnlyWithoutWeb(t *testing.T) {
	ctx := t.Context()
	hub := relay.NewHub(ctx, relay.Options{})
	s, err := New(ctx, hub, Options{})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("/ without web: %d", rec.Code)
	}
}
