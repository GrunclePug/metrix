# metrix

A minimalist telemetry engine and status dashboard.

## Overview

`metrix` aggregates database queries, API responses and webhook payloads into custom dashboard layouts. It is for small teams and homelabs that want a status board without a monitoring stack. It is built with Go and htmx and ships as a single static binary with embedded web assets.

## Features

* **Multiple datasources**: MySQL/MariaDB, InfluxDB v2, JSON APIs and push webhooks.
* **Live tiles**: each tile polls on its own interval and is morphed in place, so open tables keep their scroll position.
* **96-column grid**: drag-and-resize layout, saved to the database.
* **Live editing**: manage dashboards, nodes and datasources in the browser without restarts.
* **htmx 4 UI**: server-rendered fragments with a vendored, embedded htmx 4.0.2 and no JavaScript framework or Node.js tooling.
* **Pure Go**: no CGO; uses `modernc.org/sqlite` for configuration storage.
* **SQLite in WAL mode**: a single-connection write pool and a read-only reader pool, so dashboards keep reading while edits commit.
* **Single binary**: templates and static assets are embedded via `go:embed`.

## Installation

### Requirements

* Go 1.26.3+
* Make
* Docker / Docker Compose (optional)

### Build

```bash
git clone https://github.com/GrunclePug/metrix.git
cd metrix
make build
sudo make install   # optional, installs to /usr/local/bin
```

## Usage

```bash
cp .env.example .env
make build
./bin/metrix --write
```

Open `http://localhost:8080`.

### Configuration

Set in `.env`, the environment, or via flags.

| Variable | Flag | Default | Description |
|----------|------|---------|-------------|
| `ADDR` | `--addr` | `:8080` | Listen address. `PORT` is used if `ADDR` is unset. |
| `METRIX_DATA_DIR` | | `.` | Directory for the SQLite database. |
| `DB_PATH` | `--db` | `metrix.db` | Database file, relative to `METRIX_DATA_DIR`. |
| `METRIX_WRITE` | `--write` | `false` | Enable write mode for all clients. |
| `METRIX_LOG_LEVEL` | | `info` | `debug`, `info`, `warn` or `error`. `debug` logs every request. |
| `METRIX_DSN` | `--dsn` | | Legacy MySQL DSN, imported once as datasource `default`. |
| | `--version` | | Print the version and exit. |

### Docker

```bash
docker compose up -d      # binds to host port 10000
docker compose logs -f
docker compose down
```

## Datasources

| Type | DSN |
|------|-----|
| MySQL / MariaDB | `user:pass@tcp(host:3306)/database` |
| InfluxDB v2 (Flux) | `http://host:8086?org=my-org&bucket=telemetry&token=...` |
| JSON API | Base URL, e.g. `https://api.example.com`. Node queries are paths or full URLs. |
| Webhook | Optional token. Leave empty to accept unauthenticated pushes. |

### Webhooks

Push JSON to a webhook datasource by name:

```bash
curl -X POST -H 'X-Webhook-Token: <token>' -d '[{"status":"ok"}]' http://<host>:8080/api/webhook/<name>
```

The token may also be passed as `?token=`. Payloads are limited to 1 MB.

## Dashboards

* **Groups**: create, rename, delete and reorder groups; move dashboards between them.
* **Import / export**: export a dashboard (nodes, queries and rules) as JSON and import it on any instance. Conflicting slugs get a numeric suffix.
* **Cloning**: copy a dashboard under a new name.

## Nodes

* **Multiple queries**: each status or table node runs several queries concurrently, with optional custom labels.
* **Compact / Scale Content**: independent toggles for density and font scaling.
* **Label position**: above or left of the value.
* **Threshold rules**: `==`, `!=`, `>`, `<`, `>=`, `<=`, `contains`, `empty`. `danger` takes precedence over `warning`, then `success`.

## Admin / Write Mode

* Visit `/admin` to enable write mode. It is stored in a cookie for one year.
* Visit `/admin/exit` or click **Exit Admin** to return to read-only.
* Start with `--write` (or `METRIX_WRITE=true`) to enable write mode for everyone.

## Development

```bash
make run     # run locally as version dev
make test    # go test -v ./...
make fmt     # go fmt ./...
make lint    # go vet and staticcheck (pinned Go tool)
make vuln    # govulncheck (pinned Go tool)
make build   # static release binary in bin/
make clean   # remove bin/
```

staticcheck and govulncheck are pinned as Go tool dependencies in `go.mod`, so no global install is needed. htmx 4.0.2 is vendored at `internal/web/static/js/htmx.min.js` (sha256 `fd25ba3fe5e44768756f23862a6daa4f928192199a121e825e882e719bc8aabd`, the official release asset).

## Contributing

Fork the repository and open a pull request.

## License

MIT. See [LICENSE](LICENSE).

## Author

Chad Humphries | [Website](https://grunclepug.com/) | [GitHub](https://github.com/GrunclePug) | [More projects](https://github.com/GrunclePug?tab=repositories)
