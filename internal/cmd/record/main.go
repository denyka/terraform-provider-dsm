// Command record saves DSM's answers to the reads of package recording. It changes nothing on the NAS. Only the
// owner runs it (docs/SPEC.md, section 6.2), with the environment variables the provider reads.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"

	"github.com/denyka/terraform-provider-dsm/internal/client"
	"github.com/denyka/terraform-provider-dsm/internal/provider"
	"github.com/denyka/terraform-provider-dsm/internal/recording"
)

const dir = ".dev/recordings" // ignored by git

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() (err error) {
	cfg, err := provider.FromEnvironment(os.Getenv)
	if err != nil {
		return err
	}
	c, err := client.New(cfg)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	defer func() {
		end, cancel := c.Operation(context.WithoutCancel(ctx))
		defer cancel()
		err = errors.Join(err, c.Close(end))
	}()
	files, err := recording.Record(ctx, c, dir)
	for _, f := range files {
		fmt.Println("check before it is shared:", f)
	}
	return err
}
