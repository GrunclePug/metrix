# metrix

metrix - A minimalist, Unix-inspired telemetry engine and status dashboard.

## Overview

`metrix` is a lightweight, hypermedia-driven telemetry dashboard designed for developers to aggregate database queries, webhook payloads, and system statuses in a custom layout. Built with Go and HTMX, it compiles into a single binary with embedded web assets, making it exceptionally easy to host locally, via Docker Compose, or inside lightweight Kubernetes clusters (k3s).

---

## Features

* **Zero-CGO Pure Go**: Statically compiled using Go's standard library `http.ServeMux` and a CGO-free SQLite driver (`modernc.org/sqlite`) for absolute portability.
* **Hypermedia-Driven UI**: Powered by HTMX to perform dynamic node data refreshes, form interactions, and inline status updates without JavaScript framework overhead.
* **Self-Contained Executable**: Embeds all HTML templates and static scripts directly into the binary via `go:embed`, enabling a true single-file deployment.
* **High-Precision 96-Column Grid**: Interactive drag-and-resize layout interface that stretches and aligns cells natively, saving coordinates and sizing directly to the database.
* **No-Restart Workflow**: Features an in-browser management UI allowing creation/deletion of dashboards and nodes on the fly without touching the filesystem.
* **Container-Ready**: Minimalist multi-stage `Dockerfile` compilation running on a Distroless static runtime image with host-bound database volume mounts.

---

## Advanced Capabilities

### 1. Dashboard Groups & Reordering
Organize your dashboards into custom-named groups. In admin mode, you can:
* Create, rename, or delete dashboard groups.
* Move dashboards between groups via drop-down menus.
* Reorder groups up and down using simple arrow controls.
* Reorder dashboards within each group.

### 2. Portability (Import, Export & Cloning)
* **Export**: Export a complete dashboard configuration (including all nested nodes, queries, and color rules) as a single JSON payload copied to your clipboard.
* **Import**: Paste an exported JSON payload to recreate the dashboard instantly on any other `metrix` instance. Slugs are automatically checked and updated with incremental suffixes if there are conflicts.
* **Cloning**: Create a deep copy of any dashboard under a new name with one click.

### 3. Multiple Node Sub-Queries & Custom Labels
Each dashboard node (status panel or table) supports **multiple database queries** in parallel:
* Combine telemetry from different tables or conditions in a single card.
* Reorder queries using handles to sort how they are evaluated.
* Set a **Custom Label** override to label columns or status labels with custom static text instead of database column names.

### 4. Compact & Scale Content Combinations
Dashboard cells support combinations of density (**Compact Mode**) and font scaling (**Scale Content**):
* **Compact ON / Scale ON**: Ultra-dense (40px status rows / minimal table row padding) featuring scaled large text for quick glance readability.
* **Compact ON / Scale OFF**: High-density layouts with standard small text sizes.
* **Compact OFF / Scale ON**: Standard spacious layout displaying large, scaled text to fill vertical space.
* **Compact OFF / Scale OFF**: Standard default sizing and padding.

### 5. Flexible Status Panel Labels & Threshold Color Rules
* **Label Position**: Set your query label to render **Above** (stacked) or to the **Left** of the comparison value.
* **Alerting Thresholds**: Link color rules to queries to evaluate values conditionally (supports `==`, `!=`, `>`, `<`, `>=`, `<=`, `contains`, and `empty`). Evaluates states hierarchically (`danger` takes precedence over `warning`, which takes precedence over `success`) to apply vibrant alerts dynamically.

---

## Admin / Write Mode

No complex user directories or logins required. Enabling management mode is stored directly in your browser:
* Navigate to `http://<ip>:8080/admin` to enable write mode. Your choice is remembered for 1 year using a secure local cookie.
* Click **"Exit Admin"** in the navbar or go to `http://<ip>:8080/admin/exit` to clear the cookie and return to read-only view.

---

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

---

## Contributing

Contributions are welcome! If you'd like to contribute to this project, please fork the repository and submit a pull request.

## Author

Chad Humphries |
[Website](https://grunclepug.com/) |
[GitHub Profile](https://github.com/GrunclePug)

## Other Projects

Check out some of my other projects on GitHub: [Here](https://github.com/GrunclePug?tab=repositories)
