package client_test

import (
	"crypto/x509"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/denyka/terraform-provider-dsm/internal/client"
	"github.com/denyka/terraform-provider-dsm/internal/fakedsm"
)

const recordedDefault = "id-14" // of the recording

type certificates struct {
	s     *fakedsm.Server
	c     *client.Client
	l     *logs
	store *fakedsm.Certificates
	ca    *fakedsm.Authority
}

func certificateSetup(t *testing.T) certificates {
	t.Helper()
	s, c, l := setup(t, func(cfg *client.Config) { cfg.RestartPause = 60 * time.Millisecond })
	c.SetBackoff(5 * time.Millisecond)
	store := s.Certificates(t)
	store.Restarts = 20 * time.Millisecond
	return certificates{s, c, l, store, fakedsm.NewAuthority(t, "test authority")}
}

func (f certificates) bundle(t *testing.T, name string, valid time.Duration) *client.Bundle {
	t.Helper()
	i := f.ca.Issue(t, name, time.Now().Add(valid))
	b, err := client.ParseBundle(i.Certificate, f.ca.Certificate)
	if err == nil {
		err = b.SetKey(i.Key)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (f certificates) create(t *testing.T, description string, asDefault *bool) (client.Certificate, error) {
	t.Helper()
	return f.c.CreateCertificate(t.Context(), client.CertificateChange{Description: description, Default: asDefault,
		Bundle: f.bundle(t, description, time.Hour)})
}

func TestBundle(t *testing.T) {
	t.Parallel()
	root := fakedsm.NewAuthority(t, "root")
	leaf, other := root.Issue(t, "nas.example.com", time.Now().Add(time.Hour)), root.Issue(t, "b.example.com", time.Now().Add(time.Hour))
	for name, text := range map[string]string{
		"leaf first":  leaf.Certificate + root.Certificate,
		"chain first": root.Certificate + leaf.Certificate,
		"twice":       leaf.Certificate + root.Certificate + leaf.Certificate,
	} {
		b, err := client.ParseBundle(text, root.Certificate)
		if err != nil || b.Leaf.Subject.CommonName != "nas.example.com" || b.ChainLength() != 1 {
			t.Errorf("%s: %+v, %v", name, b, err)
			continue
		}
		if err := b.SetKey(leaf.Key); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, tt := range map[string]struct{ certificate, key, want string }{
		"two leaves":    {leaf.Certificate + other.Certificate, leaf.Key, "2 certificates"},
		"no PEM":        {"nonsense", leaf.Key, "no PEM certificate"},
		"key inside":    {leaf.Certificate + leaf.Key, leaf.Key, "private key"},
		"other key":     {leaf.Certificate, other.Key, "does not belong"},
		"key is no PEM": {leaf.Certificate, "nonsense-key", "PEM"},
		"encrypted key": {leaf.Certificate, strings.ReplaceAll(leaf.Key, "PRIVATE KEY", "ENCRYPTED PRIVATE KEY"), "encrypted"},
	} {
		b, err := client.ParseBundle(tt.certificate, "")
		if err == nil {
			err = b.SetKey(tt.key)
		}
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v", name, err)
		} else if strings.Contains(err.Error(), "nonsense-key") || strings.Contains(err.Error(), strings.Split(leaf.Key, "\n")[1]) {
			t.Errorf("%s: the key is in the error", name)
		}
	}
}

func TestCertificateIsCreatedRenewedAndDeleted(t *testing.T) {
	t.Parallel()
	f := certificateSetup(t)
	made, err := f.create(t, "nas.example.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	if made.ID == "" || made.Default || f.store.Imports()[0].Get("inter_cert") != f.ca.Certificate {
		t.Errorf("got %+v", made)
	}

	f.store.Edit(func(e []map[string]any) []map[string]any {
		e[len(e)-1]["services"] = []any{map[string]any{"display_name": "photos", "service": "s"}}
		return e
	})
	renewed := f.bundle(t, "nas.example.com", 2*time.Hour)
	now, err := f.c.UpdateCertificate(t.Context(), client.CertificateChange{ID: made.ID, Description: "renamed", Bundle: renewed})
	if err != nil || now.ID != made.ID || !now.Holds(renewed) || !slices.Equal(now.Services, []string{"photos"}) {
		t.Errorf("got %+v, %v", now, err)
	}

	err = f.c.DeleteCertificate(t.Context(), made.ID)
	var used *client.CertificateInUseError
	if !errors.As(err, &used) || !slices.Equal(used.Services, []string{"photos"}) {
		t.Errorf("a used certificate: %v", err)
	}
	f.store.Edit(func(e []map[string]any) []map[string]any { delete(e[len(e)-1], "services"); return e })
	if err := f.c.DeleteCertificate(t.Context(), made.ID); !errors.As(err, &used) || !used.Unreadable {
		t.Errorf("an unreadable use: %v", err)
	}
	f.store.Edit(func(e []map[string]any) []map[string]any { e[len(e)-1]["services"] = []any{}; return e })
	for range 2 {
		if err := f.c.DeleteCertificate(t.Context(), made.ID); err != nil {
			t.Error(err)
		}
	}
	if f.store.Entry("renamed") != nil {
		t.Error("it is still there")
	}

	for _, i := range f.store.Imports() {
		key := strings.Split(i.Get("key"), "\n")[1]
		if strings.Contains(f.l.text.String(), key) {
			t.Error("the key is logged")
		}
	}
	noSecrets(t, f.s, f.l.text.String())
}

func TestDefaultCertificate(t *testing.T) {
	t.Parallel()
	f := certificateSetup(t)
	made, err := f.create(t, "nas.example.com", on(true))
	if err != nil || !made.Default {
		t.Fatalf("got %+v, %v", made, err)
	}
	var used *client.CertificateInUseError
	if err := f.c.DeleteCertificate(t.Context(), made.ID); !errors.As(err, &used) || !used.Default {
		t.Errorf("the default was deleted: %v", err)
	}
	renewed := f.bundle(t, "nas.example.com", 2*time.Hour) // the default stays the default
	if now, err := f.c.UpdateCertificate(t.Context(), client.CertificateChange{ID: made.ID, Description: "nas", Bundle: renewed}); err != nil || !now.Default {
		t.Errorf("got %+v, %v", now, err)
	}
	if _, err := f.c.UpdateCertificate(t.Context(), client.CertificateChange{ID: made.ID, Description: "nas", Default: on(false)}); err == nil {
		t.Error("DSM cannot be without a default")
	}
	imports := len(f.store.Imports())
	now, err := f.c.UpdateCertificate(t.Context(), client.CertificateChange{ID: recordedDefault, Description: "back", Default: on(true)})
	if err != nil || !now.Default || now.Description != "back" || len(f.store.Imports()) != imports {
		t.Errorf("without a new certificate no key is sent: %+v, %v", now, err)
	}
	writes := f.store.Writes()
	if _, err := f.c.UpdateCertificate(t.Context(), client.CertificateChange{ID: recordedDefault, Description: "back", Default: on(true)}); err != nil || f.store.Writes() != writes {
		t.Errorf("no difference, yet a write was sent: %v", err)
	}
}

func TestIgnoredDefaultIsAnError(t *testing.T) {
	t.Parallel()
	f := certificateSetup(t)
	f.store.IgnoreDefault = true
	made, err := f.create(t, "nas.example.com", on(true))
	if err == nil || !strings.Contains(err.Error(), "default") || made.ID == "" {
		t.Errorf("got %+v, %v", made, err)
	}
}

func TestLostAnswerToAnImport(t *testing.T) {
	t.Parallel()
	f := certificateSetup(t)
	f.s.DropAnswer("import")
	made, err := f.create(t, "nas.example.com", nil)
	if err != nil || made.ID == "" || len(f.store.Imports()) != 1 {
		t.Errorf("got %+v after %d imports, %v", made, len(f.store.Imports()), err)
	}
}

func TestSameCertificateIsNotImportedTwice(t *testing.T) {
	t.Parallel()
	f := certificateSetup(t)
	b := f.bundle(t, "nas.example.com", time.Hour)
	made, err := f.c.CreateCertificate(t.Context(), client.CertificateChange{Description: "a", Bundle: b})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.c.CreateCertificate(t.Context(), client.CertificateChange{Description: "b", Bundle: b})
	if err == nil || !strings.Contains(err.Error(), made.ID) || len(f.store.Imports()) != 1 {
		t.Errorf("got %v", err)
	}
}

// The next request after the change finds a certificate the provider does not trust.
func TestUntrustedNewDefaultKeepsTheID(t *testing.T) {
	t.Parallel()
	f := certificateSetup(t)
	f.store.ServesDefault = true
	b := f.bundle(t, "nas.example.com", time.Hour)
	if f.c.Trusts(b) {
		t.Error("an unknown authority is trusted")
	}
	made, err := f.create(t, "nas.example.com", on(true))
	if err == nil || !strings.Contains(err.Error(), "ca_certificate") || made.ID == "" {
		t.Errorf("got %+v, %v", made, err)
	}
}

func TestTrusts(t *testing.T) {
	t.Parallel()
	ca := fakedsm.NewAuthority(t, "known")
	_, c, _ := setup(t, func(cfg *client.Config) { cfg.CACertificate = ca.Certificate })
	for name, tt := range map[string]struct {
		change func(*x509.Certificate)
		want   bool
	}{
		"for this host":    {func(*x509.Certificate) {}, true}, // it holds 127.0.0.1, where the fake server is
		"for another host": {func(c *x509.Certificate) { c.IPAddresses = nil }, false},
	} {
		b, err := client.ParseBundle(ca.IssueWith(t, "nas.example.com", time.Now().Add(time.Hour), tt.change).Certificate, "")
		if err != nil || c.Trusts(b) != tt.want {
			t.Errorf("%s: %v", name, err)
		}
	}
	expired, err := client.ParseBundle(ca.Issue(t, "nas.example.com", time.Now().Add(-time.Minute)).Certificate, "")
	if err != nil || c.Trusts(expired) {
		t.Errorf("an expired certificate is trusted: %v", err)
	}
	_, insecure, _ := setup(t, func(cfg *client.Config) { cfg.CACertificate, cfg.Insecure = "", true })
	if !insecure.Trusts(expired) {
		t.Error("insecure trusts everything")
	}
}

func TestFindCertificate(t *testing.T) {
	t.Parallel()
	f := certificateSetup(t)
	for _, key := range []string{recordedDefault, "desc-13"} {
		if got, err := f.c.FindCertificate(t.Context(), key); err != nil || got.ID != recordedDefault || !got.Default || len(got.Services) != 4 ||
			got.ExpiresAt.Format(time.DateOnly) != "2034-05-06" {
			t.Errorf("%s: %+v, %v", key, got, err)
		}
	}
	if _, err := f.c.FindCertificate(t.Context(), "none"); !errors.Is(err, client.ErrNotFound) {
		t.Errorf("got %v", err)
	}
	f.store.Edit(func(e []map[string]any) []map[string]any { e[0]["desc"] = e[1]["desc"]; return e })
	if _, err := f.c.FindCertificate(t.Context(), "desc-13"); err == nil || !strings.Contains(err.Error(), "id-2") {
		t.Errorf("two certificates with one description: %v", err)
	}
	if _, err := f.c.UpdateCertificate(t.Context(), client.CertificateChange{ID: "none"}); !errors.Is(err, client.ErrNotFound) {
		t.Errorf("got %v", err)
	}
}
