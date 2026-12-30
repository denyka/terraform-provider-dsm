package fakedsm

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"testing"
	"time"
)

const (
	certificateAPI    = "SYNO.Core.Certificate"
	certificateCRTAPI = "SYNO.Core.Certificate.CRT"
	dateLayout        = "Jan _2 15:04:05 2006 GMT"
)

// Certificates is DSM's store of certificates.
type Certificates struct {
	mu      sync.Mutex
	s       *Server
	entries []object
	made    int
	imports []url.Values
	writes  int

	// Set these before the first request.
	Restarts      time.Duration      // how long the web server goes away after a change
	IgnoreDefault bool               // a new default is accepted and not stored
	ServesDefault bool               // the server shows the new default certificate
	RefuseImport  int                // the code every import answers
	Alter         func(entry object) // changes a certificate before it is stored
	pairs         map[string]Issued
}

// Certificates adds the certificates of the recording, and the methods that change them.
func (s *Server) Certificates(t testing.TB) *Certificates {
	t.Helper()
	c := &Certificates{s: s, entries: recorded(t, certificateCRTAPI, "certificates"), pairs: map[string]Issued{}}
	s.Handle(certificateCRTAPI, "list", http.MethodPost, func(url.Values) (any, int) {
		c.mu.Lock()
		defer c.mu.Unlock()
		return clone(object{"certificates": c.entries}), 0
	})
	s.Handle(certificateAPI, "import", http.MethodPost, func(q url.Values) (any, int) { return c.receive(t, q) })
	s.Handle(certificateCRTAPI, "set", http.MethodPost, func(q url.Values) (any, int) {
		var id, desc string
		if json.Unmarshal([]byte(q.Get("id")), &id) != nil || json.Unmarshal([]byte(q.Get("desc")), &desc) != nil {
			return nil, 5503
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.writes++
		e := c.find(id)
		if e == nil {
			return nil, 5503
		}
		e["desc"] = desc
		if q.Get("as_default") == "true" {
			c.makeDefault(t, id)
		}
		c.s.restart(c.Restarts)
		return nil, 0
	})
	s.Handle(certificateCRTAPI, "delete", http.MethodPost, func(q url.Values) (any, int) {
		var ids []string
		if json.Unmarshal([]byte(q.Get("ids")), &ids) != nil {
			return nil, 5503
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.writes++
		for _, id := range ids {
			if e := c.find(id); e != nil && e["is_default"] == true {
				return nil, 5501
			}
		}
		c.entries = slices.DeleteFunc(c.entries, func(e object) bool { return slices.Contains(ids, e["id"].(string)) })
		c.s.restart(c.Restarts)
		return nil, 0
	})
	return c
}

func (c *Certificates) receive(t testing.TB, q url.Values) (any, int) {
	pair, err := tls.X509KeyPair([]byte(q.Get("cert")), []byte(q.Get("key")))
	if err != nil {
		return nil, 5514
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writes++
	if c.RefuseImport != 0 {
		return nil, c.RefuseImport
	}
	q.Del("_sid")
	c.imports = append(c.imports, q)
	id := q.Get("id")
	e := c.find(id)
	if e == nil {
		if id != "" {
			return nil, 5503
		}
		c.made++
		id = fmt.Sprintf("made%d", c.made)
		e = object{"id": id, "is_default": false, "is_broken": false, "services": []any{}, "renewable": false, "user_deletable": true}
		c.entries = append(c.entries, e)
	}
	names := []any{}
	for _, n := range pair.Leaf.DNSNames {
		names = append(names, n)
	}
	for _, a := range pair.Leaf.IPAddresses {
		names = append(names, a.String())
	}
	e["desc"] = q.Get("desc")
	e["subject"] = object{"common_name": pair.Leaf.Subject.CommonName, "sub_alt_name": names}
	e["issuer"] = object{"common_name": pair.Leaf.Issuer.CommonName}
	e["valid_from"], e["valid_till"] = pair.Leaf.NotBefore.UTC().Format(dateLayout), pair.Leaf.NotAfter.UTC().Format(dateLayout)
	if c.Alter != nil {
		c.Alter(e)
	}
	c.pairs[id] = Issued{Certificate: q.Get("cert"), Key: q.Get("key")}
	if q.Get("as_default") == "true" {
		c.makeDefault(t, id)
	}
	c.s.restart(c.Restarts)
	return object{"restart_httpd": true}, 0
}

func (c *Certificates) find(id string) object {
	for _, e := range c.entries {
		if e["id"] == id {
			return e
		}
	}
	return nil
}

func (c *Certificates) makeDefault(t testing.TB, id string) {
	if c.IgnoreDefault {
		return
	}
	for _, e := range c.entries {
		e["is_default"] = e["id"] == id
	}
	if pair, ok := c.pairs[id]; ok && c.ServesDefault {
		go c.s.Serve(t, pair) // the answer to this request is still on its way
	}
}

// Edit changes the stored certificates, as someone in DSM's own interface.
func (c *Certificates) Edit(change func(entries []map[string]any) []map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = change(c.entries)
}

// Entry returns a copy of the first certificate with a description, or nil.
func (c *Certificates) Entry(description string) map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.entries {
		if e["desc"] == description {
			return clone(e)
		}
	}
	return nil
}

// Imports returns the parameters and files of every accepted import.
func (c *Certificates) Imports() []url.Values {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.imports)
}

// Writes counts the writes received.
func (c *Certificates) Writes() int { c.mu.Lock(); defer c.mu.Unlock(); return c.writes }
