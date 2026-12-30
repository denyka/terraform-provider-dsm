package client_test

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/denyka/terraform-provider-dsm/internal/client"
	"github.com/denyka/terraform-provider-dsm/internal/fakedsm"
)

// unclear are answers that do not say whether DSM carried out the request.
var unclear = map[string]struct {
	status int
	body   string
}{
	"empty":       {http.StatusOK, ""},
	"not JSON":    {http.StatusOK, "ok"},
	"bad gateway": {http.StatusBadGateway, "bad gateway"},
	"a page":      {http.StatusBadGateway, "<html></html>"},
	"cut":         {http.StatusOK, `{"success": tr`},
}

func TestUnclearAnswerToACreateIsSettledByReading(t *testing.T) {
	t.Parallel()
	for name, a := range unclear {
		t.Run(name, func(t *testing.T) {
			f := certificateSetup(t)
			f.s.GarbleAnswer("import", a.status, a.body)
			made, err := f.create(t, "nas.example.com", nil)
			if err != nil || made.ID == "" || len(f.store.Imports()) != 1 {
				t.Errorf("certificate: %+v, %v", made, err)
			}
			s, c, store := proxySetup(t)
			s.GarbleAnswer("create", a.status, a.body)
			p, err := c.CreateReverseProxy(t.Context(), photos("photos"))
			if err != nil || p.ID == "" || store.Writes() != 1 {
				t.Errorf("entry: %+v, %v", p, err)
			}
		})
	}
}

func TestUnclearAnswerToAReadIsRepeatedAfterARestart(t *testing.T) {
	t.Parallel()
	s, c, _ := restarting(t)
	for name, a := range unclear {
		s.GarbleAnswer("list", a.status, a.body)
		if err := c.Call(t.Context(), list, nil); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Go's own connect timeout looks like the end of the context.
func TestConnectTimeoutIsRepeatedAfterARestart(t *testing.T) {
	t.Parallel()
	_, c, _ := restarting(t)
	first := true
	c.SetDial(func(ctx context.Context, network, address string) (net.Conn, error) {
		d := net.Dialer{}
		if first {
			first, d.Timeout = false, time.Nanosecond
		}
		return d.DialContext(ctx, network, address)
	})
	if err := c.Call(t.Context(), list, nil); err != nil || first {
		t.Errorf("got %v", err)
	}
}

// cancelWhen cancels the returned context once done reports true.
func cancelWhen(t *testing.T, done func() bool) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	go func() {
		for ctx.Err() == nil && !done() {
			time.Sleep(time.Millisecond)
		}
		cancel()
	}()
	return ctx
}

func TestCancelAfterAnAcceptedWriteKeepsTheID(t *testing.T) {
	t.Parallel()
	f := certificateSetup(t)
	ctx := cancelWhen(t, func() bool { return len(f.store.Imports()) != 0 })
	made, err := f.c.CreateCertificate(ctx, client.CertificateChange{Description: "nas", Bundle: f.bundle(t, "nas.example.com", time.Hour)})
	if made.ID == "" || ctx.Err() == nil {
		t.Errorf("the certificate is on the NAS and its id is lost: %+v, %v", made, err)
	}

	ctx = cancelWhen(t, func() bool { return len(f.store.Imports()) != 1 })
	made, err = f.c.CreateCertificate(ctx, client.CertificateChange{Description: "b", Default: on(true),
		Bundle: f.bundle(t, "b.example.com", time.Hour)})
	if made.ID == "" || !errors.Is(err, context.Canceled) || f.store.Entry("b")["is_default"] == true {
		t.Errorf("a cancelled run goes on with a new default: %+v, %v", made, err)
	}

	_, c, store := proxySetup(t)
	c.SetRestartPause(50 * time.Millisecond)
	ctx = cancelWhen(t, func() bool { return store.Writes() != 0 })
	if p, err := c.CreateReverseProxy(ctx, photos("photos")); p.ID == "" || ctx.Err() == nil {
		t.Errorf("the entry is on the NAS and its id is lost: %+v, %v", p, err)
	}
}

// The time limit leaves room to read the outcome of a write that never answers.
func TestTimeoutDuringAWriteKeepsTheID(t *testing.T) {
	s, c, _ := setup(t, func(cfg *client.Config) { cfg.RestartPause, cfg.Timeout = time.Millisecond, 600*time.Millisecond })
	c.SetBackoff(5 * time.Millisecond)
	s.ReverseProxies(t)
	s.DelayAnswer("create", time.Second)
	started := time.Now()
	made, err := c.CreateReverseProxy(t.Context(), photos("photos"))
	if err != nil || made.ID == "" || time.Since(started) > 600*time.Millisecond {
		t.Errorf("after %s: %+v, %v", time.Since(started), made, err)
	}
}

func TestWritesMeetTheRestart(t *testing.T) {
	t.Parallel()
	f := certificateSetup(t)
	f.store.Restarts = 80 * time.Millisecond
	f.c.SetRestartPause(20 * time.Millisecond)
	made, err := f.create(t, "nas.example.com", on(true))
	if err != nil || !made.Default {
		t.Errorf("certificate: %+v, %v", made, err)
	}

	_, c, store := proxySetup(t)
	store.Restarts = 80 * time.Millisecond
	c.SetRestartPause(20 * time.Millisecond)
	c.SetBackoff(5 * time.Millisecond)
	for i := range 3 {
		p, err := c.CreateReverseProxy(t.Context(), photos(fmt.Sprint("entry ", i)))
		if err != nil {
			t.Fatal(err)
		}
		if err := c.DeleteReverseProxy(t.Context(), p.ID); err != nil {
			t.Fatal(err)
		}
	}
}

// DSM's web server goes away after its answer: an entry must not hand on its turn before that.
func TestEntriesWaitForTheRestart(t *testing.T) {
	_, c, _ := proxySetup(t)
	c.SetRestartPause(50 * time.Millisecond)
	started := time.Now()
	if _, err := c.CreateReverseProxy(t.Context(), photos("photos")); err != nil || time.Since(started) < 50*time.Millisecond {
		t.Errorf("after %s: %v", time.Since(started), err)
	}
}

func TestObjectStoredInAnotherFormIsNotLost(t *testing.T) {
	t.Parallel()
	f := certificateSetup(t)
	f.store.Alter = func(e map[string]any) { e["subject"].(map[string]any)["common_name"] = "another name" }
	made, err := f.create(t, "nas.example.com", on(true))
	if made.ID == "" || err == nil || !strings.Contains(err.Error(), "another name") {
		t.Errorf("certificate: %+v, %v", made, err)
	}
	if f.store.Entry("nas.example.com")["is_default"] == true {
		t.Error("a certificate that is not the wanted one became the default")
	}

	_, c, store := proxySetup(t)
	store.Ignore(func(e map[string]any) { e["description"] = strings.TrimSpace(e["description"].(string)) })
	p, err := c.CreateReverseProxy(t.Context(), photos("photos "))
	if p.ID == "" || err == nil || !strings.Contains(err.Error(), "description") {
		t.Errorf("entry: %+v, %v", p, err)
	}
}

func TestForeignObjectInAnotherFormBlocksNothing(t *testing.T) {
	t.Parallel()
	for name, damage := range map[string]func(e map[string]any){
		"names": func(e map[string]any) { e["subject"] = map[string]any{"sub_alt_name": "text"} },
		"date":  func(e map[string]any) { e["valid_till"] = "soon" },
	} {
		f := certificateSetup(t)
		f.store.Edit(func(e []map[string]any) []map[string]any { damage(e[0]); return e })
		if _, err := f.c.Certificate(t.Context(), recordedDefault); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := f.create(t, "nas.example.com", nil); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := f.c.Certificate(t.Context(), "id-2"); err == nil || errors.Is(err, client.ErrNotFound) {
			t.Errorf("%s: the damaged one itself: %v", name, err)
		}
		if err := f.c.DeleteCertificate(t.Context(), "id-2"); err == nil {
			t.Errorf("%s: deleted unread", name)
		}
		f.store.Edit(func(e []map[string]any) []map[string]any { delete(e[0], "id"); return e })
		if _, err := f.c.Certificate(t.Context(), "gone"); err == nil || errors.Is(err, client.ErrNotFound) {
			t.Errorf("%s: with an unknown id in the list nothing is known to be gone: %v", name, err)
		}
	}
	_, c, store := proxySetup(t)
	store.Edit(func(e []map[string]any) []map[string]any { e[0]["backend"].(map[string]any)["protocol"] = 7; return e })
	if _, err := c.ReverseProxy(t.Context(), "UUID-8"); err != nil {
		t.Error(err)
	}
	if _, err := c.CreateReverseProxy(t.Context(), photos("photos")); err != nil {
		t.Error(err)
	}
	if _, err := c.ReverseProxy(t.Context(), "UUID-1"); err == nil || errors.Is(err, client.ErrNotFound) {
		t.Errorf("the damaged one itself: %v", err)
	}
}

// A broken certificate has no dates; it can still be replaced.
func TestBrokenCertificateCanBeRenewed(t *testing.T) {
	t.Parallel()
	f := certificateSetup(t)
	f.store.Edit(func(e []map[string]any) []map[string]any { e[0]["valid_from"], e[0]["valid_till"] = "", ""; return e })
	b := f.bundle(t, "nas.example.com", time.Hour)
	now, err := f.c.UpdateCertificate(t.Context(), client.CertificateChange{ID: "id-2", Description: "desc-1", Bundle: b})
	if err != nil || !now.Holds(b) {
		t.Errorf("got %+v, %v", now, err)
	}
}

func TestLostAnswerNamesItsCause(t *testing.T) {
	t.Parallel()
	s, c, store := proxySetup(t)
	p, err := c.FindReverseProxy(t.Context(), recordedEntry)
	if err != nil {
		t.Fatal(err)
	}
	store.Ignore(func(e map[string]any) { e["backend"].(map[string]any)["port"] = 20001 })
	s.GarbleAnswer("update", http.StatusBadGateway, "bad gateway")
	p.Destination.Port = 8080
	if _, err := c.UpdateReverseProxy(t.Context(), p); err == nil || !strings.Contains(err.Error(), "502") || !strings.Contains(err.Error(), "8080") {
		t.Errorf("got %v", err)
	}
}

func TestUpdateComparesTheCertificate(t *testing.T) {
	t.Parallel()
	f := certificateSetup(t)
	b := f.bundle(t, "nas.example.com", time.Hour)
	made, err := f.c.CreateCertificate(t.Context(), client.CertificateChange{Description: "nas", Bundle: b})
	if err != nil {
		t.Fatal(err)
	}
	change := client.CertificateChange{ID: made.ID, Description: "nas", Bundle: b}
	for i, want := range []int{1, 2, 3} { // held; asked for; replaced in DSM
		change.Resend = i == 1
		if i == 2 {
			f.store.Edit(func(e []map[string]any) []map[string]any {
				e[len(e)-1]["valid_till"] = "May  6 00:00:00 2034 GMT"
				return e
			})
		}
		if now, err := f.c.UpdateCertificate(t.Context(), change); err != nil || !now.Holds(b) || len(f.store.Imports()) != want {
			t.Errorf("%d: %d imports, want %d; %v", i, len(f.store.Imports()), want, err)
		}
	}
	change.Resend = true // the leaf cannot show whether the chain arrived
	f.s.DropAnswer("import")
	if _, err := f.c.UpdateCertificate(t.Context(), change); err == nil {
		t.Error("a chain that may not have arrived is reported as stored")
	}
}

func TestHolds(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		issue  func(*x509.Certificate)
		stored func(names []any) []any
		want   bool
	}{
		"as sent":        {want: true},
		"no common name": {issue: func(c *x509.Certificate) { c.Subject.CommonName = "" }, want: true},
		"wildcard":       {issue: func(c *x509.Certificate) { c.DNSNames = []string{"*.example.com", "example.com"} }, want: true},
		"address only":   {issue: func(c *x509.Certificate) { c.DNSNames = nil }, want: true},
		"another case":   {stored: func([]any) []any { return []any{"NAS.example.com", "127.0.0.1"} }, want: true},
		"no address":     {stored: func([]any) []any { return []any{"nas.example.com"} }, want: true}, // DSM may leave it out
		"address, named": {stored: func([]any) []any { return []any{"nas.example.com", "IP Address:127.0.0.1"} }, want: true},
		"a name less":    {stored: func([]any) []any { return []any{"127.0.0.1"} }},
		"a name more":    {stored: func(n []any) []any { return append(n, "b.example.com") }},
		"other address":  {stored: func([]any) []any { return []any{"nas.example.com", "127.0.0.2"} }},
	} {
		t.Run(name, func(t *testing.T) {
			f := certificateSetup(t)
			if tt.issue == nil {
				tt.issue = func(*x509.Certificate) {}
			}
			i := f.ca.IssueWith(t, "nas.example.com", time.Now().Add(time.Hour), tt.issue)
			b, err := client.ParseBundle(i.Certificate, "")
			if err == nil {
				err = b.SetKey(i.Key)
			}
			if err != nil {
				t.Fatal(err)
			}
			made, err := f.c.CreateCertificate(t.Context(), client.CertificateChange{Description: "nas", Bundle: b})
			if err != nil {
				t.Fatal(err)
			}
			if tt.stored != nil {
				f.store.Edit(func(e []map[string]any) []map[string]any {
					subject := e[len(e)-1]["subject"].(map[string]any)
					subject["sub_alt_name"] = tt.stored(subject["sub_alt_name"].([]any))
					return e
				})
			}
			if made, err = f.c.Certificate(t.Context(), made.ID); err != nil || made.Holds(b) != tt.want {
				t.Errorf("got %+v, %v", made, err)
			}
		})
	}
}

func TestChainGoesUpFromTheLeaf(t *testing.T) {
	t.Parallel()
	f := certificateSetup(t)
	middle := f.ca.Intermediate(t, "middle")
	i := middle.Issue(t, "nas.example.com", time.Now().Add(time.Hour))
	var first *client.Bundle
	for _, text := range []string{f.ca.Certificate + middle.Certificate + i.Certificate, i.Certificate + middle.Certificate + f.ca.Certificate} {
		b, err := client.ParseBundle(text, "")
		if err == nil {
			err = b.SetKey(i.Key)
		}
		if err != nil {
			t.Fatal(err)
		}
		if first == nil {
			first = b
			if _, err := f.c.CreateCertificate(t.Context(), client.CertificateChange{Description: "nas", Bundle: b}); err != nil {
				t.Fatal(err)
			}
			if got := f.store.Imports()[0].Get("inter_cert"); got != middle.Certificate+f.ca.Certificate {
				t.Error("the chain does not go up from the leaf")
			}
		}
		if !first.Same(b) {
			t.Error("another order of the PEM is another certificate")
		}
	}
	if got := f.s.UploadedFields(); !slices.Equal(got, []string{"key", "cert", "inter_cert", "id", "desc", "as_default"}) {
		t.Errorf("the import's fields are %v", got) // docs/dsm_api.md
	}
}

func TestDamagedPEMIsRefused(t *testing.T) {
	t.Parallel()
	i := fakedsm.NewAuthority(t, "root").Issue(t, "nas.example.com", time.Now().Add(time.Hour))
	indented := "  " + strings.ReplaceAll(i.Key, "\n", "\n  ")
	cutKey := strings.Replace(i.Key, "\n-----END", "!\n-----END", 1)
	cutCertificate := strings.Replace(i.Certificate, "\n-----END", "!\n-----END", 1)
	for name, tt := range map[string]struct{ certificate, intermediate, want string }{
		"indented key":        {i.Certificate + indented, "", "private key"},
		"damaged key":         {i.Certificate + cutKey, "", "private key"},
		"key in intermediate": {i.Certificate, cutKey, "private key"},
		"damaged certificate": {i.Certificate + cutCertificate, "", "cannot be read"},
	} {
		if _, err := client.ParseBundle(tt.certificate, tt.intermediate); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func headers(e map[string]any) string { return fmt.Sprint(e["customize_headers"]) }

func TestWebSocketAndOtherHeaders(t *testing.T) {
	t.Parallel()
	h := func(name, value string) any { return map[string]any{"name": name, "value": value} }
	upgrade, connection := h("Upgrade", "$http_upgrade"), h("Connection", "$connection_upgrade")
	for name, tt := range map[string]struct {
		before []any
		set    *bool
		want   []any
	}{
		"a lone one stays, unset": {[]any{upgrade}, nil, []any{upgrade}},
		"a lone one stays, off":   {[]any{upgrade}, on(false), []any{upgrade}},
		"on, once each":           {[]any{h("connection", "close"), h("X-Own", "a")}, on(true), []any{h("X-Own", "a"), upgrade, connection}},
		"off":                     {[]any{upgrade, h("X-Own", "a"), connection}, on(false), []any{h("X-Own", "a")}},
	} {
		_, c, store := proxySetup(t)
		store.Edit(func(e []map[string]any) []map[string]any { e[0]["customize_headers"] = tt.before; return e })
		p, err := c.ReverseProxy(t.Context(), "UUID-1")
		if err != nil {
			t.Fatal(err)
		}
		p.WebSocket, p.Destination.Port = tt.set, 8080
		if _, err := c.UpdateReverseProxy(t.Context(), p); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if got := headers(store.Entry(recordedEntry)); got != fmt.Sprint(tt.want) {
			t.Errorf("%s: %s", name, got)
		}
	}
}

func TestFindReverseProxyNamesDuplicates(t *testing.T) {
	t.Parallel()
	_, c, store := proxySetup(t)
	store.Edit(func(e []map[string]any) []map[string]any { e[1]["description"] = e[0]["description"]; return e })
	if _, err := c.FindReverseProxy(t.Context(), recordedEntry); err == nil || !strings.Contains(err.Error(), "UUID-1, UUID-8") {
		t.Errorf("got %v", err)
	}
}
