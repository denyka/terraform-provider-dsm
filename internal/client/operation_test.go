package client_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/denyka/terraform-provider-dsm/internal/client"
)

func TestOperationEndsAtTheTimeout(t *testing.T) {
	s, c, _ := setup(t, func(cfg *client.Config) { cfg.Timeout = 100 * time.Millisecond })
	release := make(chan struct{})
	s.Handle("SYNO.Test", "slow", http.MethodGet, func(url.Values) (any, int) { <-release; return nil, 0 })
	defer close(release)
	ctx, cancel := c.Operation(t.Context())
	defer cancel()
	err := c.Call(ctx, client.Request{API: "SYNO.Test", Version: 1, Method: "slow"}, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v", err)
	}
}
