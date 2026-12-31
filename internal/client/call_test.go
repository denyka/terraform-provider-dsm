package client_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/denyka/terraform-provider-dsm/internal/client"
	"github.com/denyka/terraform-provider-dsm/internal/fakedsm"
)

var list = client.Request{API: "SYNO.Test", Version: 1, Method: "list"}

type logs struct {
	mu   sync.Mutex
	text strings.Builder
}

func (l *logs) debug(_ context.Context, msg string, fields map[string]any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintln(&l.text, msg, fields)
}

func setup(t *testing.T, change func(*client.Config)) (*fakedsm.Server, *client.Client, *logs) {
	t.Helper()
	s := fakedsm.New(t)
	s.Handle("SYNO.Test", "list", http.MethodGet, func(p url.Values) (any, int) {
		return map[string]string{"echo": p.Get("name")}, 0
	})
	l := &logs{}
	cfg := client.Config{Host: s.URL, Username: fakedsm.Username, Password: fakedsm.Password,
		CACertificate: s.CACertificate, Debug: l.debug}
	if change != nil {
		change(&cfg)
	}
	c, err := client.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s, c, l
}

func noSecrets(t *testing.T, s *fakedsm.Server, texts ...string) {
	t.Helper()
	for _, text := range texts {
		for _, secret := range s.Secrets() {
			if strings.Contains(text, secret) {
				t.Errorf("a secret is shown in: %s", text)
			}
		}
	}
}

func parallel(n int, f func() error) []error {
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { errs[i] = f() })
	}
	wg.Wait()
	return errs
}

func TestCallReadsData(t *testing.T) {
	s, c, l := setup(t, nil)
	req := list
	req.Params = url.Values{"name": {"private-value"}}
	var out struct{ Echo string }
	if err := c.Call(t.Context(), req, &out); err != nil {
		t.Fatal(err)
	}
	if out.Echo != "private-value" {
		t.Errorf("read %q", out.Echo)
	}
	if !strings.Contains(l.text.String(), "SYNO.Test") {
		t.Error("the call is not logged")
	}
	if strings.Contains(l.text.String(), "private-value") {
		t.Error("a parameter's value is logged")
	}
	noSecrets(t, s, l.text.String())
}

func TestPostKeepsSessionInQuery(t *testing.T) {
	s, c, _ := setup(t, nil)
	s.Handle("SYNO.Test", "find", http.MethodPost, func(p url.Values) (any, int) { return p.Get("name"), 0 })
	var out string
	err := c.Call(t.Context(), client.Request{API: "SYNO.Test", Version: 1, Method: "find", Post: true,
		Params: url.Values{"name": {"x"}}}, &out)
	if err != nil || out != "x" {
		t.Fatalf("got %q, %v", out, err)
	}
}

func TestExpiredSessionIsRenewedOnce(t *testing.T) {
	s, c, _ := setup(t, nil)
	if err := c.Call(t.Context(), list, nil); err != nil {
		t.Fatal(err)
	}
	s.ExpireSessions()
	for _, err := range parallel(10, func() error { return c.Call(t.Context(), list, nil) }) {
		if err != nil {
			t.Error(err)
		}
	}
	if got := s.SignIns(); got != 2 {
		t.Errorf("%d sign-ins, want 2", got)
	}
}

func TestSessionThatStaysExpiredEnds(t *testing.T) {
	s, c, _ := setup(t, nil)
	s.Handle("SYNO.Test", "list", http.MethodGet, func(url.Values) (any, int) { return nil, 119 })
	var apiErr *client.APIError
	if err := c.Call(t.Context(), list, nil); !errors.As(err, &apiErr) || apiErr.Code != 119 {
		t.Fatalf("got %v", err)
	}
	if got := s.SignIns(); got != 2 {
		t.Errorf("%d sign-ins, want 2", got)
	}
}

func TestRefusedSignInIsNeverRetried(t *testing.T) {
	s, c, _ := setup(t, func(cfg *client.Config) { cfg.Password = "wrong" })
	for _, err := range parallel(10, func() error { return c.Call(t.Context(), list, nil) }) {
		var refused *client.SignInError
		if !errors.As(err, &refused) || refused.Code != 400 {
			t.Errorf("got %v", err)
		}
	}
	if got := s.SignIns(); got != 1 {
		t.Errorf("%d sign-ins reached DSM, want 1", got)
	}
}

func TestTwoFactorIsExplained(t *testing.T) {
	for _, code := range []int{403, 406} {
		s, c, _ := setup(t, nil)
		s.RefuseSignIn(code)
		if err := c.Call(t.Context(), list, nil); err == nil || !strings.Contains(err.Error(), "two-factor") {
			t.Errorf("code %d: %v", code, err)
		}
	}
}

func TestFailuresAreNamedWithoutSecrets(t *testing.T) {
	s, c, _ := setup(t, nil)
	if err := c.Call(t.Context(), list, nil); err != nil {
		t.Fatal(err)
	}

	s.CrashNext()
	crashed := c.Call(t.Context(), list, nil)
	if !errors.Is(crashed, client.ErrCrashed) {
		t.Errorf("a crash answers %v", crashed)
	}

	s.RedirectNext("https://elsewhere.example.com/login?next=x")
	redirected := c.Call(t.Context(), list, nil)
	if redirected == nil || !strings.Contains(redirected.Error(), "https://elsewhere.example.com") {
		t.Errorf("a redirect answers %v", redirected)
	}

	unknown := c.Call(t.Context(), client.Request{API: "SYNO.None", Version: 1, Method: "list"}, nil)
	var apiErr *client.APIError
	if !errors.As(unknown, &apiErr) || apiErr.Code != 102 {
		t.Errorf("an unknown API answers %v", unknown)
	}

	s.Close()
	gone := c.Call(t.Context(), list, nil)
	if gone == nil {
		t.Fatal("a closed server answers")
	}
	noSecrets(t, s, crashed.Error(), redirected.Error(), unknown.Error(), gone.Error())
}

func TestUntrustedCertificateIsRefused(t *testing.T) {
	s, c, _ := setup(t, func(cfg *client.Config) { cfg.CACertificate = "" })
	if err := c.Call(t.Context(), list, nil); err == nil {
		t.Fatal("accepted")
	}
	if got := s.SignIns(); got != 0 {
		t.Errorf("the password was sent %d times", got)
	}
}

func TestCloseSignsOut(t *testing.T) {
	s, c, _ := setup(t, nil)
	if err := c.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := c.Call(t.Context(), list, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s.SignIns() != 1 || s.SignOuts() != 1 {
		t.Errorf("%d sign-ins and %d sign-outs, want 1 and 1", s.SignIns(), s.SignOuts())
	}
}
