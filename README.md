# EventManager

A minimalist, self-hosted event agenda PWA designed in Apple's Liquid Glass aesthetic — built for people who want a calm chronological list of upcoming events without the clutter of a traditional calendar grid.

## Features

- **Chronological Agenda Only:** Automatically groups events into **Today**, **Tomorrow**, **This Week**, **Later**, and a collapsible **Past** section in your local timezone.
- **Ultra-Minimalist Event Model:** Title, Date, Start Time, and an optional Reminder (`Off`, `At time`, `15m`, `1h`, `1d`). Nothing else.
- **Google Sign-In (No Calendar Access):** OpenID Connect with PKCE (`S256`) using only `openid email profile` scopes — never asks for or syncs with Google Calendar.
- **Native Web Push Reminders:** Direct VAPID Web Push delivery to Android, Desktop, and iOS Home Screen PWAs without third-party push brokers or bots.
- **Installable PWA with Offline Viewing:** Caches the app shell and per-user event snapshot in IndexedDB for instant offline viewing (automatically wiped on sign-out or `401`).
- **Adaptive Apple Liquid Glass UI:** Automatic light and dark themes following system preference with Apple SF Pro typography (`tabular-nums`).
- **Defense-in-Depth Web Security:**
  - Strict `Content-Security-Policy` (no `unsafe-inline` scripts), `X-Frame-Options: DENY`, `COOP`, `Permissions-Policy`.
  - Session cookies (`HttpOnly`, `Secure`, `SameSite=Lax`, subpath-scoped) + `Origin` / `Sec-Fetch-Site` + session-bound `X-CSRF-Token` verification.
  - Bounded-memory LRU per-IP and per-user rate limiters + global concurrency cap.
  - SSRF-safe Web Push HTTP dialer (strict provider hostname allowlist + post-DNS IP blocklist against private/loopback/link-local/CGNAT ranges).
  - Per-user quotas, global user cap, SQLite max disk ceiling, and an instant `ALLOW_REGISTRATION=false` kill-switch.
  - Distroless non-root read-only container (`~30–50 MiB` RSS).

## Architecture

- **Backend:** Go 1.24 (`net/http`), pure-Go SQLite (`modernc.org/sqlite` in WAL mode), RFC 8030/8291/8292 Web Push (`webpush-go`), embedded static SPA via `//go:embed`.
- **Frontend:** React 19, Vite, TypeScript, Tailwind CSS v4.
- **Deployment:** Single multi-stage Docker image (`gcr.io/distroless/static-debian12:nonroot`). Supports both root domain (`APP_BASE_PATH=`) and subpath mounting (`APP_BASE_PATH=/eventmanager`).

## Quick Start (Self-Hosting)

### 1. Create Google OAuth 2.0 Credentials

1. Open [Google Cloud Console](https://console.cloud.google.com/) and create or select a project.
2. Under **Google Auth Platform → Branding / Audience**:
   - Select **External** user type.
   - Add your domain to **Authorized domains**.
   - Set **Home page**, **Privacy policy** (`<APP_PUBLIC_URL>/privacy`), and **Terms of service** (`<APP_PUBLIC_URL>/terms`).
   - Add only non-sensitive scopes: `openid`, `email`, `profile`.
   - Set Publishing status to **In production** to allow any Google account to sign in.
3. Under **Clients → Create Client → Web application**:
   - **Authorized JavaScript origins:** `https://your-domain.com`
   - **Authorized redirect URIs:** `<APP_PUBLIC_URL>/auth/google/callback`

### 2. Configure Environment

```bash
cp .env.example .env
```

Generate secrets:

```bash
# Session signing secret
openssl rand -hex 32

# VAPID keypair for Web Push
docker compose build
docker compose run --rm eventmanager vapid-keygen
```

Fill `APP_PUBLIC_URL`, `APP_BASE_PATH`, `SESSION_SECRET`, `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `VAPID_PUBLIC_KEY`, `VAPID_PRIVATE_KEY`, and `VAPID_SUBJECT` in `.env`.

### 3. Prepare Data Directory & Run

```bash
mkdir -p data
sudo chown 65532:65532 data
docker compose up -d --build
```

Put a TLS reverse proxy (see `Caddyfile.example`) in front of `127.0.0.1:8080` and configure `TRUSTED_PROXIES` with your proxy's IP/CIDR so per-IP rate limiting sees true client addresses.

## CLI Subcommands

- `eventmanager` (or `eventmanager serve`): Run the HTTP server and reminder worker.
- `eventmanager vapid-keygen`: Generate a fresh VAPID keypair for `.env`.
- `eventmanager healthcheck`: Check `/healthz` locally (used by Docker `HEALTHCHECK`).
- `eventmanager backup /data/backup.db`: Perform a consistent online SQLite backup via `VACUUM INTO`.

## License

[MIT](LICENSE)
