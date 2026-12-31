package client

import (
	"context"
	"net"
	"net/http"
	"time"
)

// SetSignInPause replaces the time a crashed sign-in is not tried again.
func (c *Client) SetSignInPause(d time.Duration) { c.signInPause = d }

// SetBackoff replaces the waits between busy retries.
func (c *Client) SetBackoff(waits ...time.Duration) { c.backoff = waits }

// SetRestartWindow replaces how long a restart of DSM's web server is waited for.
func (c *Client) SetRestartWindow(d time.Duration) { c.restartWindow = d }

// SetDial replaces how reads connect.
func (c *Client) SetDial(dial func(ctx context.Context, network, address string) (net.Conn, error)) {
	c.http.Transport.(*http.Transport).DialContext = dial
}

// SetRestartPause replaces how long a change waits for DSM's web server to go away.
func (c *Client) SetRestartPause(d time.Duration) { c.cfg.RestartPause = d }
