package client_test

import (
	"context"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/denyka/terraform-provider-dsm/internal/client"
)

const busyCode = 3112

var set = client.Request{API: "SYNO.Test", Version: 1, Method: "set", Write: "test", Busy: []int{busyCode}}

func write(ctx context.Context, c *client.Client, req client.Request) error {
	return c.Exclusive(ctx, req.Write, func(ctx context.Context) error { return c.Call(ctx, req, nil) })
}

func TestWritesDoNotOverlap(t *testing.T) {
	s, c, _ := setup(t, nil)
	var running, overlaps atomic.Int32
	s.Handle("SYNO.Test", "set", http.MethodGet, func(url.Values) (any, int) {
		if running.Add(1) > 1 {
			overlaps.Add(1)
		}
		time.Sleep(5 * time.Millisecond)
		running.Add(-1)
		return nil, 0
	})
	for _, err := range parallel(10, func() error { return write(t.Context(), c, set) }) {
		if err != nil {
			t.Error(err)
		}
	}
	if overlaps.Load() != 0 {
		t.Errorf("%d writes overlapped", overlaps.Load())
	}
}

func TestBusyIsRetriedWithinBounds(t *testing.T) {
	tests := map[string]struct {
		code      int // what DSM answers
		busyFor   int32
		wantCalls int32
		wantErr   bool
	}{
		"busy, then free":   {busyCode, 2, 3, false},
		"busy for ever":     {busyCode, 1000, 4, true},
		"permanent refusal": {3301, 1000, 1, true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s, c, _ := setup(t, nil)
			c.SetBackoff(time.Millisecond, time.Millisecond, time.Millisecond)
			var calls atomic.Int32
			s.Handle("SYNO.Test", "set", http.MethodGet, func(url.Values) (any, int) {
				if calls.Add(1) <= tt.busyFor {
					return nil, tt.code
				}
				return nil, 0
			})
			err := write(t.Context(), c, set)
			if (err != nil) != tt.wantErr || calls.Load() != tt.wantCalls {
				t.Errorf("%d calls, error %v", calls.Load(), err)
			}
		})
	}
}

func TestWriteOutsideExclusiveIsRefused(t *testing.T) {
	s, c, _ := setup(t, nil)
	if err := c.Call(t.Context(), set, nil); err == nil {
		t.Fatal("accepted")
	}
	if s.SignIns() != 0 {
		t.Error("a request was sent")
	}
}

func TestNestedExclusiveIsRefused(t *testing.T) {
	_, c, _ := setup(t, nil)
	err := c.Exclusive(t.Context(), "a", func(ctx context.Context) error {
		return c.Exclusive(ctx, "b", func(context.Context) error { return nil })
	})
	if err == nil {
		t.Fatal("accepted: two operations that nest in opposite order would wait for ever")
	}
}
