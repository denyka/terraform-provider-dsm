// Command terraform-provider-dsm serves the Terraform provider for Synology DSM.
package main

import (
	"context"
	"flag"
	"log"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/denyka/terraform-provider-dsm/internal/provider"
)

// version is set by the release build.
var version = "dev"

func main() {
	debug := flag.Bool("debug", false, "serve the provider for a debugger")
	flag.Parse()

	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: provider.Address,
		Debug:   *debug,
	})

	// Terraform kills the process two seconds after it asks it to stop.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	if err := provider.Shutdown(ctx); err != nil {
		log.Printf("sign-out: %v", err)
	}
	cancel()
	if err != nil {
		log.Fatal(err)
	}
}
