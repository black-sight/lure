# Installing Blacksight Lure (self-hosted)

Blacksight Lure is the free self-hosted edition: email phishing simulations,
assigned QR campaigns and a standalone QR generator. The administrator dashboard
listens on loopback only; a separate participant listener serves campaign landing
pages. This guide takes you from nothing to a working sign-in.

The current release target is **1.0.0**. Linux amd64 is the tested target. The
application embeds its database (bbolt) and builds with `CGO_ENABLED=0`, so it needs
no database server and no C runtime at runtime.

## 1. Requirements

- Linux amd64 (the current validation target).
- To build from source: **Go 1.27.5** (pinned in `mise.toml` and `go.mod`). The
  [mise](https://mise.jdx.dev) tool can install the exact version for you.
- To run a prebuilt archive instead of building: see
  [local distribution](distribution.md).

## 2. Get the binary

### Option A — build from source

From the source tree:

```sh
mise trust
mise install        # installs Go 1.27.5
make build          # writes bin/lure (CGO_ENABLED=0, -trimpath)
./bin/lure version  # prints 1.0.0
```

`make check` additionally runs formatting, `go vet`, race-enabled tests and module
verification. Go's race detector needs a native C compiler; the application build
does not.

### Option B — release archive

If you have a packaged archive, extract it and use the `lure` binary inside. Building
and checking a candidate archive is described in [local distribution](distribution.md).
No public release is published yet.

## 3. Create your login credential

```sh
./bin/lure init
```

`init` creates the private data directory (if needed) and writes a single
administrator credential to a file named `admin.token`. It prints only:

> Local dashboard initialized. Use the private admin.token file to sign in.

**It does not print the secret itself.**

### Your username and password

- **Username is always `admin`.**
- **The password is the exact contents of the `admin.token` file.** Read it yourself:

  ```sh
  cat ~/.config/lure/admin.token
  ```

  Copy that value and paste it as the password at the sign-in page.

Key points about the credential:

- It is a **random ~43-character secret**, unique to your installation. There is **no
  default password** — every install generates its own.
- The application **never displays or logs the secret**. The file is the only copy;
  internally only a SHA-256 digest is kept. There is no recovery if you lose the file,
  so treat it as the credential and keep it private — do not paste it into logs,
  screenshots or issues.
- `init` is safe to run again: it preserves an existing valid credential rather than
  replacing it.

### Where the data directory lives

By default it is your OS user-configuration directory plus `lure` — normally
`~/.config/lure` on Linux. Override it with `--data-dir`:

```sh
./bin/lure --data-dir /private/lure init
```

New directories are created with mode `0700`; `admin.token`, the `library.db`
database and the `smtp.key` encryption key are `0600`. Keep the directory private.

## 4. Start the dashboard and sign in

```sh
./bin/lure serve
```

It prints the two listeners, for example:

```
Local Lure dashboard: http://127.0.0.1:3491
Campaign listener: http://127.0.0.1:3492
```

Open **http://127.0.0.1:3491**, then sign in:

- Username: `admin`
- Password: the contents of your `admin.token` (from step 3)

The administrator dashboard accepts loopback connections only. After signing in you
land on the dashboard; the workspace menu has Dashboard, Campaigns, Recipients, Email
templates, Landing pages, Sending profiles, Local mailbox and QR codes. Open **Help**
in the top bar (or `/help`) for the searchable manual and the first-campaign
walkthrough.

Sessions last 14 days, renew during active use after seven days and survive browser
and server restarts. Explicit logout revokes the session. Replacing `admin.token` and
restarting invalidates existing sessions.

### Common options

```sh
./bin/lure serve \
  --listen 127.0.0.1:3491 \
  --participant-listen 127.0.0.1:3492 \
  --public-url https://awareness.example.com
```

`--public-url` sets the HTTPS origin for campaign links when you proxy the participant
listener; keep administration local. See [campaign setup](campaigns.md) for the
reverse-proxy and public-URL details.

## 5. API access

Every `/api/` route uses the same credential over HTTP Basic (username `admin`,
password = the token) or Bearer authentication. Browser cookies do not authorize API
calls. See [local development](development.md) for the API reference.

## 6. Back up the data directory

With the server stopped, back up the whole private data directory together — it holds
`admin.token`, `library.db` and `smtp.key`. The SMTP key decrypts stored sending
credentials, so a `library.db` backup is only usable alongside its `smtp.key`.

## Next steps

- [Campaign setup](campaigns.md) — recipient CSV, templates, SMTP, public URLs,
  controls and recovery.
- [Local development](development.md) — build details, direct QR generation and the
  image API.
- [Local distribution](distribution.md) — building and checking release archives and
  the local container.
