package client_test

import (
	"strings"
	"testing"

	"github.com/denyka/terraform-provider-dsm/internal/client"
)

func TestNewValidatesConfig(t *testing.T) {
	valid := client.Config{Host: "https://nas.example.com", Username: "u", Password: "p"}
	tests := map[string]struct {
		change func(*client.Config)
		want   string // part of the error; empty: accepted
	}{
		"valid":            {func(*client.Config) {}, ""},
		"port":             {func(c *client.Config) { c.Host = "https://nas.example.com:5001" }, ""},
		"trailing slash":   {func(c *client.Config) { c.Host = "https://nas.example.com/" }, ""},
		"no host name":     {func(c *client.Config) { c.Host = "https://:5001" }, "https://"},
		"no scheme":        {func(c *client.Config) { c.Host = "nas.example.com" }, "https://"},
		"path":             {func(c *client.Config) { c.Host = "https://nas.example.com/dsm" }, "path"},
		"user in the url":  {func(c *client.Config) { c.Host = "https://u:hunter2@nas.example.com" }, "user"},
		"http refused":     {func(c *client.Config) { c.Host = "http://nas.example.com" }, "allow_http"},
		"http allowed":     {func(c *client.Config) { c.Host = "http://nas.example.com"; c.AllowHTTP = true }, ""},
		"no username":      {func(c *client.Config) { c.Username = "" }, "username"},
		"no password":      {func(c *client.Config) { c.Password = "" }, "password"},
		"bad certificate":  {func(c *client.Config) { c.CACertificate = "nonsense" }, "ca_certificate"},
		"insecure and ca":  {func(c *client.Config) { c.Insecure = true; c.CACertificate = "x" }, "insecure"},
		"negative timeout": {func(c *client.Config) { c.Timeout = -1 }, "timeout"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			cfg := valid
			tt.change(&cfg)
			_, err := client.New(cfg)
			switch {
			case tt.want == "" && err != nil:
				t.Fatalf("refused: %v", err)
			case tt.want != "" && err == nil:
				t.Fatal("accepted")
			case tt.want != "" && !strings.Contains(err.Error(), tt.want):
				t.Fatalf("error %q does not name %q", err, tt.want)
			case err != nil && strings.Contains(err.Error(), "hunter2"):
				t.Fatalf("error prints the password: %v", err)
			}
		})
	}
}

func TestIsAt(t *testing.T) {
	for host, want := range map[string]int64{"https://nas.example.com": 443, "http://NAS.example.com": 80, "https://nas.example.com:5001": 5001} {
		c, err := client.New(client.Config{Host: host, Username: "a", Password: "b", AllowHTTP: true})
		if err != nil {
			t.Fatal(err)
		}
		for _, port := range []int64{80, 443, 5001} {
			if got := c.IsAt(client.Endpoint{Host: "nas.example.com", Port: port}); got != (port == want) {
				t.Errorf("%s, port %d: %v", host, port, got)
			}
		}
		if c.IsAt(client.Endpoint{Host: "b.example.com", Port: want}) {
			t.Errorf("%s: another name", host)
		}
	}
}
