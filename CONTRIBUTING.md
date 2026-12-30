<!-- hq:begin _setup_docs/CONTRIBUTING.md -->
# Contributing

1. Open an issue before a large change so the approach is agreed first.
2. Branch from the default branch; keep one change per pull request.
3. Run `make install_hooks` once; every commit then passes the hooks, and
   `make lint` and `make test` are green before you push.
4. Sign your commits.
5. Update `CHANGELOG.md` under `[Unreleased]` with the user-visible change.
<!-- hq:end -->

After a change of a schema, an example or a page template, run `make docs`: it writes `docs/index.md` and
`docs/resources/`, which are never edited by hand. It deletes every other page in the Registry's folders, such as `docs/guides/`: a guide
belongs in `templates/guides/`. A new resource needs an example in `examples/resources/`; the tests
apply and import it.
