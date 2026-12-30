package fakedsm_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/denyka/terraform-provider-dsm/internal/fakedsm"
)

func get(t *testing.T, s *fakedsm.Server, q url.Values) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, s.URL+"/webapi/entry.cgi?"+q.Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return send(t, s, req)
}

func post(t *testing.T, s *fakedsm.Server, body url.Values) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, s.URL+"/webapi/entry.cgi", strings.NewReader(body.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return send(t, s, req)
}

func send(t *testing.T, s *fakedsm.Server, req *http.Request) string {
	t.Helper()
	resp, err := s.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestServerRefusesAsDSMDoes(t *testing.T) {
	s := fakedsm.New(t)
	s.Handle("SYNO.Test", "list", http.MethodGet, func(url.Values) (any, int) { return "ok", 0 })

	login := url.Values{"api": {"SYNO.API.Auth"}, "version": {"7"}, "method": {"login"}, "format": {"sid"},
		"enable_syno_token": {"yes"}, "account": {fakedsm.Username}, "passwd": {"wrong"}}
	if got := post(t, s, login); !strings.Contains(got, `"code":400`) {
		t.Errorf("a wrong password answers %s", got)
	}
	login.Set("passwd", fakedsm.Password)
	if got := post(t, s, login); !strings.Contains(got, `"sid"`) {
		t.Fatalf("sign-in answers %s", got)
	}
	if got := get(t, s, login); strings.Contains(got, `"sid"`) {
		t.Error("a password in the URL is accepted")
	}
	if got := get(t, s, url.Values{"api": {"SYNO.Test"}, "method": {"list"}, "_sid": {"unknown"}}); !strings.Contains(got, `"code":119`) {
		t.Errorf("an unknown session answers %s", got)
	}

	var in struct {
		Data struct{ SID, SynoToken string }
	}
	if err := json.Unmarshal([]byte(post(t, s, login)), &in); err != nil {
		t.Fatal(err)
	}
	s.Handle("SYNO.Test", "set", http.MethodPost, func(url.Values) (any, int) { return nil, 0 })
	for name, tt := range map[string]struct{ api, method, token, want string }{
		"accepted":       {"SYNO.Test", "list", in.Data.SynoToken, `"data":"ok"`},
		"unknown API":    {"SYNO.None", "list", in.Data.SynoToken, `"code":102`},
		"unknown method": {"SYNO.Test", "none", in.Data.SynoToken, `"code":103`},
		"missing token":  {"SYNO.Test", "list", "", `"code":105`},
		"wrong verb":     {"SYNO.Test", "set", in.Data.SynoToken, `"code":105`},
	} {
		q := url.Values{"api": {tt.api}, "method": {tt.method}, "_sid": {in.Data.SID}, "SynoToken": {tt.token}}
		if got := get(t, s, q); !strings.Contains(got, tt.want) {
			t.Errorf("%s answers %s", name, got)
		}
	}
}
