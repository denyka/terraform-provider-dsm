package client_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/denyka/terraform-provider-dsm/internal/client"
	"github.com/denyka/terraform-provider-dsm/internal/fakedsm"
)

const uploadedKey = "uploaded-private-key"

var upload = client.Request{API: "SYNO.Test", Version: 1, Method: "import", Post: true, Write: "test", Restarts: true,
	Files: []client.File{{Field: "key", Name: "key.pem", Content: []byte(uploadedKey)}, {Field: "cert", Name: "cert.pem", Content: []byte("c")},
		{Field: "id"}, {Field: "desc", Content: []byte("d")}}}

// restarting is a setup whose upload has just been accepted.
func restarting(t *testing.T) (*fakedsm.Server, *client.Client, *atomic.Int32) {
	t.Helper()
	s, c, _ := setup(t, nil)
	c.SetBackoff(5 * time.Millisecond)
	c.SetSignInPause(5 * time.Millisecond)
	var writes atomic.Int32
	s.Handle("SYNO.Test", "import", http.MethodPost, func(url.Values) (any, int) { return nil, 0 })
	s.Handle("SYNO.Test", "set", http.MethodGet, func(url.Values) (any, int) { writes.Add(1); return nil, 0 })
	if err := write(t.Context(), c, upload); err != nil {
		t.Fatal(err)
	}
	return s, c, &writes
}

func downFor(s *fakedsm.Server, d time.Duration) {
	s.Down()
	time.AfterFunc(d, s.Up)
}

func TestUploadSendsFilesAndFields(t *testing.T) {
	s, c, l := setup(t, nil)
	var got url.Values
	s.Handle("SYNO.Test", "import", http.MethodPost, func(p url.Values) (any, int) { got = p; return nil, 5514 })
	err := write(t.Context(), c, upload)
	if err == nil || strings.Contains(err.Error(), uploadedKey) {
		t.Errorf("got %v", err)
	}
	if got.Get("key") != uploadedKey || got.Get("cert") != "c" || got.Get("desc") != "d" || !got.Has("id") {
		t.Errorf("DSM received the fields %v", len(got))
	}
	if strings.Contains(l.text.String(), uploadedKey) {
		t.Error("the key is logged")
	}
	noSecrets(t, s, l.text.String(), err.Error())
}

func TestReadSurvivesARestart(t *testing.T) {
	s, c, _ := restarting(t)
	downFor(s, 50*time.Millisecond)
	if err := c.Call(t.Context(), list, nil); err != nil {
		t.Error(err)
	}
	s.CrashNext()
	if err := c.Call(t.Context(), list, nil); err != nil {
		t.Errorf("a crash page ends the read: %v", err)
	}
	s.ExpireSessions()
	downFor(s, 50*time.Millisecond)
	if err := c.Call(t.Context(), list, nil); err != nil {
		t.Errorf("a sign-in during the restart: %v", err)
	}
}

func TestWriteDuringARestart(t *testing.T) {
	s, c, writes := restarting(t)
	downFor(s, 50*time.Millisecond)
	if err := write(t.Context(), c, set); err != nil || writes.Load() != 1 {
		t.Errorf("a write that never connected: sent %d times, %v", writes.Load(), err)
	}
	s.DropNext()
	if err := write(t.Context(), c, set); err == nil || writes.Load() != 2 {
		t.Errorf("a write whose answer is lost was carried out %d times, want 1; %v", writes.Load()-1, err)
	}
	s.CrashNext()
	if err := write(t.Context(), c, set); !errors.Is(err, client.ErrCrashed) || writes.Load() != 2 {
		t.Errorf("a write that met a crash page: %d, %v", writes.Load(), err)
	}
}

func TestNoRestartNoPatience(t *testing.T) {
	s, c, _ := setup(t, nil)
	c.SetBackoff(time.Hour)
	if err := c.Call(t.Context(), list, nil); err != nil {
		t.Fatal(err)
	}
	s.Down()
	if err := c.Call(t.Context(), list, nil); err == nil {
		t.Error("accepted")
	}
}

func TestRestartWindowEnds(t *testing.T) {
	s, c, _ := restarting(t)
	c.SetRestartWindow(30 * time.Millisecond)
	s.Down()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := c.Call(ctx, list, nil); err == nil || ctx.Err() != nil {
		t.Errorf("a server that stays away: %v", err)
	}
}

func TestCancelEndsAWaitForARestart(t *testing.T) {
	s, c, _ := restarting(t)
	c.SetBackoff(time.Hour)
	s.Down()
	endsWhenCancelled(t, func(ctx context.Context) error { return c.Call(ctx, list, nil) })
}

func TestUntrustedCertificateIsNotRepeated(t *testing.T) {
	s, c, _ := restarting(t)
	c.SetBackoff(time.Hour)
	s.Serve(t, fakedsm.NewAuthority(t, "other").Issue(t, "nas.example.com", time.Now().Add(time.Hour)))
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	err := c.Call(ctx, list, nil)
	if err == nil || ctx.Err() != nil || !strings.Contains(err.Error(), "ca_certificate") {
		t.Errorf("got %v", err)
	}
}

func TestTimeoutStartsWithTheTurn(t *testing.T) {
	_, c, _ := setup(t, func(cfg *client.Config) { cfg.Timeout = 150 * time.Millisecond })
	for _, err := range parallel(3, func() error {
		return c.Exclusive(t.Context(), "test", func(ctx context.Context) error {
			select {
			case <-time.After(100 * time.Millisecond):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}) {
		if err != nil {
			t.Error(err)
		}
	}
	err := c.Exclusive(t.Context(), "test", func(ctx context.Context) error {
		select {
		case <-time.After(2 * time.Second):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("no time limit: %v", err)
	}
}
