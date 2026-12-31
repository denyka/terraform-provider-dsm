package client

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

type heldKey struct{}

// turns holds one turn per subsystem.
type turns struct {
	mu          sync.Mutex
	bySubsystem map[string]chan struct{}
}

func (t *turns) of(subsystem string) chan struct{} {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.bySubsystem == nil {
		t.bySubsystem = map[string]chan struct{}{}
	}
	if t.bySubsystem[subsystem] == nil {
		t.bySubsystem[subsystem] = make(chan struct{}, 1)
	}
	return t.bySubsystem[subsystem]
}

// Exclusive runs f while no other f of the same subsystem runs. It does not nest. The time limit of f starts
// with its turn.
func (c *Client) Exclusive(ctx context.Context, subsystem string, f func(ctx context.Context) error) error {
	if held, ok := ctx.Value(heldKey{}).(string); ok {
		return fmt.Errorf("a bug in the provider: %s is requested while %s is held", subsystem, held)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	turn := c.turns.of(subsystem)
	select {
	case turn <- struct{}{}:
		defer func() { <-turn }()
	case <-ctx.Done():
		return ctx.Err()
	}
	ctx, cancel := c.Operation(context.WithValue(ctx, heldKey{}, subsystem))
	defer cancel()
	return f(ctx)
}

// retryBusy repeats call while it answers a common busy code or one of busy, as often as there are waits.
func (c *Client) retryBusy(ctx context.Context, busy []int, call func() error) error {
	busy = slices.Concat(commonBusy, busy)
	for _, wait := range c.backoff {
		err := call()
		var apiErr *APIError
		if !errors.As(err, &apiErr) || !slices.Contains(busy, apiErr.Code) {
			return err
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		}
	}
	return call()
}
