package client_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/denyka/terraform-provider-dsm/internal/client"
	"github.com/denyka/terraform-provider-dsm/internal/fakedsm"
)

const recordedEntry = "description-3" // of the recording

func proxySetup(t *testing.T) (*fakedsm.Server, *client.Client, *fakedsm.ReverseProxies) {
	t.Helper()
	s, c, _ := setup(t, func(cfg *client.Config) { cfg.RestartPause = time.Millisecond })
	c.SetBackoff(time.Millisecond)
	return s, c, s.ReverseProxies(t)
}

func on(b bool) *bool { return &b }

func photos(description string) client.ReverseProxy {
	return client.ReverseProxy{Description: description,
		Source:      client.Endpoint{Protocol: client.HTTPS, Host: "photos.example.com", Port: 443},
		Destination: client.Endpoint{Protocol: client.HTTP, Host: "127.0.0.1", Port: 2342},
		WebSocket:   on(true), HTTP2: on(true), HSTS: on(false)}
}

func TestReverseProxyIsCreatedAndFound(t *testing.T) {
	_, c, store := proxySetup(t)
	made, err := c.CreateReverseProxy(t.Context(), photos("photos"))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{made.ID, "photos"} {
		got, err := c.FindReverseProxy(t.Context(), key)
		if err != nil || !reflect.DeepEqual(got, made) {
			t.Errorf("%s: got %+v, %v", key, got, err)
		}
	}
	// DSM's own interface writes the same fields, as the recording shows.
	want, got := store.Entry(recordedEntry), store.Entry("photos")
	for name := range want {
		if _, ok := got[name]; !ok {
			t.Errorf("a new entry has no %s", name)
		}
	}
}

func TestCreateLeavesUnsetSwitchesOff(t *testing.T) {
	_, c, _ := proxySetup(t)
	p := photos("photos")
	p.WebSocket, p.HTTP2, p.HSTS = nil, nil, nil
	made, err := c.CreateReverseProxy(t.Context(), p)
	if err != nil || *made.WebSocket || *made.HTTP2 || *made.HSTS {
		t.Errorf("got %+v, %v", made, err)
	}
}

func TestCreateRefusesATakenDescription(t *testing.T) {
	_, c, store := proxySetup(t)
	_, err := c.CreateReverseProxy(t.Context(), photos(recordedEntry))
	if err == nil || !strings.Contains(err.Error(), "UUID-1") || !strings.Contains(err.Error(), "import") {
		t.Errorf("got %v", err)
	}
	if store.Writes() != 0 {
		t.Error("a write was sent")
	}
}

func TestLostAnswerToACreate(t *testing.T) {
	s, c, store := proxySetup(t)
	s.DropAnswer("create")
	made, err := c.CreateReverseProxy(t.Context(), photos("photos"))
	if err != nil || made.ID == "" || store.Writes() != 1 {
		t.Errorf("got %+v after %d writes, %v", made, store.Writes(), err)
	}
}

func TestManyCreatesAtOnce(t *testing.T) {
	_, c, store := proxySetup(t)
	names := make(chan string, 10)
	for i := range 10 {
		names <- fmt.Sprint("entry ", i)
	}
	for _, err := range parallel(10, func() error {
		_, err := c.CreateReverseProxy(t.Context(), photos(<-names))
		return err
	}) {
		if err != nil {
			t.Error(err)
		}
	}
	for i := range 10 {
		if store.Entry(fmt.Sprint("entry ", i)) == nil {
			t.Errorf("entry %d is lost", i)
		}
	}
}

func TestUpdateKeepsWhatItDoesNotManage(t *testing.T) {
	_, c, store := proxySetup(t)
	store.Edit(func(e []map[string]any) []map[string]any {
		e[0]["_key"], e[0]["proxy_read_timeout"] = "k", 3600
		e[0]["frontend"].(map[string]any)["acl"] = "profile"
		e[0]["customize_headers"] = append([]any{map[string]any{"name": "X-Own", "value": "kept"}}, e[0]["customize_headers"].([]any)...)
		return e
	})
	before := store.Entry(recordedEntry)
	p, err := c.FindReverseProxy(t.Context(), recordedEntry)
	if err != nil {
		t.Fatal(err)
	}
	p.Destination.Port, p.WebSocket, p.HTTP2, p.HSTS = 8080, nil, nil, nil
	if _, err := c.UpdateReverseProxy(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	before["backend"].(map[string]any)["port"] = float64(8080)
	if got := store.Entry(recordedEntry); !reflect.DeepEqual(got, before) {
		t.Errorf("got  %v\nwant %v", got, before)
	}

	p.WebSocket = on(false)
	if _, err := c.UpdateReverseProxy(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(store.Entry(recordedEntry)["customize_headers"]); got != "[map[name:X-Own value:kept]]" {
		t.Errorf("without WebSocket the headers are %s", got)
	}
}

func TestUpdateWithoutADifferenceSendsNothing(t *testing.T) {
	_, c, store := proxySetup(t)
	p, err := c.FindReverseProxy(t.Context(), recordedEntry)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpdateReverseProxy(t.Context(), p); err != nil || store.Writes() != 0 {
		t.Errorf("%d writes, %v", store.Writes(), err)
	}
}

func TestIgnoredValueIsAnError(t *testing.T) {
	_, c, store := proxySetup(t)
	store.Ignore(func(e map[string]any) {
		e["frontend"].(map[string]any)["https"] = map[string]any{"hsts": false}
	})
	made, err := c.CreateReverseProxy(t.Context(), photos("photos"))
	if err == nil || !strings.Contains(err.Error(), "http2") || strings.Contains(err.Error(), "hsts") {
		t.Errorf("got %v", err)
	}
	if made.ID == "" || made.HTTP2 == nil || *made.HTTP2 {
		t.Errorf("what DSM holds is lost: %+v", made)
	}
}

func TestDeleteReverseProxy(t *testing.T) {
	s, c, store := proxySetup(t)
	s.DropAnswer("delete")
	for range 2 { // the second finds nothing to do
		if err := c.DeleteReverseProxy(t.Context(), "UUID-1"); err != nil {
			t.Error(err)
		}
	}
	if store.Entry(recordedEntry) != nil || store.Entry("description-9") == nil || store.Writes() != 1 {
		t.Errorf("%d writes; the wrong entries are left", store.Writes())
	}
}

func TestAbsentIsNotTheSameAsUnreadable(t *testing.T) {
	s, c, _ := proxySetup(t)
	if _, err := c.FindReverseProxy(t.Context(), "none"); !errors.Is(err, client.ErrNotFound) {
		t.Errorf("got %v", err)
	}
	if _, err := c.UpdateReverseProxy(t.Context(), client.ReverseProxy{ID: "none"}); !errors.Is(err, client.ErrNotFound) {
		t.Errorf("got %v", err)
	}
	s.CrashNext()
	if _, err := c.FindReverseProxy(t.Context(), "UUID-1"); err == nil || errors.Is(err, client.ErrNotFound) {
		t.Errorf("a crash means not found: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.FindReverseProxy(ctx, "UUID-1"); err == nil || errors.Is(err, client.ErrNotFound) {
		t.Errorf("a cancelled run means not found: %v", err)
	}
}
