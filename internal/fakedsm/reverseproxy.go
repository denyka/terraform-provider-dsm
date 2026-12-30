package fakedsm

import (
	"embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"testing"
	"time"
)

//go:embed testdata/*.json
var recordings embed.FS

const reverseProxyAPI = "SYNO.Core.AppPortal.ReverseProxy"

type object = map[string]any

// ReverseProxies is DSM's store of reverse proxy entries.
type ReverseProxies struct {
	Restarts time.Duration // how long the web server goes away after a change; set it before the first request

	mu      sync.Mutex
	s       *Server
	entries []object
	made    int
	ignore  func(entry object)
	writes  int
}

// recorded reads a cleaned recording.
func recorded(t testing.TB, api, field string) []object {
	t.Helper()
	raw, err := recordings.ReadFile("testdata/" + api + ".list.json")
	if err != nil {
		t.Fatal(err)
	}
	var answer map[string][]object
	if err := json.Unmarshal(raw, &answer); err != nil {
		t.Fatal(err)
	}
	return answer[field]
}

// ReverseProxies adds the entries of the recording, and the methods that change them.
func (s *Server) ReverseProxies(t testing.TB) *ReverseProxies {
	t.Helper()
	p := &ReverseProxies{s: s, entries: recorded(t, reverseProxyAPI, "entries")}
	s.Handle(reverseProxyAPI, "list", http.MethodPost, func(url.Values) (any, int) {
		p.mu.Lock()
		defer p.mu.Unlock()
		return clone(object{"entries": p.entries}), 0
	})
	s.Handle(reverseProxyAPI, "create", http.MethodPost, func(q url.Values) (any, int) {
		return p.write(q, func(entries []object, e object) []object {
			p.made++
			e["UUID"] = fmt.Sprintf("00000000-0000-0000-0000-%012d", p.made)
			return append(entries, e)
		})
	})
	s.Handle(reverseProxyAPI, "update", http.MethodPost, func(q url.Values) (any, int) {
		return p.write(q, func(entries []object, e object) []object {
			if i := slices.IndexFunc(entries, func(o object) bool { return o["UUID"] == e["UUID"] }); i >= 0 {
				entries[i] = e
			}
			return entries
		})
	})
	s.Handle(reverseProxyAPI, "delete", http.MethodPost, func(q url.Values) (any, int) {
		var ids []string
		if json.Unmarshal([]byte(q.Get("uuids")), &ids) != nil {
			return nil, 4150
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		p.writes++
		p.entries = slices.DeleteFunc(p.entries, func(o object) bool { return slices.Contains(ids, o["UUID"].(string)) })
		s.restart(p.Restarts)
		return nil, 0
	})
	return p
}

// write is slow between its read and its write, as a store that is rewritten whole: overlapping writes are lost.
func (p *ReverseProxies) write(q url.Values, change func([]object, object) []object) (any, int) {
	var e object
	if json.Unmarshal([]byte(q.Get("entry")), &e) != nil {
		return nil, 4151
	}
	p.mu.Lock()
	entries := clone(p.entries)
	p.writes++
	p.mu.Unlock()
	for _, o := range entries {
		if o["description"] == e["description"] && o["UUID"] != e["UUID"] {
			return nil, 4154
		}
	}
	time.Sleep(2 * time.Millisecond)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ignore != nil {
		p.ignore(e)
	}
	p.entries = change(entries, e)
	p.s.restart(p.Restarts)
	return nil, 0
}

// Ignore changes every entry before it is stored, as DSM does with a value it does not take.
func (p *ReverseProxies) Ignore(change func(entry map[string]any)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ignore = change
}

// Edit changes the stored entries, as someone in DSM's own interface.
func (p *ReverseProxies) Edit(change func(entries []map[string]any) []map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.entries = change(p.entries)
}

// Entry returns a copy of the entry with a description, or nil.
func (p *ReverseProxies) Entry(description string) map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, e := range p.entries {
		if e["description"] == description {
			return clone(e)
		}
	}
	return nil
}

// Writes counts the writes received.
func (p *ReverseProxies) Writes() int { p.mu.Lock(); defer p.mu.Unlock(); return p.writes }

func clone[T any](v T) T {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	var c T
	if err := json.Unmarshal(raw, &c); err != nil {
		panic(err)
	}
	return c
}
