# Dependency inventory

The application uses bbolt for its private database, SCS for browser sessions, go-mail for MIME/SMTP and Bluemonday for email HTML sanitization. Its application build uses `CGO_ENABLED=0`. The application and its tests pin the following modules in `go.mod` and `go.sum`.

| Module | Version | Upstream license | Retained notice |
| --- | --- | --- | --- |
| `github.com/wneessen/go-mail` | `v0.8.2` | MIT; SMTP code BSD-3-Clause | [Mail](../licenses/third-party/go-mail.txt), [SMTP](../licenses/third-party/go-mail-smtp.txt) |
| `github.com/microcosm-cc/bluemonday` | `v1.0.27` | BSD-3-Clause | [HTML sanitization](../licenses/third-party/bluemonday.txt) |
| `github.com/aymerick/douceur` | `v0.2.0` | MIT | [CSS parser](../licenses/third-party/douceur.txt) |
| `github.com/gorilla/css` | `v1.0.1` | BSD-3-Clause | [CSS scanner](../licenses/third-party/gorilla-css.txt) |
| `golang.org/x/crypto` | `v0.62.0` | BSD-3-Clause | [Mail dependency](../licenses/third-party/x-crypto.txt) |
| `golang.org/x/net` | `v0.65.0` | BSD-3-Clause | [HTML and mail dependency](../licenses/third-party/x-net.txt) |
| `github.com/alexedwards/scs/v2` | `v2.9.0` | MIT | [Browser sessions](../licenses/third-party/scs.txt) |
| `go.etcd.io/bbolt` | `v1.5.1` | MIT | [Embedded local database](../licenses/third-party/bbolt.txt) |
| `golang.org/x/sys` | `v0.51.0` | BSD-3-Clause | [System calls; database dependency](../licenses/third-party/x-sys.txt) |
| `github.com/spf13/cobra` | `v1.10.2` | Apache-2.0 | [Cobra](../licenses/third-party/cobra.txt) |
| `github.com/spf13/pflag` | `v1.0.10` | BSD-3-Clause | [pflag](../licenses/third-party/pflag.txt) |
| `github.com/inconshreveable/mousetrap` | `v1.1.0` | Apache-2.0 | [mousetrap](../licenses/third-party/mousetrap.txt) |
| `github.com/skip2/go-qrcode` | `v0.0.0-20200617195104-da1b6568686e` | MIT | [QR encoder](../licenses/third-party/go-qrcode.txt) |
| `golang.org/x/image` | `v0.49.0` | BSD-3-Clause | [Image and bitmap font](../licenses/third-party/x-image.txt) |
| `github.com/makiuchi-d/gozxing` | `v0.1.1` | MIT; bundled ZXing Apache-2.0 notice | [Independent test decoder](../licenses/third-party/gozxing.txt) |
| `golang.org/x/text` | `v0.45.0` | BSD-3-Clause | [Text; test decoder dependency](../licenses/third-party/x-text.txt) |
| `golang.org/x/xerrors` | `v0.0.0-20200804184101-5ec99f83aff1` | BSD-3-Clause | [Errors; test decoder dependency](../licenses/third-party/x-xerrors.txt) |

Mousetrap is Cobra's conditional Windows dependency; Windows release support is not yet established. Documentation-generation and dependency-test modules in the wider module graph are not imported into the Linux application.

The administrator UI embeds its stylesheet and the existing Blacksight wordmark. It loads no external fonts, scripts, players or analytics; its embedded dashboard script refreshes the authenticated local overview every 15 seconds. The application has no Cloud, SMS or payment SDK. SMTP uses the configured sending gateway; HTML sanitization never fetches embedded destinations. QR generation uses the pinned [go-qrcode encoder](https://github.com/skip2/go-qrcode) locally; bitmap captions use the embedded basic font from x/image. Tests decode PNG and SVG modules with the independent [Go ZXing port](https://github.com/makiuchi-d/gozxing). The test decoder and its text/errors dependencies are not imported into the application binary.

Keep this inventory synchronized with dependency changes. `go mod verify` checks cached module contents against their recorded checksums. Release preparation must also inspect the actual artifact's module/build information and preserve the relevant notices.
