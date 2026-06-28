# metrix

metrix - A minimalist, Unix-inspired telemetry engine and status dashboard.

## Overview

`metrix` is a lightweight, hypermedia-driven telemetry dashboard designed for developers to aggregate database queries, webhook payloads, and system statuses in a custom layout. Built with Go and HTMX, it compiles into a single binary with embedded web assets, making it exceptionally easy to host locally, via Docker Compose, or inside lightweight Kubernetes clusters (k3s).

## Features

* **Zero-CGO Pure Go**: Statically compiled using Go's standard library `http.ServeMux` and a CGO-free SQLite driver (`modernc.org/sqlite`) for absolute portability.
* **Hypermedia-Driven UI**: Powered by HTMX to perform dynamic node data refreshes, form interactions, and inline status updates without JavaScript framework overhead.
* **Self-Contained Executable**: Embeds all HTML templates and static scripts directly into the binary via `go:embed`, enabling a true single-file deployment.
* **Interactive Snap-to-Grid**: Features a customizable drag-and-resize dashboard layout in edit mode, saving coordinates and sizing directly to the database.
* **Flexible Ingestion Pipeline**: Supports SQL-backed status queries (MariaDB/MySQL), incoming JSON Webhooks, single-value status panels, and conditional color rule evaluations.
* **No-Restart Workflow**: Features an in-browser dashboard management UI allowing creation/deletion of dashboards and nodes on the fly without touching the filesystem.
* **Container-Ready**: Minimalist multi-stage `Dockerfile` compilation running on a Distroless static runtime image with host-bound database volume mounts.

## Usage

You can run the application directly from the compiled binary or deploy it via container stacks.

### Local Execution

```bash
# Copy and configure environment variables
cp .env.example .env

# Build the Go executable
make build

# Run the local dashboard server (defaults to port 8080)
./bin/metrix
```

### Docker Compose

```bash
# Start the container stack in the background (binds to host port 10000)
docker compose up -d

# View logs
docker compose logs -f

# Shut down the stack
docker compose down
```

### Requirements

* Go 1.24+
* Make
* Docker / Docker Compose (optional for container hosting)

### Configuration

Customize options inside your local `.env` file:
```env
# Isolated directory to store the SQLite database
METRIX_DATA_DIR=data

# SQLite database file name (resolved relative to METRIX_DATA_DIR)
DB_PATH=metrix.db

# External port mapping (defaults to 10000 in Docker Compose)
PORT=10000
```

### Maintenance

Clean build artifacts:
```bash
make clean
```

## Contributing

Contributions are welcome! If you'd like to contribute to this project, please fork the repository and submit a pull request.

## Author

Chad Humphries |
[Website](https://grunclepug.com/) |
[GitHub Profile](https://github.com/GrunclePug)

## Other Projects

Check out some of my other projects on GitHub: [Here](https://github.com/GrunclePug?tab=repositories)
