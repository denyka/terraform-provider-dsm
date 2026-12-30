package client_test

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/denyka/terraform-provider-dsm/internal/client"
)

func TestCrashedSignInIsNotRepeatedByEveryCaller(t *testing.T) {
	s, c, _ := setup(t, nil)
	c.SetSignInPause(time.Hour)
	s.CrashNext()
	for _, err := range parallel(10, func() error { return c.Call(t.Context(), list, nil) }) {
		if !errors.Is(err, client.ErrCrashed) {
			t.Errorf("got %v", err)
		}
	}
	if got := s.SignIns(); got != 0 {
		t.Errorf("%d more sign-ins followed the crash", got)
	}
	c.SetSignInPause(0)
	if err := c.Call(t.Context(), list, nil); err != nil {
		t.Errorf("the pause is over and DSM has recovered, yet: %v", err)
	}
}

func TestSignInWithoutTokenEndsItsSession(t *testing.T) {
	s, c, _ := setup(t, nil)
	s.OmitToken()
	for _, err := range parallel(10, func() error { return c.Call(t.Context(), list, nil) }) {
		if err == nil || !strings.Contains(err.Error(), "SynoToken") {
			t.Errorf("got %v", err)
		}
	}
	if s.SignIns() != 1 || s.SignOuts() != 1 {
		t.Errorf("%d sign-ins and %d sign-outs, want 1 and 1", s.SignIns(), s.SignOuts())
	}
}

func TestEverySessionCodeRenews(t *testing.T) {
	for _, code := range []int{106, 107, 119} {
		s, c, _ := setup(t, nil)
		var calls atomic.Int32
		s.Handle("SYNO.Test", "list", http.MethodGet, func(url.Values) (any, int) {
			if calls.Add(1) == 1 {
				return nil, code
			}
			return nil, 0
		})
		if err := c.Call(t.Context(), list, nil); err != nil || s.SignIns() != 2 {
			t.Errorf("code %d: %d sign-ins, %v", code, s.SignIns(), err)
		}
	}
}

func TestInsecureAcceptsAnUntrustedCertificate(t *testing.T) {
	_, c, _ := setup(t, func(cfg *client.Config) { cfg.CACertificate, cfg.Insecure = "", true })
	if err := c.Call(t.Context(), list, nil); err != nil {
		t.Fatal(err)
	}
}

func TestReservedParameterIsRefused(t *testing.T) {
	for _, name := range []string{"api", "version", "method", "_sid", "SynoToken"} {
		s, c, _ := setup(t, nil)
		req := list
		req.Params = url.Values{name: {"x"}}
		if err := c.Call(t.Context(), req, nil); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: got %v", name, err)
		}
		if s.SignIns() != 0 {
			t.Errorf("%s: a request was sent", name)
		}
	}
}

func TestRefusedCleanUpIsNotCalledARefusedSignIn(t *testing.T) {
	s, c, _ := setup(t, nil)
	s.OmitToken()
	s.RefuseSignOut(105)
	err := c.Call(t.Context(), list, nil)
	var refused *client.SignInError
	if err == nil || errors.As(err, &refused) || !strings.Contains(err.Error(), "SynoToken") {
		t.Errorf("got %v", err)
	}
}
