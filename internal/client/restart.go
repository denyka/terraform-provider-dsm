package client

import (
	"context"
	"crypto/tls"
	"errors"
	"time"
)

// transportError is a request without an answer from DSM, or with one that is not from its web API.
type transportError struct{ error }

func (e *transportError) Error() string {
	var untrusted *tls.CertificateVerificationError
	if errors.As(e.error, &untrusted) {
		return "DSM's certificate is not trusted: " + untrusted.Err.Error() +
			"; add its authority to ca_certificate, and use a host name the certificate holds"
	}
	return e.error.Error()
}

func (e *transportError) Unwrap() error { return e.error }

// notSentError is a failure before the request left: no connection, or no session.
type notSentError struct{ error }

func (e *notSentError) Unwrap() error { return e.error }

// whileRestarting repeats call while DSM's web server may still be coming back from a restart.
func (c *Client) whileRestarting(ctx context.Context, req Request, call func() error) error {
	for i := 0; ; i++ {
		err := call()
		if err == nil || time.Since(time.Unix(0, c.restarted.Load())) > c.restartWindow || ctx.Err() != nil || !repeatable(req, err) {
			return err
		}
		select {
		case <-time.After(c.backoff[min(i, len(c.backoff)-1)]):
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		}
	}
}

// repeatable is false for a write that DSM may have received. It does not look for the end of the context: a connect
// timeout of Go looks the same.
func repeatable(req Request, err error) bool {
	var notSent *notSentError
	if req.Write != "" && !errors.As(err, &notSent) {
		return false
	}
	var untrusted *tls.CertificateVerificationError
	if errors.As(err, &untrusted) {
		return false
	}
	var transport *transportError
	return errors.Is(err, ErrCrashed) || errors.As(err, &transport)
}
