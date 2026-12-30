// Package fakedsm is a DSM web API in memory for tests. It copies the behaviour docs/dsm_api.md records.
package fakedsm

import (
	"crypto/tls"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The one account the server knows.
const (
	Username = "tfacc_admin"
	Password = "fake-password-Zq7"
)

// Handler answers one method. Code 0 is success.
type Handler func(params url.Values) (data any, code int)

type route struct {
	httpMethod string
	handler    Handler
}

// Server is a running fake DSM.
type Server struct {
	*httptest.Server
	CACertificate string

	mu                sync.Mutex
	routes            map[string]map[string]route
	sessions          map[string]string // session id to SynoToken
	secrets           []string
	signIns, signOuts int
	refuse            int
	crash             int // the HTTP status of the page; 0: none
	redirect          string
	drop              bool
	dropMethod        string
	garble            *garbled
	fields            []string // of the last upload, in its order
	hold              <-chan struct{}
	holdMethod        string
	refuseSignOut     int
	omitToken         bool
	down              bool
	served            *tls.Certificate // nil: httptest's own
}

// New starts a server over TLS that stops with the test.
func New(t testing.TB) *Server {
	s := &Server{routes: map[string]map[string]route{}, sessions: map[string]string{}, secrets: []string{Password}}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(s.serve))
	s.Listener = gate{s.Listener, s}
	s.TLS = &tls.Config{MinVersion: tls.VersionTLS12, GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.served == nil {
			return nil, nil //nolint:nilnil // the interface's way to keep the server's own configuration
		}
		return &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{*s.served}}, nil
	}}
	s.StartTLS()
	s.CACertificate = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw}))
	t.Cleanup(s.Close)
	return s
}

// Serve makes the server show another certificate from the next connection on.
func (s *Server) Serve(t testing.TB, c Issued) {
	t.Helper()
	pair, err := tls.X509KeyPair([]byte(c.Certificate), []byte(c.Key))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.served = &pair
	s.mu.Unlock()
	s.CloseClientConnections()
}

// gate drops new connections while the server is down.
type gate struct {
	net.Listener
	s *Server
}

func (g gate) Accept() (net.Conn, error) {
	for {
		conn, err := g.Listener.Accept()
		if err != nil {
			return nil, err
		}
		g.s.mu.Lock()
		down := g.s.down
		g.s.mu.Unlock()
		if !down {
			return conn, nil
		}
		_ = conn.Close()
	}
}

// Down makes the server drop every connection, as DSM does while its web server restarts, until Up.
func (s *Server) Down() {
	s.setDown(true)
	s.CloseClientConnections()
}

// Up ends Down.
func (s *Server) Up() { s.setDown(false) }

func (s *Server) setDown(down bool) { s.mu.Lock(); defer s.mu.Unlock(); s.down = down }

// Handle adds a method that needs a session.
func (s *Server) Handle(api, method, httpMethod string, h Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.routes[api] == nil {
		s.routes[api] = map[string]route{}
	}
	s.routes[api][method] = route{httpMethod, h}
}

// ExpireSessions forgets every session.
func (s *Server) ExpireSessions() { s.mu.Lock(); defer s.mu.Unlock(); s.sessions = map[string]string{} }

// RefuseSignIn makes every sign-in answer code.
func (s *Server) RefuseSignIn(code int) { s.mu.Lock(); defer s.mu.Unlock(); s.refuse = code }

// CrashNext makes the next request answer an HTML page.
func (s *Server) CrashNext() { s.PageNext(http.StatusOK) }

// PageNext makes the next request answer an HTML page with an HTTP status.
func (s *Server) PageNext(status int) { s.mu.Lock(); defer s.mu.Unlock(); s.crash = status }

// RedirectNext makes the next request answer a redirect.
func (s *Server) RedirectNext(to string) { s.mu.Lock(); defer s.mu.Unlock(); s.redirect = to }

// DropNext makes the server carry out the next request and close the connection without an answer.
func (s *Server) DropNext() { s.mu.Lock(); defer s.mu.Unlock(); s.drop = true }

// DropAnswer makes the server carry out the next request of method and close the connection without an answer.
func (s *Server) DropAnswer(method string) { s.mu.Lock(); defer s.mu.Unlock(); s.dropMethod = method }

type garbled struct {
	method, body string
	status       int
	delay        time.Duration
}

// GarbleAnswer makes the server carry out the next request of method and answer something else.
func (s *Server) GarbleAnswer(method string, status int, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.garble = &garbled{method, body, status, 0}
}

// DelayAnswer makes the server carry out the next request of method at once and answer late.
func (s *Server) DelayAnswer(method string, delay time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.garble = &garbled{method, `{"success": true}`, http.StatusOK, delay}
}

// UploadedFields names the fields of the last upload, in its order.
func (s *Server) UploadedFields() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.fields...)
}

// restart makes the web server go away for a while, a moment after the answer. Zero is no restart.
func (s *Server) restart(away time.Duration) {
	if away != 0 {
		go func() {
			time.Sleep(2 * time.Millisecond)
			s.Down()
			time.Sleep(away)
			s.Up()
		}()
	}
}

// Hold makes every request of method, such as login, wait until release is closed.
func (s *Server) Hold(method string, release <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holdMethod, s.hold = method, release
}

// RefuseSignOut makes every sign-out answer code.
func (s *Server) RefuseSignOut(code int) { s.mu.Lock(); defer s.mu.Unlock(); s.refuseSignOut = code }

// OmitToken makes every sign-in answer without a SynoToken.
func (s *Server) OmitToken() { s.mu.Lock(); defer s.mu.Unlock(); s.omitToken = true }

// SignIns counts the sign-ins tried, refused ones included.
func (s *Server) SignIns() int { s.mu.Lock(); defer s.mu.Unlock(); return s.signIns }

// SignOuts counts the sessions ended.
func (s *Server) SignOuts() int { s.mu.Lock(); defer s.mu.Unlock(); return s.signOuts }

// Secrets lists every value that no log or error may show.
func (s *Server) Secrets() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.secrets...)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	crash, redirect := s.crash, s.redirect
	drop, hold, holdMethod := s.drop, s.hold, s.holdMethod
	s.crash, s.redirect, s.drop = 0, "", false
	s.mu.Unlock()
	switch {
	case crash != 0:
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(crash)
		_, _ = fmt.Fprint(w, "<!DOCTYPE html><html><body>error</body></html>")
		return
	case redirect != "":
		http.Redirect(w, r, redirect, http.StatusFound)
		return
	case r.URL.Path != "/webapi/entry.cgi":
		http.NotFound(w, r)
		return
	}
	_ = r.ParseForm() // leaves an upload unread
	if hold != nil && r.Form.Get("method") == holdMethod {
		<-hold
	}
	s.mu.Lock()
	if s.dropMethod != "" && r.Form.Get("method") == s.dropMethod {
		drop, s.dropMethod = true, ""
	}
	var garble *garbled
	if s.garble != nil && r.Form.Get("method") == s.garble.method {
		garble, s.garble = s.garble, nil
	}
	s.mu.Unlock()
	data, code := s.answer(r)
	if drop {
		panic(http.ErrAbortHandler)
	}
	if garble != nil {
		time.Sleep(garble.delay)
		w.WriteHeader(garble.status)
		_, _ = fmt.Fprint(w, garble.body)
		return
	}
	answer := map[string]any{"success": code == 0}
	if code != 0 {
		answer["error"] = map[string]any{"code": code}
	} else if data != nil {
		answer["data"] = data
	}
	w.Header().Set("Content-Type", "application/json; charset=\"UTF-8\"")
	_ = json.NewEncoder(w).Encode(answer)
}

func (s *Server) answer(r *http.Request) (any, int) {
	query := r.URL.Query()
	params, code := s.form(r)
	if code != 0 {
		return nil, code
	}
	if params.Get("api") == "SYNO.API.Auth" {
		return s.auth(params.Get("method"), r)
	}
	named := query // a GET and an upload name their method in the URL, a form in its body
	if r.Method == http.MethodPost && !isUpload(r) {
		named = r.PostForm
	}
	api, method := named.Get("api"), named.Get("method")
	if api == "" || method == "" {
		return nil, 101
	}

	s.mu.Lock()
	token, known := s.sessions[query.Get("_sid")]
	methods, apiKnown := s.routes[api]
	rt, methodKnown := methods[method]
	s.mu.Unlock()
	switch {
	case !apiKnown:
		return nil, 102
	case !methodKnown:
		return nil, 103
	case !known:
		return nil, 119
	case query.Get("SynoToken") != token || r.Method != rt.httpMethod:
		return nil, 105
	}
	return rt.handler(params)
}

func isUpload(r *http.Request) bool {
	return strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/")
}

// form reads the parameters. An upload is refused as DSM does it: every part needs its length, and the files
// come first. A file's content is the value of its field.
func (s *Server) form(r *http.Request) (url.Values, int) {
	parts, err := r.MultipartReader()
	if err != nil {
		if err := r.ParseForm(); err != nil {
			return nil, 101
		}
		return r.Form, 0
	}
	params, fields := r.URL.Query(), false
	var names []string
	for {
		part, err := parts.NextPart()
		if errors.Is(err, io.EOF) {
			s.mu.Lock()
			s.fields = names
			s.mu.Unlock()
			return params, 0
		}
		if err != nil {
			return nil, 101
		}
		content, err := io.ReadAll(part)
		switch {
		case err != nil, part.FileName() != "" && fields:
			return nil, 101
		case part.Header.Get("Content-Length") != strconv.Itoa(len(content)):
			return nil, 108
		}
		fields = part.FileName() == ""
		names = append(names, part.FormName())
		params.Set(part.FormName(), string(content))
	}
}

func (s *Server) auth(method string, r *http.Request) (any, int) {
	q := r.URL.Query()
	s.mu.Lock()
	defer s.mu.Unlock()
	switch method {
	case "login":
		s.signIns++
		if s.refuse != 0 {
			return nil, s.refuse
		}
		if len(q) != 0 { // stricter than DSM: a URL can end in a log
			return nil, 101
		}
		q = r.PostForm
		if q.Get("account") != Username || q.Get("passwd") != Password {
			return nil, 400
		}
		sid, token := fmt.Sprintf("fake-sid-%d", s.signIns), fmt.Sprintf("fake-token-%d", s.signIns)
		s.sessions[sid] = token
		s.secrets = append(s.secrets, sid, token)
		if s.omitToken {
			return map[string]any{"sid": sid}, 0
		}
		return map[string]any{"sid": sid, "synotoken": token}, 0
	case "logout":
		if s.refuseSignOut != 0 {
			return nil, s.refuseSignOut
		}
		if _, ok := s.sessions[q.Get("_sid")]; ok {
			delete(s.sessions, q.Get("_sid"))
			s.signOuts++
		}
		return nil, 0
	}
	return nil, 103
}
