package client

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
)

// ErrCrashed is returned where DSM answers with an HTML page.
var ErrCrashed = errors.New("DSM answered with an HTML page")

type pageError struct {
	address string // scheme, name and port only
	status  int
}

func (e *pageError) Error() string {
	if e.status == http.StatusNotFound {
		return fmt.Sprintf("DSM's web API is not at %s (HTTP status 404): check the name and the port of host; with a customized "+
			"domain DSM answers there on 443, and no longer on 5000 and 5001", e.address)
	}
	return fmt.Sprintf("%s answered with an HTML page (HTTP status %d): DSM's web service crashed or something else answers there",
		e.address, e.status)
}

func (e *pageError) Is(target error) bool { return target == ErrCrashed }

// Codes of any API (docs/dsm_api.md).
const (
	codeSessionTimeout    = 106
	codeSessionDuplicated = 107
	codeSessionInvalid    = 119
)

// commonBusy are the codes that mean "busy" for every API.
var commonBusy = []int{109, 110, 111, 117, 118}

var commonMeaning = map[int]string{
	101:                   "DSM found no API, method or version in the request",
	102:                   "the API does not exist on this DSM",
	103:                   "the method does not exist on this DSM",
	105:                   "the account has no permission",
	codeSessionTimeout:    "the session timed out",
	codeSessionDuplicated: "another sign-in ended the session",
	codeSessionInvalid:    "the session is unknown or expired",
}

// apiMeaning holds the codes whose meaning is known for one API only.
var apiMeaning = map[string]map[int]string{
	certificateAPI: {
		5514: "the private key does not belong to the certificate",
		5517: "the certificate does not verify with its intermediate certificate",
	},
	certificateCRTAPI: {
		5501: "the default certificate cannot be deleted",
	},
	reverseProxyAPI: {
		4151: "DSM could not read the entry",
		4154: "an entry with this description already exists",
	},
}

// APIError is a refusal by DSM. A code's meaning depends on the API.
type APIError struct {
	API, Method string
	Code        int
}

func (e *APIError) Error() string {
	meaning, ok := commonMeaning[e.Code]
	if !ok {
		meaning, ok = apiMeaning[e.API][e.Code]
	}
	if !ok {
		meaning = "unexpected DSM error"
		if slices.Contains(commonBusy, e.Code) {
			meaning = "the system is busy or the network is unstable"
		}
	}
	return fmt.Sprintf("%s %s: %s (code %d)", e.API, e.Method, meaning, e.Code)
}

func (e *APIError) sessionExpired() bool {
	return e.Code == codeSessionTimeout || e.Code == codeSessionDuplicated || e.Code == codeSessionInvalid
}

var signInMeaning = map[int]string{
	400: "no such account, or the password is wrong",
	401: "the account is disabled",
	402: "the account may not sign in",
	403: "the account uses two-factor sign-in, which is not supported: use a separate administrator account without it",
	404: "DSM refused the two-factor code",
	406: "DSM enforces two-factor sign-in for this account, which is not supported: exempt the provider's account",
	407: "DSM blocks this machine's address: see Auto Block in DSM's security settings",
	408: "the password has expired",
	409: "the password has expired",
	410: "the password must be changed",
}

// SignInError is a refused sign-in. It is never retried.
type SignInError struct{ Code int }

func (e *SignInError) Error() string {
	meaning, ok := signInMeaning[e.Code]
	if !ok {
		meaning = "unexpected DSM error"
	}
	return fmt.Sprintf("DSM refused the sign-in: %s (code %d)", meaning, e.Code)
}
