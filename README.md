# Launchpad

Launchpad is a self-hosted issue tracker. It has a Go API, a Postgres
database, a web app and an MCP server for AI agents. It can import a Linear
workspace or a CSV or Jira export file, and connect to GitHub, GitLab and Bitbucket. One install is one
organisation.

> **Status: early. Not ready for production use by other people.**
> Launchpad was built for one team's own use. It is open now so that you can
> read it and try it. Expect rough edges, missing features, and changes that
> break things without notice. The API, the database schema and the
> configuration can change. There is no upgrade guarantee and no support.
> Read [`SECURITY.md`](SECURITY.md) before you put real data in it.

![Board of the Demo team with issue cards in Triage, Backlog, Todo and In Progress columns](docs/screenshots/board.png)

More screenshots and the feature list: [`docs/features.md`](docs/features.md).

## Install

What you need for each route is in "What you need" in
[`docs/self-hosting.md`](docs/self-hosting.md). The compose-file route needs
Docker with Compose v2.24 or newer, and `curl`. The `deploy.sh` route needs
Compose v2.20 or newer, `git`, `curl` and `python3`. On a server you also need
two DNS names and a reverse proxy that ends TLS.

- **Compose file only** (pulls released images, no checkout):
  `docker-compose.yml` in this folder. Steps:
  [`docs/self-hosting.md`](docs/self-hosting.md#run-it-from-a-compose-file-only).
- **Production stack** (`deploy/deploy.sh`, builds from a checkout):
  `git clone https://github.com/Launchingpad/launchpad.git`, then
  `cd launchpad && deploy/deploy.sh`. Steps: [`docs/quickstart.md`](docs/quickstart.md),
  [`docs/self-hosting.md`](docs/self-hosting.md) and the runbook
  [`docs/deploy.md`](docs/deploy.md). The stack speaks plain HTTP on
  `127.0.0.1` by default (ports 4001 and 4002), behind your TLS proxy. `deploy/.env`
  holds the generated secrets: back it up, never commit it, never change the
  encryption keys ([`docs/configuration.md`](docs/configuration.md#change-a-value)).
- **CapRover** (one-click template): [`docs/caprover.md`](docs/caprover.md).
- **Try it on one computer** (dev stack, plain HTTP on `127.0.0.1`, public
  passwords, never expose it): [`docs/development.md`](docs/development.md).

## First run

While the database has no user, the server logs one setup link. It works
once, for 24 hours. Open it, make the first user, the organisation and the
first team, and save the first admin token. Then turn on email login under
**Settings**, then **Platform**. See [`docs/quickstart.md`](docs/quickstart.md)
and "First-run setup" in [`docs/deploy.md`](docs/deploy.md).

## Agents

Agents work through the MCP server `launchpad-mcp`. For Claude Code:

```bash
claude plugin marketplace add Launchingpad/launchpad
claude plugin install launchpad@launchpad-mcp
```

Then run `/plugin configure launchpad@launchpad-mcp` and give your URL, the
organisation slug and an agent token. Other clients, the reviewer profile and
the tool list: [`docs/mcp.md`](docs/mcp.md), which also shows how to make the
agent and its token. After a server update, update the MCP binary on each
agent machine too (install again, see [`docs/mcp.md`](docs/mcp.md)).

## Documentation

The `docs/` folder is the manual ([`docs/README.md`](docs/README.md) is the index).

- [`docs/quickstart.md`](docs/quickstart.md): install, setup, first issue.
- [`docs/self-hosting.md`](docs/self-hosting.md): the short server guide.
- [`docs/deploy.md`](docs/deploy.md): the full production runbook (mail,
  updates, rollback, backup and restore).
- [`docs/configuration.md`](docs/configuration.md): every environment variable
  and how to change a value.
- [`docs/mcp.md`](docs/mcp.md): the MCP server and its tools.
- [`docs/importer.md`](docs/importer.md): the Linear import.
- [`docs/import-file.md`](docs/import-file.md): the CSV and Jira file import.
- [`docs/architecture.md`](docs/architecture.md): how it is built.
- [`server/api/openapi.yaml`](server/api/openapi.yaml): the REST API.

## Contributing, security, licence

Read [`CONTRIBUTING.md`](CONTRIBUTING.md) and follow the
[`CODE_OF_CONDUCT.md`](CODE_OF_CONDUCT.md). Report a security problem as
[`SECURITY.md`](SECURITY.md) says. [`AGENTS.md`](AGENTS.md) has the rules for
AI coding agents. Apache License 2.0: see [`LICENSE`](LICENSE).
