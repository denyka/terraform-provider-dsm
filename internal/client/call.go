package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/http/httptrace"
	"net/textproto"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	entryPath = "/webapi/entry.cgi"
	maxAnswer = 32 << 20 // bytes; a longer answer is refused, not cut
)

// reserved are the parameters the client sets in every request.
var reserved = []string{"api", "version", "method", "_sid", "SynoToken"}

// Request is one call of a DSM method.
type Request struct {
	API     string
	Version int
	Method  string
	Params  url.Values
	Post    bool
	Write   string // the subsystem a write belongs to; empty for a read
	Busy    []int  // the codes that mean "busy" for this request, beside the common ones

	Files    []File // sent as an upload, in this order; needs Post, and takes the place of Params
	Restarts bool   // DSM restarts its web server after this write
}

// File is one file of an upload or, without a Name, one plain field.
type File struct {
	Field, Name string
	Content     []byte
}

// Call sends req and decodes the answer's data into out, unless out is nil.
// A write is refused outside the Exclusive of its subsystem.
func (c *Client) Call(ctx context.Context, req Request, out any) error {
	if err := req.check(ctx); err != nil {
		return &notSentError{fmt.Errorf("a bug in the provider: %s %s %w", req.API, req.Method, err)}
	}
	var data json.RawMessage
	err := c.retryBusy(ctx, req.Busy, func() error {
		return c.whileRestarting(ctx, req, func() (err error) {
			data, err = c.callOnce(ctx, req)
			return err
		})
	})
	if req.Restarts {
		c.restarted.Store(time.Now().UnixNano())
	}
	if err != nil || out == nil {
		return err
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s %s: DSM's answer has another form than expected: %w", req.API, req.Method, err)
	}
	return nil
}

func (req Request) check(ctx context.Context) error {
	if held, _ := ctx.Value(heldKey{}).(string); req.Write != "" && held != req.Write {
		return errors.New("writes outside its queue")
	}
	for _, name := range reserved {
		if req.Params.Has(name) {
			return fmt.Errorf("sets the reserved parameter %s", name)
		}
	}
	if len(req.Files) != 0 && (!req.Post || len(req.Params) != 0) {
		return errors.New("uploads with a GET or with parameters beside the upload")
	}
	return nil
}

func (c *Client) callOnce(ctx context.Context, req Request) (json.RawMessage, error) {
	s, err := c.session(ctx, "")
	if err != nil {
		return nil, &notSentError{err}
	}
	data, err := c.send(ctx, req, s)
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.sessionExpired() {
		if s, err = c.session(ctx, s.id); err != nil {
			return nil, &notSentError{err}
		}
		data, err = c.send(ctx, req, s)
	}
	return data, err
}

func (c *Client) send(ctx context.Context, req Request, s session) (json.RawMessage, error) {
	fail := func(err error) (json.RawMessage, error) {
		return nil, fmt.Errorf("%s %s: %w", req.API, req.Method, err)
	}

	named := url.Values{"api": {req.API}, "version": {strconv.Itoa(req.Version)}, "method": {req.Method}}
	query := url.Values{}
	if s.id != "" {
		query.Set("_sid", s.id)
		if s.token != "" {
			query.Set("SynoToken", s.token)
		}
	}
	httpMethod, body, contentType := http.MethodGet, io.Reader(http.NoBody), ""
	switch {
	case len(req.Files) != 0:
		httpMethod = http.MethodPost
		maps.Copy(query, named)
		upload, uploadType, err := multipartBody(req)
		if err != nil {
			return fail(&notSentError{err})
		}
		body, contentType = upload, uploadType
	case req.Post: // DSM reads the session from the URL and all else, the password included, from the body
		httpMethod, contentType = http.MethodPost, "application/x-www-form-urlencoded"
		maps.Copy(named, req.Params)
		body = strings.NewReader(named.Encode())
	default:
		maps.Copy(query, named)
		maps.Copy(query, req.Params)
	}
	target := *c.base
	target.Path, target.RawQuery = entryPath, query.Encode()
	r, err := http.NewRequestWithContext(ctx, httpMethod, target.String(), body)
	if err != nil {
		return fail(&notSentError{withoutURL(err)})
	}
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}

	start := time.Now()
	data, err := c.exchange(r, req)
	c.cfg.Debug(ctx, "DSM call", map[string]any{
		"api": req.API, "version": req.Version, "method": req.Method,
		"parameters": parameterNames(req), // names only: a value may be a secret
		"duration":   time.Since(start).String(), "failed": err != nil,
	})
	var apiErr *APIError
	if err == nil || errors.As(err, &apiErr) {
		return data, err
	}
	return fail(err)
}

func (c *Client) exchange(r *http.Request, req Request) (json.RawMessage, error) {
	sender := c.http
	if req.Write != "" || req.API == authAPI {
		sender = c.once
	}
	connected := false
	trace := &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected = true }}
	resp, err := sender.Do(r.WithContext(httptrace.WithClientTrace(r.Context(), trace)))
	if err != nil {
		err = &transportError{withoutURL(err)}
		if !connected {
			err = &notSentError{err}
		}
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		to := "another address"
		if l, err := resp.Location(); err == nil {
			to = l.Scheme + "://" + l.Host
		}
		return nil, fmt.Errorf("DSM redirects to %s, which is never followed: set host to DSM's own address", to)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return nil, &transportError{withoutURL(err)}
	}
	switch {
	case len(raw) > maxAnswer:
		return nil, fmt.Errorf("DSM's answer is longer than %d bytes", maxAnswer)
	case bytes.HasPrefix(bytes.TrimSpace(raw), []byte("<")):
		return nil, &pageError{r.URL.Scheme + "://" + r.URL.Host, resp.StatusCode}
	case resp.StatusCode != http.StatusOK:
		return nil, &transportError{fmt.Errorf("DSM answered HTTP status %d", resp.StatusCode)}
	}

	var answer struct {
		Success bool
		Data    json.RawMessage
		Error   struct{ Code int }
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, &transportError{errors.New("DSM's answer is not JSON")}
	}
	if !answer.Success {
		return nil, &APIError{API: req.API, Method: req.Method, Code: answer.Error.Code}
	}
	return answer.Data, nil
}

func parameterNames(req Request) []string {
	names := slices.Collect(maps.Keys(req.Params))
	for _, f := range req.Files {
		names = append(names, f.Field)
	}
	slices.Sort(names)
	return names
}

// multipartBody gives every part its length: DSM needs it (docs/dsm_api.md).
func multipartBody(req Request) (io.Reader, string, error) {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part := func(disposition, contentType string, content []byte) error {
		h := textproto.MIMEHeader{"Content-Disposition": {disposition}, "Content-Length": {strconv.Itoa(len(content))}}
		if contentType != "" {
			h.Set("Content-Type", contentType)
		}
		p, err := w.CreatePart(h)
		if err == nil {
			_, err = p.Write(content)
		}
		return err
	}
	for _, f := range req.Files {
		disposition, contentType := fmt.Sprintf("form-data; name=%q", f.Field), ""
		if f.Name != "" {
			disposition, contentType = multipart.FileContentDisposition(f.Field, f.Name), "application/octet-stream"
		}
		if err := part(disposition, contentType, f.Content); err != nil {
			return nil, "", err
		}
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return &body, w.FormDataContentType(), nil
}

// withoutURL drops the URL that net/http puts in its errors: it holds the session id.
func withoutURL(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err
	}
	return err
}
