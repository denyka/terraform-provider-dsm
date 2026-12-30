package client

import (
	"cmp"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	certificateAPI    = "SYNO.Core.Certificate"
	certificateCRTAPI = "SYNO.Core.Certificate.CRT"
	dsmDate           = "Jan _2 15:04:05 2006 MST"
)

// Certificate is a certificate DSM holds.
type Certificate struct {
	ID, Description string
	Default         bool
	Services        []string // what uses it
	servicesKnown   bool
	ExpiresAt       time.Time

	from            time.Time
	subject, issuer string
	names           []string
	err             error // DSM returned it in a form that is not known
}

// CertificateChange is what a certificate is to become. A nil Default is not managed; a nil Bundle keeps the
// certificate as it is.
type CertificateChange struct {
	ID, Description string
	Default         *bool
	Bundle          *Bundle
	Resend          bool // sends Bundle even where DSM holds its leaf: DSM does not show the chain
}

// CertificateInUseError refuses a deletion.
type CertificateInUseError struct {
	Default, Unreadable bool
	Services            []string
}

func (e *CertificateInUseError) Error() string {
	switch {
	case e.Default:
		return "it is DSM's default certificate"
	case e.Unreadable:
		return "DSM does not say which services use it"
	}
	return "these services use it: " + strings.Join(e.Services, ", ")
}

func (c Certificate) key() (id, description string) { return c.ID, c.Description }
func (c Certificate) unreadable() error             { return c.err }

// Holds is true where DSM's certificate is b's leaf.
func (c Certificate) Holds(b *Bundle) bool { return c.err == nil && len(c.differences(b)) == 0 }

// differences names what tells DSM's certificate from b's leaf. DSM returns no fingerprint, so the names and both
// dates decide.
func (c Certificate) differences(b *Bundle) []string {
	l := b.Leaf
	var d []string
	add := func(name string, same bool, got, want any) {
		if !same {
			d = append(d, fmt.Sprintf("the certificate's %s is %v instead of %v", name, got, want))
		}
	}
	add("common name", c.subject == l.Subject.CommonName, strconv.Quote(c.subject), strconv.Quote(l.Subject.CommonName))
	add("issuer", c.issuer == l.Issuer.CommonName, strconv.Quote(c.issuer), strconv.Quote(l.Issuer.CommonName))
	add("start", c.from.Equal(l.NotBefore), c.from.UTC(), l.NotBefore)
	add("end", c.ExpiresAt.Equal(l.NotAfter), c.ExpiresAt.UTC(), l.NotAfter)
	add("list of names", sameNames(c.names, l), c.names, l.DNSNames)
	return d
}

// sameNames passes over an address that DSM does not list and over a form of name it does not know: no recording
// shows how DSM lists either (docs/dsm_api.md).
func sameNames(got []string, l *x509.Certificate) bool {
	fold := func(all []string, name string) bool {
		return slices.ContainsFunc(all, func(n string) bool { return strings.EqualFold(n, name) })
	}
	for _, name := range l.DNSNames {
		if !fold(got, name) {
			return false
		}
	}
	for _, name := range got {
		if ip := net.ParseIP(name); ip != nil {
			if !slices.ContainsFunc(l.IPAddresses, ip.Equal) {
				return false
			}
		} else if hostName.MatchString(name) && !fold(l.DNSNames, name) && !strings.EqualFold(name, l.Subject.CommonName) {
			return false
		}
	}
	return true
}

var hostName = regexp.MustCompile(`^[\w.*-]+$`)

func (c *Client) certificates(ctx context.Context) ([]Certificate, error) {
	var answer struct{ Certificates *[]json.RawMessage }
	if err := c.Call(ctx, Request{API: certificateCRTAPI, Version: 1, Method: "list", Post: true}, &answer); err != nil {
		return nil, err
	}
	if answer.Certificates == nil {
		return nil, fmt.Errorf("%s list: DSM's answer has no certificates", certificateCRTAPI)
	}
	all := make([]Certificate, 0, len(*answer.Certificates))
	for _, raw := range *answer.Certificates {
		all = append(all, readCertificate(raw))
	}
	return all, nil
}

func readCertificate(raw json.RawMessage) Certificate {
	type names struct {
		CommonName string   `json:"common_name"`
		AltNames   []string `json:"sub_alt_name"`
	}
	var a struct {
		ID, Desc        string
		IsDefault       *bool  `json:"is_default"`
		ValidFrom       string `json:"valid_from"`
		ValidTill       string `json:"valid_till"`
		Subject, Issuer names
		Services        *[]struct {
			DisplayName string `json:"display_name"`
			Service     string
		}
	}
	formErr := json.Unmarshal(raw, &a) // fills in what it can read
	from, fromErr := readDate(a.ValidFrom)
	till, tillErr := readDate(a.ValidTill)
	c := Certificate{ID: a.ID, Description: a.Desc, ExpiresAt: till, from: from,
		subject: a.Subject.CommonName, issuer: a.Issuer.CommonName, names: a.Subject.AltNames, servicesKnown: a.Services != nil}
	if err := errors.Join(formErr, fromErr, tillErr); err != nil || a.ID == "" || a.IsDefault == nil {
		c.err = errors.Join(fmt.Errorf("%s list: the certificate %q with the id %q has another form than expected",
			certificateCRTAPI, a.Desc, a.ID), err)
		return c
	}
	c.Default = *a.IsDefault
	if a.Services != nil {
		for _, s := range *a.Services {
			c.Services = append(c.Services, cmp.Or(s.DisplayName, s.Service))
		}
	}
	return c
}

// readDate returns the zero time for no date: a broken certificate can still be replaced.
func readDate(text string) (time.Time, error) {
	if text == "" {
		return time.Time{}, nil
	}
	return time.Parse(dsmDate, text)
}

// Certificate returns the certificate with an id, or ErrNotFound.
func (c *Client) Certificate(ctx context.Context, id string) (Certificate, error) {
	all, err := c.certificates(ctx)
	if err != nil {
		return Certificate{}, err
	}
	return byID(all, id)
}

// FindCertificate returns the certificate with an id or, where there is none, the one with a description.
func (c *Client) FindCertificate(ctx context.Context, key string) (Certificate, error) {
	all, err := c.certificates(ctx)
	if err != nil {
		return Certificate{}, err
	}
	return find(all, key)
}

// CreateCertificate imports a certificate. Once DSM holds it, it is returned beside any error.
func (c *Client) CreateCertificate(ctx context.Context, ch CertificateChange) (made Certificate, err error) {
	err = c.Exclusive(ctx, webServer, func(ctx context.Context) error {
		before, err := c.certificates(ctx)
		if err != nil {
			return err
		}
		if i := slices.IndexFunc(before, func(o Certificate) bool { return o.Holds(ch.Bundle) }); i >= 0 {
			return fmt.Errorf("DSM already holds this certificate as %q: import it with the id %s", before[i].Description, before[i].ID)
		}
		// Not yet the default: DSM may show it at once, and where this client does not trust it, its id could
		// no longer be read.
		err = c.importCertificate(ctx, ch, false, func(ctx context.Context, sent error) error {
			after, err := c.certificates(ctx)
			if err != nil {
				return fmt.Errorf("the certificate may be on the NAS now; its id could not be read: %w", err)
			}
			wanted := func(o Certificate) bool { return o.Holds(ch.Bundle) || o.Description == ch.Description }
			var ok bool
			if made, ok = added(before, after, wanted, sent); !ok {
				return errors.New("DSM did not store the certificate, or it cannot be told from others that are new")
			}
			if made.err != nil {
				return made.err
			}
			return stored(made.differences(ch.Bundle))
		})
		if err != nil {
			return err
		}
		ch.ID = made.ID
		made, err = c.settleCertificate(ctx, ch, made)
		return err
	})
	return made, err
}

// UpdateCertificate changes the certificate with ch's id in place, so that the services bound to it keep it. It
// returns what DSM holds, beside any error.
func (c *Client) UpdateCertificate(ctx context.Context, ch CertificateChange) (now Certificate, err error) {
	err = c.Exclusive(ctx, webServer, func(ctx context.Context) error {
		if now, err = c.Certificate(ctx, ch.ID); err != nil {
			return err
		}
		if now.Default && ch.Default != nil && !*ch.Default {
			return errors.New("DSM always has a default certificate: make another one the default instead")
		}
		if ch.Bundle != nil && (ch.Resend || !now.Holds(ch.Bundle)) {
			held := now.Holds(ch.Bundle)
			err := c.importCertificate(ctx, ch, now.Default, func(ctx context.Context, sent error) error {
				after, err := c.Certificate(ctx, ch.ID)
				if err != nil {
					return err
				}
				now = after
				if held && sent != nil {
					return errors.New("DSM does not show whether the intermediate certificates arrived")
				}
				return stored(now.differences(ch.Bundle))
			})
			if err != nil {
				return err
			}
		}
		now, err = c.settleCertificate(ctx, ch, now)
		return err
	})
	return now, err
}

// settleCertificate makes the description and the default those of ch.
func (c *Client) settleCertificate(ctx context.Context, ch CertificateChange, now Certificate) (Certificate, error) {
	makeDefault := ch.Default != nil && *ch.Default
	missing := func() (d []string) {
		if now.Description != ch.Description {
			d = append(d, fmt.Sprintf("description is %q instead of %q", now.Description, ch.Description))
		}
		if makeDefault && !now.Default {
			d = append(d, "it is not the default certificate")
		}
		return d
	}
	if len(missing()) == 0 {
		return now, nil
	}
	id, idErr := json.Marshal(ch.ID)
	description, err := json.Marshal(ch.Description)
	if err := errors.Join(idErr, err); err != nil {
		return now, err
	}
	err = c.change(ctx, Request{API: certificateCRTAPI, Method: "set", Params: url.Values{
		"id": {string(id)}, "desc": {string(description)}, "as_default": {strconv.FormatBool(makeDefault || now.Default)}}},
		func(ctx context.Context, _ error) error {
			after, err := c.Certificate(ctx, ch.ID)
			if err != nil {
				return fmt.Errorf("the change could not be read back: %w", err)
			}
			now = after
			return stored(missing())
		})
	return now, err
}

func (c *Client) importCertificate(ctx context.Context, ch CertificateChange, asDefault bool, settle func(context.Context, error) error) error {
	if len(ch.Bundle.key) == 0 {
		return errors.New("a bug in the provider: an import without a key")
	}
	files := []File{{"key", "key.pem", ch.Bundle.key}, {"cert", "cert.pem", encodeCertificates(ch.Bundle.Leaf)}}
	if len(ch.Bundle.chain) != 0 {
		files = append(files, File{"inter_cert", "inter_cert.pem", encodeCertificates(ch.Bundle.chain...)})
	}
	return c.change(ctx, Request{API: certificateAPI, Method: "import", Files: append(files, File{"id", "", []byte(ch.ID)},
		File{"desc", "", []byte(ch.Description)}, File{"as_default", "", []byte(strconv.FormatBool(asDefault))})}, settle)
}

// CertificateDeletable returns a CertificateInUseError where DeleteCertificate would refuse. An absent certificate
// is no error.
func (c *Client) CertificateDeletable(ctx context.Context, id string) error {
	now, err := c.Certificate(ctx, id)
	switch {
	case err != nil:
		return ignoreNotFound(err)
	case now.Default:
		return &CertificateInUseError{Default: true}
	case !now.servicesKnown:
		return &CertificateInUseError{Unreadable: true}
	case len(now.Services) != 0:
		return &CertificateInUseError{Services: now.Services}
	}
	return nil
}

// DeleteCertificate removes a certificate that nothing uses. An absent one is no error.
func (c *Client) DeleteCertificate(ctx context.Context, id string) error {
	return c.Exclusive(ctx, webServer, func(ctx context.Context) error {
		if err := c.CertificateDeletable(ctx, id); err != nil {
			return err
		}
		if _, err := c.Certificate(ctx, id); err != nil {
			return ignoreNotFound(err)
		}
		ids, err := json.Marshal([]string{id})
		if err != nil {
			return err
		}
		return c.change(ctx, Request{API: certificateCRTAPI, Method: "delete", Params: url.Values{"ids": {string(ids)}}},
			func(ctx context.Context, _ error) error {
				_, err := c.Certificate(ctx, id)
				if err == nil {
					err = errors.New("DSM still holds the certificate after the deletion")
				}
				return ignoreNotFound(err)
			})
	})
}
