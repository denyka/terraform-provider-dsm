package client

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Bundle is a certificate with its chain and, for an import, its key.
type Bundle struct {
	Leaf  *x509.Certificate
	chain []*x509.Certificate
	key   []byte // PEM; never in an error or a log
}

const certificateBlock = "CERTIFICATE"

// ParseBundle reads PEM in any order. The leaf is the certificate that issued no other one.
func ParseBundle(certificate, intermediate string) (*Bundle, error) {
	own, err := parseCertificates("certificate", certificate)
	if err != nil {
		return nil, err
	}
	if len(own) == 0 {
		return nil, errors.New("certificate holds no PEM certificate")
	}
	more, err := parseCertificates("intermediate", intermediate)
	if err != nil {
		return nil, err
	}
	if intermediate != "" && len(more) == 0 {
		return nil, errors.New("intermediate holds no PEM certificate")
	}
	var leaves []*x509.Certificate
	for i, c := range own {
		issued := slices.IndexFunc(own, func(o *x509.Certificate) bool { return bytes.Equal(o.RawIssuer, c.RawSubject) })
		if issued < 0 || issued == i && !slices.ContainsFunc(own[i+1:], func(o *x509.Certificate) bool { return bytes.Equal(o.RawIssuer, c.RawSubject) }) {
			leaves = append(leaves, c)
		}
	}
	if len(leaves) != 1 {
		return nil, fmt.Errorf("certificate holds %d certificates that issued no other one: it needs exactly one, with its chain", len(leaves))
	}
	return &Bundle{Leaf: leaves[0], chain: chainOf(leaves[0], append(own, more...))}, nil
}

// chainOf puts the issuers in the order in which TLS sends them, upwards from the leaf, and what is no part of that
// after them. The order in which all came makes no difference.
func chainOf(leaf *x509.Certificate, all []*x509.Certificate) []*x509.Certificate {
	slices.SortFunc(all, func(x, y *x509.Certificate) int { return bytes.Compare(x.Raw, y.Raw) })
	rest := slices.DeleteFunc(slices.CompactFunc(all, (*x509.Certificate).Equal), leaf.Equal)
	var chain []*x509.Certificate
	for last := leaf; ; last = chain[len(chain)-1] {
		i := slices.IndexFunc(rest, func(c *x509.Certificate) bool { return bytes.Equal(c.RawSubject, last.RawIssuer) })
		if i < 0 {
			return append(chain, rest...)
		}
		chain, rest = append(chain, rest[i]), slices.Delete(rest, i, i+1)
	}
}

func parseCertificates(name, text string) ([]*x509.Certificate, error) {
	if strings.Contains(text, "PRIVATE KEY") { // the decoder passes over a damaged block
		return nil, fmt.Errorf("%s holds a private key, and it is stored in the state: only certificates belong there, "+
			"a private key never", name)
	}
	var all []*x509.Certificate
	blocks := 0
	for rest := []byte(text); ; blocks++ {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			if blocks != strings.Count(text, "-----BEGIN ") {
				return nil, fmt.Errorf("%s holds a PEM block that cannot be read", name)
			}
			return all, nil
		}
		if block.Type != certificateBlock {
			return nil, fmt.Errorf("%s holds a block of the type %q, and only certificates belong there", name, block.Type)
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if !slices.ContainsFunc(all, c.Equal) {
			all = append(all, c)
		}
	}
}

// SetKey checks that the key belongs to the leaf. Its errors never quote the key.
func (b *Bundle) SetKey(key string) error {
	block, _ := pem.Decode([]byte(key))
	switch {
	case block == nil:
		return errors.New("the private key is not PEM")
	case block.Type == "ENCRYPTED PRIVATE KEY" || block.Headers["DEK-Info"] != "":
		return errors.New("the private key is encrypted: DSM needs it without a passphrase")
	}
	if _, err := tls.X509KeyPair(encodeCertificates(b.Leaf), []byte(key)); err != nil {
		return errors.New("the private key cannot be read, or it does not belong to the certificate")
	}
	b.key = []byte(key)
	return nil
}

// ChainLength is the number of certificates beside the leaf.
func (b *Bundle) ChainLength() int { return len(b.chain) }

// Same is true for the same certificates, whatever the layout of their PEM.
func (b *Bundle) Same(o *Bundle) bool {
	return b.Leaf.Equal(o.Leaf) && slices.EqualFunc(b.chain, o.chain, func(x, y *x509.Certificate) bool { return x.Equal(y) })
}

func encodeCertificates(all ...*x509.Certificate) []byte {
	var out bytes.Buffer
	for _, c := range all {
		_ = pem.Encode(&out, &pem.Block{Type: certificateBlock, Bytes: c.Raw}) // a buffer takes every write
	}
	return out.Bytes()
}

// Trusts is true where this client would still connect if DSM showed b at the client's address.
func (c *Client) Trusts(b *Bundle) bool {
	if c.cfg.Insecure || c.base.Scheme != "https" {
		return true
	}
	chain := x509.NewCertPool()
	for _, i := range b.chain {
		chain.AddCert(i)
	}
	_, err := b.Leaf.Verify(x509.VerifyOptions{DNSName: c.base.Hostname(), Roots: c.roots, Intermediates: chain})
	return err == nil
}
