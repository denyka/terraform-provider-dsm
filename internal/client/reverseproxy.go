package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const (
	reverseProxyAPI = "SYNO.Core.AppPortal.ReverseProxy"
	// webServer is the subsystem of certificates and reverse proxy entries: a change of either restarts DSM's web
	// server, so neither may be written while the other is.
	webServer = "web server"
)

// The protocols of an endpoint.
const (
	HTTP  = "HTTP"
	HTTPS = "HTTPS"
)

var protocols = []string{HTTP, HTTPS} // DSM's number is the index

// webSocketHeaders are what DSM's own interface adds for WebSocket.
var webSocketHeaders = []header{{"Upgrade", "$http_upgrade"}, {"Connection", "$connection_upgrade"}}

type header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Endpoint is one side of a reverse proxy entry.
type Endpoint struct {
	Protocol, Host string
	Port           int64
}

// IsAt is true where this client reaches DSM at e.
func (c *Client) IsAt(e Endpoint) bool {
	port := c.base.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[c.base.Scheme]
	}
	return strings.EqualFold(e.Host, c.base.Hostname()) && strconv.FormatInt(e.Port, 10) == port
}

// ReverseProxy is one reverse proxy entry. A switch that is nil is not managed.
type ReverseProxy struct {
	ID, Description        string
	Source, Destination    Endpoint
	WebSocket, HTTP2, HSTS *bool
}

// fields is a JSON object of DSM whose unknown fields survive.
type fields map[string]json.RawMessage

func (f fields) set(name string, v any) error {
	raw, err := json.Marshal(v)
	f[name] = raw
	return err
}

func (f fields) object(name string) (fields, error) {
	o := fields{}
	if raw, ok := f[name]; ok {
		if err := json.Unmarshal(raw, &o); err != nil {
			return nil, fmt.Errorf("DSM's %s has another form than expected", name)
		}
	}
	if o == nil { // null
		o = fields{}
	}
	return o, nil
}

// newEntry holds what DSM's own interface writes for a new entry (docs/dsm_api.md).
func newEntry() fields {
	return fields{
		"frontend":               []byte(`{"acl": null, "https": {"hsts": false}}`),
		"customize_headers":      []byte(`[]`),
		"proxy_connect_timeout":  []byte(`60`),
		"proxy_read_timeout":     []byte(`60`),
		"proxy_send_timeout":     []byte(`60`),
		"proxy_http_version":     []byte(`1`),
		"proxy_intercept_errors": []byte(`false`),
	}
}

// readEntry returns what it could read beside an error.
func readEntry(f fields) (ReverseProxy, error) {
	raw, err := json.Marshal(f)
	if err != nil {
		return ReverseProxy{}, err
	}
	type side struct {
		FQDN     string
		Port     int64
		Protocol *int
		HTTPS    struct{ HTTP2, HSTS bool }
	}
	var e struct {
		UUID, Description string
		Frontend, Backend side
		Headers           []header `json:"customize_headers"`
	}
	formErr := json.Unmarshal(raw, &e)
	p := ReverseProxy{ID: e.UUID, Description: e.Description, HTTP2: &e.Frontend.HTTPS.HTTP2, HSTS: &e.Frontend.HTTPS.HSTS}
	if formErr != nil {
		return p, fmt.Errorf("the reverse proxy entry %q has another form than expected: %w", e.Description, formErr)
	}
	for i, s := range []side{e.Frontend, e.Backend} {
		if s.Protocol == nil || *s.Protocol < 0 || *s.Protocol >= len(protocols) || e.UUID == "" {
			return p, fmt.Errorf("the reverse proxy entry %q has a protocol or an id that is not known", e.Description)
		}
		*[]*Endpoint{&p.Source, &p.Destination}[i] = Endpoint{Protocol: protocols[*s.Protocol], Host: s.FQDN, Port: s.Port}
	}
	webSocket := !slices.ContainsFunc(webSocketHeaders, func(h header) bool { return !slices.ContainsFunc(e.Headers, h.same) })
	p.WebSocket = &webSocket
	return p, nil
}

// same ignores the case of the name, as HTTP does.
func (h header) same(o header) bool     { return h.sameName(o) && h.Value == o.Value }
func (h header) sameName(o header) bool { return strings.EqualFold(h.Name, o.Name) }

// apply writes p into f and leaves every other field as it is.
func (p ReverseProxy) apply(f fields) error {
	front, err := f.object("frontend")
	if err != nil {
		return err
	}
	back, err := f.object("backend")
	if err != nil {
		return err
	}
	tls, err := front.object("https")
	if err != nil {
		return err
	}
	errs := []error{f.set("description", p.Description)}
	for name, v := range map[string]*bool{"http2": p.HTTP2, "hsts": p.HSTS} {
		if _, there := tls[name]; v != nil && (*v || there) { // DSM leaves http2 out where it does not apply
			errs = append(errs, tls.set(name, *v))
		}
	}
	errs = append(errs, front.set("https", tls))
	for _, side := range []struct {
		f fields
		e Endpoint
	}{{front, p.Source}, {back, p.Destination}} {
		protocol := slices.Index(protocols, side.e.Protocol)
		if protocol < 0 {
			return fmt.Errorf("a bug in the provider: the protocol %q", side.e.Protocol)
		}
		errs = append(errs, side.f.set("fqdn", side.e.Host), side.f.set("port", side.e.Port), side.f.set("protocol", protocol))
	}
	errs = append(errs, f.set("frontend", front), f.set("backend", back))
	if p.WebSocket != nil {
		errs = append(errs, setWebSocket(f, *p.WebSocket))
	}
	return errors.Join(errs...)
}

// setWebSocket keeps every other header, with the fields this client does not know. Switched on, its headers take the
// place of others with the same name. Where the switch is right already, nothing changes.
func setWebSocket(f fields, on bool) error {
	var all []json.RawMessage
	if raw, ok := f["customize_headers"]; ok {
		if err := json.Unmarshal(raw, &all); err != nil {
			return errors.New("DSM's customize_headers has another form than expected")
		}
	}
	kept := []json.RawMessage{}
	missing := slices.Clone(webSocketHeaders)
	for _, raw := range all {
		var h header
		if err := json.Unmarshal(raw, &h); err != nil {
			return errors.New("DSM's customize_headers has another form than expected")
		}
		missing = slices.DeleteFunc(missing, h.same)
		if slices.ContainsFunc(webSocketHeaders, h.same) || on && slices.ContainsFunc(webSocketHeaders, h.sameName) {
			continue
		}
		kept = append(kept, raw)
	}
	if on == (len(missing) == 0) {
		return nil
	}
	if on {
		for _, h := range webSocketHeaders {
			raw, err := json.Marshal(h)
			if err != nil {
				return err
			}
			kept = append(kept, raw)
		}
	}
	return f.set("customize_headers", kept)
}

// differences names what DSM holds otherwise than wanted.
func (p ReverseProxy) differences(got ReverseProxy) []string {
	var d []string
	add := func(name string, want, got any) {
		if want != got {
			d = append(d, fmt.Sprintf("%s is %v instead of %v", name, got, want))
		}
	}
	add("description", p.Description, got.Description)
	add("source", p.Source, got.Source)
	add("destination", p.Destination, got.Destination)
	for _, s := range []struct {
		name      string
		want, got *bool
	}{{"websocket", p.WebSocket, got.WebSocket}, {"http2", p.HTTP2, got.HTTP2}, {"hsts", p.HSTS, got.HSTS}} {
		if s.want != nil {
			add(s.name, *s.want, *s.got)
		}
	}
	return d
}

type proxyEntry struct {
	raw fields
	ReverseProxy
	err error // DSM returned it in a form that is not known
}

func (e proxyEntry) key() (id, description string) { return e.ID, e.Description }
func (e proxyEntry) unreadable() error             { return e.err }

func (c *Client) reverseProxies(ctx context.Context) ([]proxyEntry, error) {
	var answer struct{ Entries *[]fields }
	if err := c.Call(ctx, Request{API: reverseProxyAPI, Version: 1, Method: "list", Post: true}, &answer); err != nil {
		return nil, err
	}
	if answer.Entries == nil { // not the same as an empty list: nothing may be taken for deleted
		return nil, fmt.Errorf("%s list: DSM's answer has no entries", reverseProxyAPI)
	}
	entries := make([]proxyEntry, 0, len(*answer.Entries))
	for _, raw := range *answer.Entries {
		p, err := readEntry(raw)
		entries = append(entries, proxyEntry{raw, p, err})
	}
	return entries, nil
}

func byDescription(entries []proxyEntry, description string) *proxyEntry {
	if i := slices.IndexFunc(entries, func(e proxyEntry) bool { return e.Description == description }); i >= 0 {
		return &entries[i]
	}
	return nil
}

// ReverseProxy returns the entry with an id, or ErrNotFound.
func (c *Client) ReverseProxy(ctx context.Context, id string) (ReverseProxy, error) {
	entries, err := c.reverseProxies(ctx)
	if err != nil {
		return ReverseProxy{}, err
	}
	e, err := byID(entries, id)
	return e.ReverseProxy, err
}

// FindReverseProxy returns the entry with an id or, where there is none, the one with a description; or ErrNotFound.
func (c *Client) FindReverseProxy(ctx context.Context, key string) (ReverseProxy, error) {
	entries, err := c.reverseProxies(ctx)
	if err != nil {
		return ReverseProxy{}, err
	}
	e, err := find(entries, key)
	return e.ReverseProxy, err
}

func (c *Client) writeReverseProxy(ctx context.Context, method, parameter string, v any, settle func(context.Context, error) error) error {
	value, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.change(ctx, Request{API: reverseProxyAPI, Method: method, Params: url.Values{parameter: {string(value)}}}, settle)
}

func taken(e *proxyEntry) error {
	return fmt.Errorf("DSM already has a reverse proxy entry with the description %q, and it allows each one once: import "+
		"that entry with the id %s, or choose another description", e.Description, e.ID)
}

// CreateReverseProxy adds an entry. Once DSM holds it, it is returned beside any error.
func (c *Client) CreateReverseProxy(ctx context.Context, p ReverseProxy) (made ReverseProxy, err error) {
	err = c.Exclusive(ctx, webServer, func(ctx context.Context) error {
		before, err := c.reverseProxies(ctx)
		if err != nil {
			return err
		}
		if e := byDescription(before, p.Description); e != nil {
			return taken(e)
		}
		entry := newEntry()
		if err := p.apply(entry); err != nil {
			return err
		}
		return c.writeReverseProxy(ctx, "create", "entry", entry, func(ctx context.Context, sent error) error {
			after, err := c.reverseProxies(ctx) // create returns no id
			if err != nil {
				return fmt.Errorf("the entry may exist now; its id could not be read: %w", err)
			}
			e, ok := added(before, after, func(e proxyEntry) bool { return e.Description == p.Description }, sent)
			if !ok {
				return errors.New("DSM did not store the entry, or it cannot be told from others that are new")
			}
			made = e.ReverseProxy
			if e.err != nil {
				return e.err
			}
			return stored(p.differences(made))
		})
	})
	return made, err
}

// UpdateReverseProxy changes the entry with p's id. It returns what DSM holds, beside any error.
func (c *Client) UpdateReverseProxy(ctx context.Context, p ReverseProxy) (now ReverseProxy, err error) {
	err = c.Exclusive(ctx, webServer, func(ctx context.Context) error {
		entries, err := c.reverseProxies(ctx)
		if err != nil {
			return err
		}
		e, err := byID(entries, p.ID)
		if err != nil {
			return err
		}
		now = e.ReverseProxy
		if len(p.differences(now)) == 0 {
			return nil
		}
		if other := byDescription(entries, p.Description); other != nil && other.ID != p.ID {
			return taken(other)
		}
		if err := p.apply(e.raw); err != nil {
			return err
		}
		return c.writeReverseProxy(ctx, "update", "entry", e.raw, func(ctx context.Context, _ error) error {
			after, err := c.ReverseProxy(ctx, p.ID)
			if err != nil {
				return fmt.Errorf("the change could not be read back: %w", err)
			}
			now = after
			return stored(p.differences(now))
		})
	})
	return now, err
}

// DeleteReverseProxy removes the entry with an id. An entry that is not there is no error.
func (c *Client) DeleteReverseProxy(ctx context.Context, id string) error {
	return c.Exclusive(ctx, webServer, func(ctx context.Context) error {
		if _, err := c.ReverseProxy(ctx, id); err != nil {
			return ignoreNotFound(err)
		}
		return c.writeReverseProxy(ctx, "delete", "uuids", []string{id}, func(ctx context.Context, _ error) error {
			_, err := c.ReverseProxy(ctx, id)
			if err == nil {
				err = errors.New("DSM still holds the entry after the deletion")
			}
			return ignoreNotFound(err)
		})
	})
}
