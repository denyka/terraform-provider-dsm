package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"time"
)

const authAPI, authVersion = "SYNO.API.Auth", 7

type session struct{ id, token string }

// session returns the current session, or signs in where there is none or it is the stale one.
// A refusal is kept for good: parallel calls that each tried again could trip DSM's Auto Block. A crash is
// kept for a pause, since DSM restarts its web server after some changes.
func (c *Client) session(ctx context.Context, stale string) (session, error) {
	select {
	case c.signInTurn <- struct{}{}:
		defer func() { <-c.signInTurn }()
	case <-ctx.Done():
		return session{}, ctx.Err()
	}
	if c.failed != nil && (c.failedAt.IsZero() || time.Since(c.failedAt) < c.signInPause) {
		return session{}, c.failed
	}
	if c.current.id != "" && c.current.id != stale {
		return c.current, nil
	}
	c.current, c.failed, c.failedAt = session{}, nil, time.Time{}

	s, err := c.signIn(ctx)
	var apiErr *APIError
	switch {
	case err == nil:
		c.current = s
	case errors.Is(err, errNoSession): // before the next case: it may hold the sign-out's own refusal
		c.failed = err
	case errors.As(err, &apiErr) && !slices.Contains(commonBusy, apiErr.Code):
		c.failed = &SignInError{Code: apiErr.Code}
		return session{}, c.failed
	case errors.Is(err, ErrCrashed):
		c.failed, c.failedAt = err, time.Now()
	}
	return s, err
}

var errNoSession = errors.New("DSM accepted the sign-in without a session id and a SynoToken")

func (c *Client) signIn(ctx context.Context) (session, error) {
	data, err := c.send(ctx, Request{API: authAPI, Version: authVersion, Method: "login", Post: true, Params: url.Values{
		"account": {c.cfg.Username}, "passwd": {c.cfg.Password}, "format": {"sid"}, "enable_syno_token": {"yes"},
	}}, session{})
	if err != nil {
		return session{}, err
	}
	var answer struct{ SID, SynoToken string }
	if err := json.Unmarshal(data, &answer); err != nil {
		return session{}, errNoSession
	}
	s := session{id: answer.SID, token: answer.SynoToken}
	if s.id == "" || s.token == "" {
		if s.id != "" {
			return session{}, errors.Join(errNoSession, c.signOut(ctx, s))
		}
		return session{}, errNoSession
	}
	return s, nil
}

func (c *Client) signOut(ctx context.Context, s session) error {
	_, err := c.send(ctx, Request{API: authAPI, Version: authVersion, Method: "logout"}, s)
	return err
}

// Close signs out where there is a session.
func (c *Client) Close(ctx context.Context) error {
	select {
	case c.signInTurn <- struct{}{}:
		defer func() { <-c.signInTurn }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if c.current.id == "" {
		return nil
	}
	s := c.current
	c.current = session{}
	return c.signOut(ctx, s)
}
