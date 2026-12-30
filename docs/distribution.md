# Local distribution candidates

No release is published yet. Linux amd64 is the currently tested target. The generator needs no SQLite database or C runtime. Source builds require Go 1.27.5; the package checker also uses Python 3, Make and the native compiler needed for Go race tests.

## Build a candidate

```sh
python3 release/package.py --version 1.0.0-local.1 --output dist
```

The packager copies the exact `release/source-files.txt` inventory into a temporary directory, checks and builds there, then creates source and native binary archives, a file manifest and checksums. It rejects missing source/embedded files, symlinks, duplicate inventory entries and existing candidate output. It does not use or change the Git index. Internal plans, marketing, old exercise packages, SQLite notices, local settings and Cloud files are excluded.

This produces `lure-1.0.0-local.1-source.tar.gz`, `lure-1.0.0-local.1-linux-amd64.tar.gz`, `lure-1.0.0-local.1-manifest.json` and `lure-1.0.0-local.1-SHA256SUMS`. The binary archive includes public instructions, license notices and build metadata. Review the manifest before any future publication.

## Check the extracted binary

```sh
cd dist
sha256sum -c lure-1.0.0-local.1-SHA256SUMS
tar -xzf lure-1.0.0-local.1-linux-amd64.tar.gz
cd lure-1.0.0-local.1-linux-amd64
./lure version
./lure qr --url 'https://example.com' --format png --output /tmp/release-qr.png
```

Use a new image filename each time. For the browser page, run `./lure --data-dir /new/private/directory init`, then `./lure --data-dir /new/private/directory serve` and sign in at `http://127.0.0.1:3491`. The username is always `admin`; the password is the contents of the private `admin.token` file that `init` created (read it locally, for example `cat /new/private/directory/admin.token` — the application never prints it). `init` creates only the local credential. `serve` creates the private `library.db` for saved QR destinations and persistent browser sessions. Signing in opens the dashboard. Earlier exercise files are never migrated or erased.

## Local container

The packager also creates a minimal build context from the verified binary and notices. Build it locally with Podman (or Docker):

```sh
podman build --network=none -t localhost/lure:1.0.0-local.1 -f dist/lure-1.0.0-local.1-container/Containerfile dist/lure-1.0.0-local.1-container
podman run --rm --network=none localhost/lure:1.0.0-local.1 version
```

The scratch image defaults to an unprivileged user and contains no shell or download client. Mount an operator-owned writable directory at `/data` and map an appropriate user ID for image output. Container QR generation works with networking disabled. A local browser server needs Linux host networking because the application intentionally binds only to loopback; do not expose it through a proxy or public port.

Actual archive extraction, clean installs, container operation and exact manifests must be checked for each candidate. Other operating systems or architectures are unsupported until their native checks pass. Creating a local candidate never authorizes a commit, push, tag, registry upload or deployment.
