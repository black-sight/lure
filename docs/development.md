# Local Go generator development

Go provides email phishing campaigns, assigned QR campaigns, recipient groups,
reusable email/landing templates, SMTP delivery and local campaign results. Training,
translations, organizations/roles, management API/MCP and advanced Cloud services
remain separate. See [campaign setup](campaigns.md).

## Build and checks

The pinned toolchain is Go 1.27.5. Linux amd64 is the current local validation target.

```sh
mise trust
mise install
make check
make build
./bin/lure version
```

The application builds with `CGO_ENABLED=0`. Its embedded bbolt database requires no separate database server. `make check` runs formatting, vet, race-enabled tests and module verification. Go's race detector may require a native C compiler; the application build does not.

## Generate an image directly

```sh
./bin/lure qr --url 'https://example.com' --format png --output /tmp/example-qr.png
./bin/lure qr --url 'https://example.com/path?source=qr' --format svg --output /tmp/example-qr.svg
```

The CLI requires a new output filename, creates it with mode 0600 and never overwrites an existing file. It needs no initialization, account or network connection. It prints no URL. Quote URLs in your shell to preserve query characters; your shell history is outside the application's control.

Destinations must be HTTP/HTTPS URLs of at most 1,024 printable ASCII characters, without embedded user information. Use URL encoding for spaces and international path/query characters and the ASCII form of internationalized hostnames. PNG and SVG preserve the exact supplied destination and include a readable caption. The generator does not fetch the destination, resolve redirects or evaluate link safety.

## Local browser page

```sh
./bin/lure init
./bin/lure serve
```

Open `http://127.0.0.1:3491`. Sign in as `admin` using the private `admin.token` file's contents as the password. Read that file locally; do not paste it into logs or issues. The app never prints it. A regular login form opens `/dashboard`; signed-in visits to `/` or `/login` also open the dashboard. The workspace menu contains Dashboard, Campaigns, Recipients, Email templates, Landing pages, Sending profiles, Local mailbox and QR codes. Create a code, reopen a saved destination, and download PNG or SVG. The dashboard refreshes every 15 seconds while visible, without a date filter. It shows an honest empty state until you save a code.

The default credential directory is the operating system's user configuration directory plus `lure` (normally `~/.config/lure` on Linux). Override it with `--data-dir /absolute/private/path`. New directories use 0700; credentials and `library.db` use 0600. The `serve` command creates the database beside `admin.token`. It stores QR destinations, browser sessions, groups, templates, sending profiles, campaign snapshots and fixed outcome timestamps; images are rendered on demand. SMTP passwords are encrypted with the separate private `smtp.key` file, which must accompany a stopped-server database backup. Repeated creation/downloads of the same exact URL do not create duplicate entries. The QR library uses bounded newest-first pagination. Keep this directory private and back up `library.db` while the server is stopped. Existing directories must already be private. Repeating `init` preserves an existing valid credential. Missing or malformed credentials prevent serving.

Use `serve --listen 127.0.0.1:3491` to choose a loopback port. A separate participant listener defaults to `127.0.0.1:3492`. Use `--participant-listen` and `--public-url` for an HTTPS campaign origin behind a reverse proxy; public routes never include administration. Administration must not be exposed through a public reverse proxy. Forms require a credential-bound token also bound to the browser session; requests reject cross-origin submissions and unexpected hosts. SCS manages persistent, HttpOnly, SameSite=Lax session cookies backed by the private database. Cookies are restricted to the host and use HTTP only because the server accepts loopback HTTP only. Sessions last 14 days, renew during active use after seven days, survive browser/server restarts and are revoked on explicit logout. Changing the administrator credential invalidates existing sessions after restart. Anonymous login sessions expire after 30 minutes, and login requests are capped at 60 per minute before allocating session storage. The server loads only embedded assets and emits no access/request logs.

## Image API

Every `/api/` route requires the local administrator credential using HTTP Basic (`admin`) or Bearer authentication. Browser cookies do not authorize API calls; browser pages use the login form and never trigger a Basic authentication popup. Write requests must be same-origin where browser origin metadata is supplied.

| Method and path | Result |
| --- | --- |
| `GET /api/v1/health` | Status and build version |
| `POST /api/v1/qr` | PNG/SVG attachment for JSON `{"url":"https://example.com","format":"png"}` |

JSON bodies are limited to 16 KiB and accept only `url` and `format`. The image format is `png` or `svg`. Rejected inputs receive fixed error codes without echoed values. The API renders image bytes in memory and saves the exact valid destination once in the local library before returning the image. Invalid requests do not create records. Destinations are never fetched, and standalone QR generation is separate from campaign interaction tracking.

## Earlier development workspaces

The current campaign database is `library.db`. It does not open or alter earlier `exercises.sqlite`, participant keys, journals or backup directories. Those files remain operator-owned development artifacts; source cleanup does not delete them. Use a new private credential directory for a clean generator setup.

The restored campaign tests cover version checks, fixed recipient/content snapshots, concurrent launch and pause, delivery ambiguity, local SMTP, scheduling/restart behavior, bounded CSV uploads, HTML sanitization and participant privacy. Cloud-only service endpoints and obsolete prototype routes remain unavailable.
