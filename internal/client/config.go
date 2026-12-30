// Package client speaks to DSM's web API. It knows nothing of Terraform.
package client

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"
)

// DefaultTimeout is the longest one operation may take unless configured.
const DefaultTimeout = 10 * time.Minute

// DefaultRestartPause is how long a certificate change waits for DSM's web server to go away and come back.
const DefaultRestartPause = 5 * time.Second

// Config is what a client needs. Debug receives log lines without secrets.
type Config struct {
	Host, Username, Password string
	CACertificate            string
	Insecure, AllowHTTP      bool
	Timeout                  time.Duration
	RestartPause             time.Duration // zero: DefaultRestartPause
	Debug                    func(ctx context.Context, msg string, fields map[string]any)
}

// Client is one session with one DSM. It is safe for concurrent use.
type Client struct {
	cfg     Config
	base    *url.URL
	roots   *x509.CertPool // nil: the system's
	http    *http.Client   // for reads
	once    *http.Client   // for writes and sign-ins
	backoff []time.Duration

	signInPause time.Duration // how long a crashed sign-in is not tried again
	signInTurn  chan struct{} // guards the three fields below
	current     session
	failed      error     // the sign-in that is not tried again
	failedAt    time.Time // zero: never again; otherwise not before signInPause has passed

	turns turns

	restartWindow time.Duration // how long DSM's web server may take to come back
	restarted     atomic.Int64  // when a write last restarted it, in Unix nanoseconds
}

// New validates cfg. It sends nothing.
func New(cfg Config) (*Client, error) {
	base, err := parseHost(cfg.Host, cfg.AllowHTTP)
	if err != nil {
		return nil, err
	}
	switch {
	case cfg.Username == "":
		return nil, errors.New("username is empty")
	case cfg.Password == "":
		return nil, errors.New("password is empty")
	case cfg.Timeout < 0:
		return nil, errors.New("timeout is negative")
	case cfg.Insecure && cfg.CACertificate != "":
		return nil, errors.New("insecure and ca_certificate exclude each other")
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = DefaultTimeout
	}
	if cfg.RestartPause == 0 {
		cfg.RestartPause = DefaultRestartPause
	}
	if cfg.Debug == nil {
		cfg.Debug = func(context.Context, string, map[string]any) {}
	}

	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.CACertificate != "" {
		pool, err := x509.SystemCertPool()
		if err != nil {
			return nil, err
		}
		if !pool.AppendCertsFromPEM([]byte(cfg.CACertificate)) {
			return nil, errors.New("ca_certificate holds no PEM certificate")
		}
		tlsConfig.RootCAs = pool
	}
	if cfg.Insecure {
		tlsConfig.InsecureSkipVerify = true //nolint:gosec // G402: the operator set insecure; the provider warns
	}
	return &Client{
		cfg:         cfg,
		base:        base,
		roots:       tlsConfig.RootCAs,
		http:        httpClient(tlsConfig, false),
		once:        httpClient(tlsConfig, true),
		backoff:     []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second},
		signInPause: 30 * time.Second,
		signInTurn:  make(chan struct{}, 1),

		restartWindow: 90 * time.Second,
	}, nil
}

// httpClient speaks HTTP/1.1 only: Go's HTTP/2 debug log prints the URL, and with it the session id.
// With once, every request has a connection of its own. Go repeats a GET by itself when a reused connection
// closes without an answer, and DSM takes some writes as GET.
func httpClient(tlsConfig *tls.Config, once bool) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = tlsConfig.Clone()
	transport.DisableKeepAlives = once
	transport.Protocols = new(http.Protocols)
	transport.Protocols.SetHTTP1(true)
	return &http.Client{
		Transport: transport,
		// The session id is in the URL: a redirect could carry it elsewhere.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// parseHost never quotes its input: it may hold a password.
func parseHost(host string, allowHTTP bool) (*url.URL, error) {
	u, err := url.Parse(host)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, errors.New("host is not a URL such as https://nas.example.com or https://nas.example.com:5001")
	}
	switch {
	case u.User != nil:
		return nil, errors.New("host holds a user name: use username and password")
	case (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "":
		return nil, errors.New("host holds a path or a query: give the scheme, name and port only")
	case u.Scheme == "http" && !allowHTTP:
		return nil, errors.New("host uses http, which sends the password unencrypted: use https, or set allow_http")
	}
	return &url.URL{Scheme: u.Scheme, Host: u.Host}, nil
}

// Operation bounds one operation of reads only. Exclusive bounds one that writes.
func (c *Client) Operation(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, c.cfg.Timeout)
}
