# NetWatcher Development Guide

## Prerequisites

- Go 1.26+
- Node.js 22+
- PostgreSQL 17+
- ClickHouse 24+
- Docker & Docker Compose

---

## Quick Start

### 1. Clone the Repository

```bash
git clone https://github.com/netwatcherio/netwatcher-oss.git
cd netwatcher-oss
```

### 2. Start Databases

```bash
# Development mode - databases only
docker compose -f docker-compose.dev.yml up -d
```

This starts:
- PostgreSQL on port 5432
- ClickHouse on ports 8123/9000

### 3. Run Controller

```bash
cd controller

# Set environment variables
export POSTGRES_HOST=localhost
export POSTGRES_USER=netwatcher
export POSTGRES_PASSWORD=devpassword
export POSTGRES_DB=netwatcher
export CLICKHOUSE_HOST=localhost
export CLICKHOUSE_USER=default
export CLICKHOUSE_PASSWORD=devpassword
export JWT_SECRET=dev-secret-change-in-prod
export PIN_PEPPER=dev-pepper-change-in-prod
export DEBUG=true

go run .
```

Controller runs at: http://localhost:8080

### 4. Run Panel

```bash
cd panel
npm install
npm run dev
```

Panel runs at: http://localhost:5173

---

## Environment Variables

### Controller

| Variable | Required | Default | Description |
|----------|----------|---------|-------------|
| `LISTEN` | No | `0.0.0.0:8080` | HTTP listen address |
| `POSTGRES_HOST` | Yes | - | PostgreSQL host |
| `POSTGRES_PORT` | No | `5432` | PostgreSQL port |
| `POSTGRES_USER` | Yes | - | PostgreSQL user |
| `POSTGRES_PASSWORD` | Yes | - | PostgreSQL password |
| `POSTGRES_DB` | Yes | - | PostgreSQL database |
| `POSTGRES_DSN` | No | - | Full DSN (alternative to individual vars) |
| `CLICKHOUSE_HOST` | Yes | - | ClickHouse host |
| `CLICKHOUSE_USER` | No | `default` | ClickHouse user |
| `CLICKHOUSE_PASSWORD` | Yes | - | ClickHouse password |
| `JWT_SECRET` | Yes | - | JWT signing key (32+ chars) |
| `PIN_PEPPER` | Yes | - | Agent PIN hashing salt |
| `DEBUG` | No | `false` | Enable debug logging |
| `GORM_LOG_LEVEL` | No | `warn` | Database log level |

### Panel

| Variable | Description |
|----------|-------------|
| `CONTROLLER_ENDPOINT` | API URL for production (set in container) |

---

## Project Structure

```
netwatcher-oss/
├── agent/                 # Monitoring daemon
│   ├── main.go           # Entrypoint
│   ├── lib/platform/     # Platform detection utilities
│   ├── probes/           # Probe implementations
│   └── workers/          # Background workers
├── controller/           # Backend API
│   ├── main.go          # Entrypoint
│   ├── internal/        # Business logic
│   │   ├── admin/       # Site admin bootstrap, stats
│   │   ├── agent/       # Agent management
│   │   ├── alert/       # Alert rules and incidents
│   │   ├── database/    # PostgreSQL connection
│   │   ├── email/       # Email queue and SMTP
│   │   ├── errors/      # Centralized error types
│   │   ├── geoip/       # MaxMind GeoIP lookups
│   │   ├── probe/       # Probes + ClickHouse
│   │   ├── scheduler/   # Data retention cleanup
│   │   ├── speedtest/   # Speedtest queue
│   │   ├── users/       # User authentication
│   │   ├── whois/       # WHOIS lookups
│   │   └── workspace/   # Workspace management
│   └── web/             # HTTP handlers + WebSocket
├── panel/               # Vue.js frontend
│   ├── src/
│   │   ├── components/  # Reusable UI components
│   │   ├── composables/ # Vue composables (hooks)
│   │   ├── lib/         # Utility libraries
│   │   ├── router/      # Vue Router configuration
│   │   ├── services/    # API service layer
│   │   ├── utils/       # Helper utilities
│   │   ├── views/       # Page components
│   │   └── types.ts     # TypeScript definitions
│   └── vite.config.ts
├── docs/                # Documentation
├── docker-compose.yml   # Production deployment
├── docker-compose.dev.yml # Development (databases only)
├── Caddyfile           # Reverse proxy config
└── .env.example        # Environment template
```

---

## Development Workflow

### Controller Development

```bash
cd controller

# Run with hot reload (install air first)
go install github.com/cosmtrek/air@latest
air

# Or manually
go run .

# Run tests
go test ./...

# Build for production
go build -ldflags="-s -w" -o dist/netwatcher-controller
```

### Panel Development

```bash
cd panel

# Development server with HMR
npm run dev

# Type checking
npm run typecheck

# Build for production
npm run build

# Preview production build
npm run preview
```

### Agent Development

```bash
cd agent

# Run locally
go run .

# Build for current platform
go build -o netwatcher-agent

# Build for Linux
GOOS=linux GOARCH=amd64 go build -o netwatcher-agent-linux
```

---

## Testing

### API Testing with cURL

```bash
# Health check
curl http://localhost:8080/healthz

# Register user
curl -X POST http://localhost:8080/auth/register \
  -H "Content-Type: application/json" \
  -d '{"email":"test@example.com","password":"test123","name":"Test User"}'

# Login
TOKEN=$(curl -s -X POST http://localhost:8080/auth/login \
  -H "Content-Type: application/json" \
  -d '{"email":"test@example.com","password":"test123"}' | jq -r '.token')

# Create workspace
curl -X POST http://localhost:8080/workspaces \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"name":"my-workspace"}'

# List workspaces
curl http://localhost:8080/workspaces \
  -H "Authorization: Bearer $TOKEN"
```

### Database Queries

```bash
# PostgreSQL
docker compose exec postgres psql -U netwatcher -d netwatcher

# ClickHouse
docker compose exec clickhouse clickhouse-client

# Query probe data
SELECT * FROM probe_data ORDER BY created_at DESC LIMIT 10;
```

---

### Panel E2E Tests

The panel has a Playwright suite in `panel/e2e/` that runs against a local controller with seeded data. See [`panel/e2e/README.md`](../panel/e2e/README.md).

```bash
cd panel
E2E_EMAIL=you@example.test E2E_PASSWORD=... npm run test:e2e
```

### Updating Screenshots

The images in `docs/images/screenshots/` are captured by Playwright from a running panel
(`panel/e2e/screenshots.capture.ts`), at 1440×900 and mostly in dark mode. To refresh them:

1. Run the controller, an agent and the panel locally, with a few probes collecting data for about an hour.
   The images show whatever is on screen, so use demo names rather than real customer or site names.
2. Run the capture, using the same credentials and environment variables as the e2e suite:

   ```bash
   cd panel
   E2E_EMAIL=you@example.test E2E_PASSWORD=... npm run screenshots
   ```

3. Review the PNGs before committing. Edit the `SHOTS` list in the capture script to add or remove pages.

### Page Sweep (every page, both themes)

Any UI/UX change should finish with screenshots of every page. `npm run screenshots:themes`
(`panel/e2e/theme-sweep.capture.ts`) captures each route in light and dark mode, full height, into
`panel/e2e/theme-sweep/<label>/`, which is gitignored. It also writes an `index.html` there that
shows each page's light and dark shots side by side. That's about 57 pages and 114 images, and it
takes around 6 minutes.

```bash
cd panel
SWEEP_LABEL=before E2E_EMAIL=you@example.test E2E_PASSWORD=... npm run screenshots:themes
# … make the change …
SWEEP_LABEL=after  E2E_EMAIL=you@example.test E2E_PASSWORD=... npm run screenshots:themes
open e2e/theme-sweep/after/index.html
```

- **Signed-out pages** (login, register, reset, invite) use a fresh browser session.
- **Share-link pages:** the sweep creates a share link for agent 1 at the start of the run and revokes it at the end.
- **Admin pages** are captured only if the account has the `SITE_ADMIN` role; otherwise they're skipped.
  On a local dev database you can grant that role for a run with
  `update users set role='SITE_ADMIN' where id=…`. Set it back to `USER` afterwards, because the e2e
  suite expects a normal user.
- **New routes:** when you add a route to `src/router/index.ts`, add it to `PAGES` in the sweep. If it
  needs data the seed doesn't have, list it in the note at the top of the file instead.
- **Probe IDs:** the sweep expects the seeded MTR, DNS and HTTP probes. Override the IDs with
  `E2E_MTR_PROBE_ID`, `E2E_DNS_PROBE_ID` and `E2E_HTTP_PROBE_ID`.
- **Never-connected agent:** its bootstrap PIN expires after 24 hours. After that, the agent page and
  the e2e test no longer show a PIN, so generate a fresh one before you capture.

### Colours and Theming

Use the `--nw-*` design tokens in `panel/src/styles/tokens.css` rather than hex values. They switch
between light and dark mode automatically, so a component rarely needs its own `[data-theme="dark"]`
rule. In TypeScript (ApexCharts, D3, canvas), read them at render time with `cssVar()`,
`seriesColors()` and `chartChrome()` from `src/utils/tokens.ts`, or `statusColor()` from
`src/utils/status.ts`.

A unit test (`src/styles/colorBudget.spec.ts`) fails if the number of hex colours in `src/` goes
up. When you migrate a file and the count drops, lower `HEX_BUDGET`. In a scoped `<style>`, write
`[data-theme="dark"] .x`, not `:global([data-theme="dark"]) .x`. The second form compiles to a rule
on `<html>` alone.

## Debugging

### Controller Logs

```bash
# Run with debug logging
DEBUG=true go run .

# View database queries
GORM_LOG_LEVEL=info go run .
```

### Common Issues

**Database Connection Failed:**
```bash
# Check PostgreSQL
docker compose exec postgres pg_isready

# Check ClickHouse
curl http://localhost:8123/ping
```

**Agent Can't Connect:**
1. Check controller is running
2. Verify WebSocket URL uses `ws://` or `wss://`
3. Confirm PSK is valid

**Panel Blank Page:**
- Check browser console for errors
- Verify API endpoint is accessible
- Check CORS configuration

---

## IDE Setup

### VS Code Extensions

- Go (by Go team)
- Vue - Official
- TypeScript Vue Plugin (Volar)
- Prettier
- ESLint

### Recommended Settings

```json
// .vscode/settings.json
{
  "go.lintTool": "golangci-lint",
  "editor.formatOnSave": true,
  "[go]": {
    "editor.defaultFormatter": "golang.go"
  },
  "[vue]": {
    "editor.defaultFormatter": "Vue.volar"
  }
}
```

---

## Security Audits

The `Security Audit` workflow (`.github/workflows/security.yml`) runs on every pull request, on pushes to `master`, and weekly. Run the same checks locally before pushing a dependency change:

```bash
# Controller: fails on vulnerabilities the code can reach
cd controller && go run golang.org/x/vuln/cmd/govulncheck@latest ./...

# Panel and landing page
cd panel && npm audit --omit=dev --audit-level=high   # what ships: high and above
cd panel && npm audit --audit-level=critical          # build and test tooling: critical
cd panel && npm audit signatures                      # registry signatures and provenance
```

Pull requests are also checked by GitHub's dependency review, which blocks a newly added package with a known high or critical vulnerability. Dependabot (`.github/dependabot.yml`) opens weekly update pull requests for Go modules, npm packages, Docker base images and GitHub Actions.

The agent is a separate repository and is not covered by these checks.

---

## Contributing

1. Fork the repository
2. Create a feature branch: `git checkout -b feature/my-feature`
3. Make your changes
4. Run tests: `go test ./...`
5. Build panel: `cd panel && npm run build`
6. Submit a pull request

### Code Style

- **Go**: Follow [Effective Go](https://go.dev/doc/effective_go)
- **TypeScript**: Prettier + ESLint
- **Vue**: Composition API with `<script setup>`
- **Commits**: Conventional commits recommended
