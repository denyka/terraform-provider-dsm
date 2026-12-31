# terraform-provider-dsm

A Terraform provider for Synology DiskStation Manager (DSM) 7: certificates, reverse proxy, accounts, shared folders, packages, Container Manager projects and the firewall. It is for anyone who runs a Synology NAS as code.

**Status: in development. Nothing is released yet, and no resource has been tried on a real DSM.** The planned provider is described in the [SPEC](docs/SPEC.md).

DSM's API for these settings is undocumented. This provider is therefore designed to read back every write, and to refuse to delete a shared folder, a user or a container project unless the configuration allows it.

This project is not affiliated with Synology Inc.

## Use

Once released, the provider will be on the Terraform Registry as `denyka/dsm`. Its [documentation](docs/index.md) covers the configuration and each resource, with examples.

## Develop

Go is the only requirement besides [pre-commit](https://pre-commit.com). `make help` lists every target; `make lint` and `make test` are the gate and run on every push. No test connects to a NAS unless `TF_ACC` is set; read [SPEC 6.1](docs/SPEC.md) before setting it. Contributions follow [CONTRIBUTING](CONTRIBUTING.md).

What is known of DSM's API, and how well, is in [docs/dsm_api.md](docs/dsm_api.md). Recordings from other DSM versions are welcome once names, addresses and serial numbers are removed.

## Credits

The authors of [batonogov/terraform-provider-synology-dsm](https://github.com/batonogov/terraform-provider-synology-dsm) documented much of what is known about DSM's API. This provider copies none of its code and learned a great deal from its notes.

## Security

See [SECURITY](SECURITY.md).
