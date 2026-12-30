package recording_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/denyka/terraform-provider-dsm/internal/client"
	"github.com/denyka/terraform-provider-dsm/internal/fakedsm"
	"github.com/denyka/terraform-provider-dsm/internal/recording"
)

const answer = `{"entries":[{"UUID":"b1946ac9-0000-0000-0000-000000000000","_key":"b1946ac9-0000-0000-0000-000000000000",
"description":"private photos","frontend":{"fqdn":"photos.private.example","port":443,"protocol":1,"https":{"hsts":false},"acl":null},
"backend":{"fqdn":"192.0.2.17","port":23422,"protocol":0},"serial":2150987654321,"mail":"someone@private.example",
"customize_headers":[{"name":"Upgrade","value":"$http_upgrade"},{"name":"X-Private","value":"secret-header"}],
"valid_from":"May  6 10:11:12 2023 GMT","valid_till":"Jun 16 10:11:12 2027 GMT",
"pem":"-----BEGIN CERTIFICATE-----\nMIIprivate\n-----END CERTIFICATE-----","never_seen":["surprise"],"ratio":7654321.5,
"by-id-b1946ac9":{"port":23422}}],"empty":""}`

func scrub(t *testing.T, raw string) string {
	t.Helper()
	clean, err := recording.Scrub([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return string(clean)
}

func TestScrubShowsNoValue(t *testing.T) {
	clean := scrub(t, answer)
	for _, private := range []string{"b1946ac9", "private", "192.0.2.17", "23422", "2150987654321", "someone", "X-Private",
		"secret-header", "MII", "surprise", "7654321", "2023", "2027", "10:11:12"} {
		if strings.Contains(clean, private) {
			t.Errorf("%q is still in the cleaned answer", private)
		}
	}
	for _, kept := range []string{`"UUID"`, `"_key"`, `"never_seen"`, `"hsts": false`, `"acl": null`, `"protocol": 1`, `"port": 443`,
		`"Upgrade"`, `"$http_upgrade"`, `"empty": ""`, `"May  6 00:00:00 2024 GMT"`} {
		if !strings.Contains(clean, kept) {
			t.Errorf("%s is lost", kept)
		}
	}
}

func TestScrubIsConsistent(t *testing.T) {
	var got struct {
		Entries []struct {
			UUID    string
			Key     string `json:"_key"`
			Backend struct{ Port int }
		}
	}
	if err := json.Unmarshal([]byte(scrub(t, answer)), &got); err != nil {
		t.Fatal(err)
	}
	e := got.Entries[0]
	if e.UUID == "" || e.UUID != e.Key {
		t.Errorf("one value became %q and %q", e.UUID, e.Key)
	}
	if e.Backend.Port <= 1024 || e.Backend.Port > 65535 {
		t.Errorf("a port became %d", e.Backend.Port)
	}
}

func TestScrubRefusesWhatIsNotJSON(t *testing.T) {
	_, err := recording.Scrub([]byte(`{"a":"hidden-value`))
	if err == nil || strings.Contains(err.Error(), "hidden-value") {
		t.Errorf("got %v", err)
	}
}

func TestOnlyReadsAreRecorded(t *testing.T) {
	if len(recording.Reads) == 0 {
		t.Fatal("nothing is recorded")
	}
	for _, r := range recording.Reads {
		if !slices.Contains([]string{"list", "get"}, r.Method) || r.Write != "" || r.API == "" || len(r.Params) != 0 {
			t.Errorf("%s %s may not be recorded", r.API, r.Method)
		}
	}
}

func TestRecordWritesRawAndCleanFiles(t *testing.T) {
	s := fakedsm.New(t)
	for _, r := range recording.Reads[1:] {
		s.Handle(r.API, r.Method, http.MethodPost, func(url.Values) (any, int) { return json.RawMessage(answer), 0 })
	}
	c, err := client.New(client.Config{Host: s.URL, Username: fakedsm.Username, Password: fakedsm.Password, CACertificate: s.CACertificate})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "recordings")
	files, err := recording.Record(t.Context(), c, dir)
	if err == nil || !strings.Contains(err.Error(), recording.Reads[0].API) {
		t.Errorf("the read DSM refused is not named: %v", err)
	}
	if len(files) != len(recording.Reads)-1 {
		t.Fatalf("a refused read stops the others: %v", files)
	}
	for sub, private := range map[string]bool{"raw": true, "clean": false} {
		path := filepath.Join(dir, sub, filepath.Base(files[0]))
		content, err := os.ReadFile(path) //nolint:gosec // G304: the test's own directory
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(content), "private photos") != private {
			t.Errorf("%s holds the wrong answer", sub)
		}
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v, %v", sub, info.Mode(), err)
		}
	}
}
