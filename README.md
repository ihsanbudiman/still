# Still

Still is a self-hosted project tracker. The Go application serves a SvelteKit frontend and a same-origin JSON API. PostgreSQL stores the durable records. Valkey is an optional cache and RustFS provides private object storage.

See the [implementation tracker](IMPLEMENTATION_PLAN.md) for current scope, the [quality record](docs/quality/README.md) for checks performed, and the [interactive prototype](mockups/list-view.html) for the design reference. The prototype contains fictional data.

## Run locally

Install Docker with Compose, Make and OpenSSL. From the repository root run

```sh
make up
```

Open [Still on localhost](http://127.0.0.1:8787). Use the same origin for browser and API calls. The app binds to loopback. PostgreSQL, Valkey and RustFS are internal services. The first build needs access to the image and package registries.

`make logs` follows service logs. `make down` stops the project and preserves its data volumes. Run `make up` again after a code change. Keep local credentials private and preserve them alongside local volumes. Replacing the credentials file does not rotate credentials inside existing databases.

The local HTTP setup is for development. Deployments handling real users need TLS, independently managed credentials, protected backups and a verified restore procedure. No external integrations or cloud accounts are required.

## Develop and verify

The test runners require Compose 2.24.4 or later for configuration overrides, plus curl. The web toolchain uses Node.js 22.12 or later within Node 22 and npm. The API requires Go 1.26. For browser checks, install the Chromium build matching the npm lockfile.

```sh
npm --prefix web ci --no-audit --no-fund
make browsers
make generate
make check
make test
make up
make e2e
```

By default `make browsers` installs Chromium headless shell into the ignored project-local `.browsers/` directory. Set `PLAYWRIGHT_BROWSERS_PATH` to use a shared browser cache. Use `STILL_BROWSER=webkit make e2e` or `STILL_BROWSER=firefox make e2e` when the matching Playwright runtime is installed.

Run [the CI script](ci/check.sh) on a clean checkout with those toolchains and a Docker daemon.

```sh
sh ci/check.sh
```

The script runs in a new Compose project and uses loopback port 18787 by default. Set `STILL_TEST_PORT` to select another port. It compares regenerated files against the checkout, checks formatting and types, runs tests including Go race detection, builds the stack and exercises the served app in Chromium. The Playwright HTML report contains the reference and application screenshots. Reports and traces are local artifacts and may contain test data.

For a faster iteration, `sh ci/test-go.sh` creates a disposable PostgreSQL instance for the Go suite. `sh ci/verify-stack.sh` checks migration replay, anonymous bucket denial, Valkey failure, database loss, recovery and browser behavior. Both commands tear down only the temporary resources they created. The normal development services stay online.

## Repository map

| Path | Purpose |
|---|---|
| [web](web/) | SvelteKit, TypeScript, shadcn-svelte, Tailwind, browser tests |
| [api](api/) | OpenAPI specification and generation entry point |
| [server](server/) | Go application, PostgreSQL migrations and backend tests |
| [compose.yaml](compose.yaml) | Local containers, health checks, network and persistent volumes |
| [docs/quality](docs/quality/) | Evidence, retests and outstanding limitations for each milestone |
