# metrix

A minimalist telemetry engine and status dashboard.

## Overview

`metrix` aggregates database queries, API responses and webhook payloads into custom dashboard layouts. It is built with Go and HTMX and ships as a single binary with embedded web assets.

## Features

* **Pure Go**: no CGO; uses `modernc.org/sqlite` for configuration storage.
* **Single binary**: templates and static assets are embedded via `go:embed`.
* **HTMX UI**: tiles refresh on their own interval without a JavaScript framework.
* **96-column grid**: drag-and-resize layout, saved to the database.
* **Live editing**: manage dashboards, nodes and datasources in the browser without restarts.
* **Container-ready**: multi-stage `Dockerfile` on a distroless runtime image.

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
* Start with `-write` (or `METRIX_WRITE=true`) to enable write mode for everyone.

## Usage

### Local

```bash
cp .env.example .env
make build
./bin/metrix
```

### Docker Compose

```bash
docker compose up -d      # binds to host port 10000
docker compose logs -f
docker compose down
```

### Requirements

* Go 1.26+
* Make
* Docker / Docker Compose (optional)

### Configuration

Set in `.env`, the environment, or via flags.

| Variable | Flag | Default | Description |
|----------|------|---------|-------------|
| `ADDR` | `-addr` | `:8080` | Listen address. `PORT` is used if `ADDR` is unset. |
| `METRIX_DATA_DIR` | | `.` | Directory for the SQLite database. |
| `DB_PATH` | `-db` | `metrix.db` | Database file, relative to `METRIX_DATA_DIR`. |
| `METRIX_WRITE` | `-write` | `false` | Enable write mode for all clients. |
| `METRIX_LOG_LEVEL` | | `info` | `debug`, `info`, `warn` or `error`. `debug` logs every request. |
| `METRIX_DSN` | `-dsn` | | Legacy MySQL DSN, imported once as datasource `default`. |

### Maintenance

```bash
make clean
```

## Contributing

Fork the repository and open a pull request.

## Author

Chad Humphries |
[Website](https://grunclepug.com/) |
[GitHub Profile](https://github.com/GrunclePug)

## Other Projects

[More projects on GitHub](https://github.com/GrunclePug?tab=repositories)
