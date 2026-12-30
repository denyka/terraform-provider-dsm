package client_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/denyka/terraform-provider-dsm/internal/client"
)

// Go repeats a GET by itself when a reused connection closes without an answer.
func TestLostAnswerDoesNotRepeatAWrite(t *testing.T) {
	s, c, _ := setup(t, nil)
	var writes atomic.Int32
	s.Handle("SYNO.Test", "set", http.MethodGet, func(url.Values) (any, int) { writes.Add(1); return nil, 0 })
	if err := c.Call(t.Context(), list, nil); err != nil {
		t.Fatal(err)
	}
	s.DropNext()
	if err := write(t.Context(), c, set); err == nil {
		t.Error("a lost answer is reported as a success")
	}
	if writes.Load() != 1 {
		t.Errorf("DSM carried out the write %d times", writes.Load())
	}
}

func TestLostAnswerDoesNotRepeatASignIn(t *testing.T) {
	s, c, _ := setup(t, nil)
	if err := c.Call(t.Context(), list, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.DropNext()
	if err := c.Call(t.Context(), list, nil); err == nil {
		t.Error("a lost answer is reported as a success")
	}
	if got := s.SignIns(); got != 2 {
		t.Errorf("%d sign-ins reached DSM, want 2", got)
	}
}

func TestCommonBusyCodeIsRetried(t *testing.T) {
	for _, code := range []int{109, 110, 111, 117, 118} {
		s, c, _ := setup(t, nil)
		c.SetBackoff(time.Millisecond)
		var calls atomic.Int32
		s.Handle("SYNO.Test", "list", http.MethodGet, func(url.Values) (any, int) {
			if calls.Add(1) == 1 {
				return nil, code
			}
			return nil, 0
		})
		if err := c.Call(t.Context(), list, nil); err != nil {
			t.Errorf("code %d: %v", code, err)
		}
	}
}

func TestBusySignInIsNoRefusal(t *testing.T) {
	s, c, _ := setup(t, nil)
	c.SetBackoff(time.Millisecond)
	s.RefuseSignIn(117)
	err := c.Call(t.Context(), list, nil)
	var refused *client.SignInError
	if err == nil || errors.As(err, &refused) {
		t.Errorf("got %v", err)
	}
	if got := s.SignIns(); got != 2 {
		t.Errorf("%d sign-ins, want 2: one retry", got)
	}
	s.RefuseSignIn(0)
	if err := c.Call(t.Context(), list, nil); err != nil {
		t.Errorf("DSM has recovered, yet: %v", err)
	}
}

// endsWhenCancelled lets f block before it cancels it.
func endsWhenCancelled(t *testing.T, f func(context.Context) error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- f(ctx) }()
	select {
	case err := <-done:
		t.Fatalf("it did not wait: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("it still waits after the run was cancelled")
	}
}

func TestCancelEndsAWaitForTheTurn(t *testing.T) {
	_, c, _ := setup(t, nil)
	nothing := func(context.Context) error { return nil }
	err := c.Exclusive(t.Context(), "test", func(context.Context) error {
		endsWhenCancelled(t, func(ctx context.Context) error { return c.Exclusive(ctx, "test", nothing) })
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Exclusive(t.Context(), "test", nothing); err != nil {
		t.Errorf("the queue is stuck: %v", err)
	}
}

func TestCancelEndsABusyWait(t *testing.T) {
	s, c, _ := setup(t, nil)
	c.SetBackoff(time.Hour)
	s.Handle("SYNO.Test", "set", http.MethodGet, func(url.Values) (any, int) { return nil, busyCode })
	endsWhenCancelled(t, func(ctx context.Context) error { return write(ctx, c, set) })
}

func TestCancelEndsAWaitForAnotherSignIn(t *testing.T) {
	s, c, _ := setup(t, nil)
	release, first := make(chan struct{}), make(chan error, 1)
	letGo := sync.OnceFunc(func() { close(release) })
	t.Cleanup(letGo) // a failed test must not leave the server waiting
	s.Hold("login", release)
	go func() { first <- c.Call(context.Background(), list, nil) }()
	time.Sleep(20 * time.Millisecond) // the first call takes the sign-in's turn
	endsWhenCancelled(t, func(ctx context.Context) error { return c.Call(ctx, list, nil) })
	letGo()
	if err := <-first; err != nil {
		t.Error(err)
	}
}

// DSM answers 404 on its usual ports where it has a customized domain.
func TestPageNamesItsStatus(t *testing.T) {
	for status, want := range map[int]string{http.StatusNotFound: "the port of host", http.StatusBadGateway: "502"} {
		s, c, _ := setup(t, nil)
		s.PageNext(status)
		err := c.Call(t.Context(), list, nil)
		if !errors.Is(err, client.ErrCrashed) || !strings.Contains(err.Error(), want) {
			t.Errorf("status %d: %v", status, err)
		}
		if !strings.Contains(err.Error(), s.URL+" ") || strings.Contains(err.Error(), "webapi") {
			t.Errorf("status %d: the address is not named, or more than it: %v", status, err)
		}
		noSecrets(t, s, err.Error())
		if status == http.StatusNotFound && strings.Contains(err.Error(), "crashed") {
			t.Errorf("a wrong port is called a crash: %v", err)
		}
	}
}
