# EventManager

Chronological event agenda PWA with adaptive Light/Dark UI, OIDC+PKCE authentication (`openid email profile` only), VAPID Web Push reminders, and offline IndexedDB viewing.

## Stack & Structure
- `backend/`: Go 1.24 static binary, embedded SPA, SQLite WAL (`modernc.org/sqlite`), `time/tzdata`.
- `frontend/`: React 19, TypeScript, Vite 6, Tailwind CSS v4, `lucide-react`.
- `Dockerfile`, `docker-compose.yml`, `Caddyfile.example`, `.env.example`.

## Hard Invariants
- **Public repo:** never commit IPs, domains, emails, tokens, `.env`, or `.specs/` drafts.
- **UI typography:** use Apple SF Pro system stack with `font-variant-numeric: tabular-nums` for times/dates/numbers (no monospace or `Inter`).
- **Subpath isolation:** keep service worker, manifest, cookies, and IndexedDB strictly scoped to the configured base path.
- **Auth & security:** preserve OIDC+PKCE scopes (`openid email profile` only — no external calendar sync), CSRF protections, and non-root read-only container hardening.
- Keep commits, code, comments, and UI strings clean and minimal.

## Verification
- Backend: `cd backend && go test ./...`
- Frontend: `cd frontend && npm run typecheck && npm run build`
- Full container check: `docker build .`
