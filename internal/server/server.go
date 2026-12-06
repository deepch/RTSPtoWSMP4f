// Package server is the HTTP side: the player pages, the stream list and
// the WebSocket that carries fragmented MP4 to the browser.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/deepch/vdk/av/relay"
)

// Options configure the server.
type Options struct {
	// CORSOrigins are the allowed origins, for CORS and for the WebSocket
	// origin check. Empty allows any origin.
	CORSOrigins []string
	// Web holds templates/ and static/. Nil serves the API only.
	Web fs.FS
	// NoPacketTimeout closes a viewer that got nothing for this long, e.g.
	// while the camera cannot be reached. Default 30s.
	NoPacketTimeout time.Duration
	// WriteTimeout closes a viewer whose browser does not take a message
	// for this long. Default 10s.
	WriteTimeout time.Duration
}

// Server serves HTTP. Create it with New.
type Server struct {
	ctx  context.Context
	hub  *relay.Hub
	opts Options
	tmpl *template.Template
	mux  *http.ServeMux

	mu      sync.Mutex
	viewers map[*relay.Stream]int // for max_viewers
}

// ErrTooManyViewers is returned when a stream has max_viewers viewers.
var ErrTooManyViewers = errors.New("stream has the maximum number of viewers")

// New builds the handler. Viewer sessions end when ctx is cancelled.
func New(ctx context.Context, hub *relay.Hub, opts Options) (*Server, error) {
	if opts.NoPacketTimeout <= 0 {
		opts.NoPacketTimeout = 30 * time.Second
	}
	if opts.WriteTimeout <= 0 {
		opts.WriteTimeout = 10 * time.Second
	}
	s := &Server{ctx: ctx, hub: hub, opts: opts, mux: http.NewServeMux(), viewers: map[*relay.Stream]int{}}

	s.mux.HandleFunc("GET /streams", s.list)
	s.mux.HandleFunc("GET /stream/ws/{uuid}", s.wsStream)
	s.mux.HandleFunc("GET /stream/ws", s.wsURL)
	// The WebSocket path of the previous versions, used by existing pages.
	s.mux.HandleFunc("GET /ws/live", s.wsLegacy)
	s.mux.HandleFunc("GET /ws/{uuid}", s.wsLegacy)
	if opts.Web != nil {
		tmpl, err := template.ParseFS(opts.Web, "templates/*.tmpl")
		if err != nil {
			return nil, err
		}
		static, err := fs.Sub(opts.Web, "static")
		if err != nil {
			return nil, err
		}
		s.tmpl = tmpl
		s.mux.HandleFunc("GET /{$}", s.index)
		s.mux.HandleFunc("GET /stream/player/{uuid}", s.player)
		s.mux.HandleFunc("GET /player/{uuid}", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/stream/player/"+url.PathEscape(r.PathValue("uuid")), http.StatusFound)
		})
		s.mux.HandleFunc("GET /grid", s.grid)
		s.mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	}
	return s, nil
}

// ServeHTTP applies CORS and routes the request.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	if origin := r.Header.Get("Origin"); len(s.opts.CORSOrigins) == 0 {
		h.Set("Access-Control-Allow-Origin", "*")
	} else if origin != "" && s.originAllowed(origin) {
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Access-Control-Allow-Credentials", "true")
		h.Add("Vary", "Origin")
	}
	h.Set("Access-Control-Allow-Headers", "Origin, X-Requested-With, Content-Type, Accept, Authorization")
	h.Set("Access-Control-Allow-Methods", "GET, OPTIONS")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) originAllowed(origin string) bool {
	return slices.Contains(s.opts.CORSOrigins, origin) || slices.Contains(s.opts.CORSOrigins, "*")
}

func (s *Server) names() []string {
	names := s.hub.Names()
	sort.Strings(names)
	return names
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	names := s.names()
	w.Header().Set("Cache-Control", "no-store")
	u := r.URL.Query().Get("url")
	if len(names) > 0 && u == "" {
		// 302, not 301: browsers cache 301 forever and the list may change.
		http.Redirect(w, r, "/stream/player/"+url.PathEscape(names[0]), http.StatusFound)
		return
	}
	// With ?url= the page plays that RTSP URL through /stream/ws?url=.
	s.render(w, "player.tmpl", map[string]any{"URL": u, "Streams": names})
}

func (s *Server) player(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("uuid")
	if _, ok := s.hub.Get(name); !ok {
		http.Error(w, relay.ErrNotFound.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, "player.tmpl", map[string]any{
		"Stream":  name,
		"Streams": s.names(),
		// ?embed=1 is the bare player for an iframe: the grid page and
		// other sites.
		"Embed": r.URL.Query().Has("embed"),
	})
}

// grid shows every stream, or those in ?streams=a,b, on one page.
func (s *Server) grid(w http.ResponseWriter, r *http.Request) {
	names := s.names()
	if want := r.URL.Query().Get("streams"); want != "" {
		var picked []string
		for _, n := range strings.Split(want, ",") {
			if _, ok := s.hub.Get(n); ok {
				picked = append(picked, n)
			}
		}
		names = picked
	}
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, "grid.tmpl", map[string]any{"Streams": names})
}

func (s *Server) render(w http.ResponseWriter, name string, data any) {
	if err := s.tmpl.ExecuteTemplate(w, name, data); err != nil {
		log.Printf("http: render %s: %v", name, err)
	}
}

// StreamInfo is an element of GET /streams.
type StreamInfo struct {
	Name     string `json:"name"`
	OnDemand bool   `json:"on_demand"`
	Running  bool   `json:"running"`
	Viewers  int    `json:"viewers"`
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	out := []StreamInfo{}
	for _, n := range s.names() {
		st, ok := s.hub.Get(n)
		if !ok {
			continue
		}
		out = append(out, StreamInfo{Name: n, OnDemand: st.OnDemand(), Running: st.Running(), Viewers: st.Viewers()})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) wsStream(w http.ResponseWriter, r *http.Request) {
	st, ok := s.hub.Get(r.PathValue("uuid"))
	if !ok {
		http.Error(w, relay.ErrNotFound.Error(), http.StatusNotFound)
		return
	}
	s.serveWS(w, r, st)
}

// wsLegacy is /ws/live?suuid=NAME and /ws/NAME.
func (s *Server) wsLegacy(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("suuid")
	if name == "" {
		name = r.PathValue("uuid")
	}
	st, ok := s.hub.Get(name)
	if !ok {
		http.Error(w, relay.ErrNotFound.Error(), http.StatusNotFound)
		return
	}
	s.serveWS(w, r, st)
}

// wsURL plays any RTSP URL given as ?url=. The stream is created on demand
// and forgotten when its last viewer leaves.
func (s *Server) wsURL(w http.ResponseWriter, r *http.Request) {
	u := r.URL.Query().Get("url")
	if u == "" {
		http.Error(w, "url is required", http.StatusBadRequest)
		return
	}
	s.serveWS(w, r, s.hub.Ephemeral(u))
}

// serveWS upgrades the request and streams to it. Errors before the first
// media message are sent as the close reason, so the player can show them.
func (s *Server) serveWS(w http.ResponseWriter, r *http.Request, st *relay.Stream) {
	conn, err := websocket.Accept(w, r, s.acceptOptions())
	if err != nil {
		return // Accept has written the HTTP error
	}
	conn.SetReadLimit(4096)
	ctx := conn.CloseRead(s.ctx) // answers pings, notices the browser leaving
	defer conn.CloseNow()

	codecs, err := st.Codecs(ctx)
	if err != nil {
		closeWith(conn, err)
		return
	}
	if !s.acquire(st) {
		closeWith(conn, ErrTooManyViewers)
		return
	}
	defer s.release(st)

	var stats Stats
	err = Serve(ctx, wsConn{conn, s.opts.WriteTimeout}, st.Subscribe(), codecs, s.opts.NoPacketTimeout, &stats)
	log.Printf("stream %q: viewer left after %d fragments: %v", st.Name(), stats.Fragments, err)
	closeWith(conn, err)
}

func (s *Server) acceptOptions() *websocket.AcceptOptions {
	if len(s.opts.CORSOrigins) == 0 || slices.Contains(s.opts.CORSOrigins, "*") {
		return &websocket.AcceptOptions{InsecureSkipVerify: true}
	}
	var hosts []string
	for _, o := range s.opts.CORSOrigins {
		if u, err := url.Parse(o); err == nil && u.Host != "" {
			hosts = append(hosts, u.Host)
		}
	}
	return &websocket.AcceptOptions{OriginPatterns: hosts}
}

// closeWith ends the WebSocket with a status the player understands:
// 1000 for a normal end, 4000+HTTP status for errors.
func closeWith(conn *websocket.Conn, err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		conn.Close(websocket.StatusNormalClosure, "")
		return
	}
	reason := err.Error()
	if len(reason) > 120 { // a close frame holds 123 bytes of reason
		reason = reason[:120]
	}
	conn.Close(websocket.StatusCode(4000+statusOf(err)%1000), reason)
}

type wsConn struct {
	c       *websocket.Conn
	timeout time.Duration
}

func (w wsConn) Write(ctx context.Context, msg []byte) error {
	ctx, cancel := context.WithTimeout(ctx, w.timeout)
	defer cancel()
	return w.c.Write(ctx, websocket.MessageBinary, msg)
}

// acquire counts a viewer against the stream's max_viewers.
func (s *Server) acquire(st *relay.Stream) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit := st.MaxViewers(); limit > 0 && s.viewers[st] >= limit {
		return false
	}
	s.viewers[st]++
	return true
}

func (s *Server) release(st *relay.Stream) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.viewers[st]--; s.viewers[st] <= 0 {
		delete(s.viewers, st)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func statusOf(err error) int {
	switch {
	case errors.Is(err, relay.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrNoTracks):
		return http.StatusUnsupportedMediaType
	case errors.Is(err, ErrTooManyViewers):
		return http.StatusTooManyRequests
	case errors.Is(err, relay.ErrNotReady), errors.Is(err, ErrNoPackets):
		return http.StatusBadGateway
	case errors.Is(err, ErrCodecsChanged):
		return http.StatusResetContent
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return http.StatusServiceUnavailable
	}
	return http.StatusInternalServerError
}
