// Package recording saves DSM's answers for the tests, cleaned of every private value.
package recording

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/denyka/terraform-provider-dsm/internal/client"
)

// Reads are the only calls a recording makes (docs/dsm_api.md).
var Reads = []client.Request{
	{API: "SYNO.Core.Certificate.CRT", Version: 1, Method: "list", Post: true},
	{API: "SYNO.Core.AppPortal.ReverseProxy", Version: 1, Method: "list", Post: true},
}

// Record makes every read and writes its answer to dir/raw and, cleaned, to dir/clean. It returns the cleaned
// files. A read that fails does not stop the others.
func Record(ctx context.Context, c *client.Client, dir string) ([]string, error) {
	raw, clean := filepath.Join(dir, "raw"), filepath.Join(dir, "clean")
	for _, d := range []string{raw, clean} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	var files []string
	var errs []error
	for _, r := range Reads {
		var answer json.RawMessage
		if err := c.Call(ctx, r, &answer); err != nil {
			errs = append(errs, err)
			continue
		}
		name := r.API + "." + r.Method + ".json"
		scrubbed, err := Scrub(answer)
		if err == nil {
			err = os.WriteFile(filepath.Join(raw, name), answer, 0o600)
		}
		if err == nil {
			err = os.WriteFile(filepath.Join(clean, name), scrubbed, 0o600)
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		files = append(files, filepath.Join(clean, name))
	}
	return files, errors.Join(errs...)
}
