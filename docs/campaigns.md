# Self-hosted campaigns

Lure 1.0.0 includes email phishing simulations and assigned QR campaigns. The Go
application runs independently of Lure Cloud. Training videos, quizzes, certificates,
organization roles, translations, management API/MCP and advanced reporting remain
Cloud features.

Open **Help** in the application's top navigation for the searchable manual and a
complete first-campaign walkthrough. It is available before login; your setup checks
appear after login. `/help/recipients.csv` downloads a valid example with an intentionally
undeliverable address to replace before a real test. Reading help does not send email
or modify campaigns. SMTP and public URL checks describe configuration, not proven delivery.

## Local setup

```sh
./bin/lure --data-dir /private/lure init
./bin/lure --data-dir /private/lure serve
```

Open `http://127.0.0.1:3491` and sign in. The username is always `admin`; the password
is the exact contents of your private `admin.token` file. Read it locally with
`cat /private/lure/admin.token` (the application never prints it), then use the
Campaigns menu. See the [installation guide](install.md) if you have not created the
credential yet. The separate participant listener defaults to `http://127.0.0.1:3492`.
The administrator server accepts loopback connections only.

1. Add a recipient group by uploading or pasting CSV. `email` is required;
   `first_name`, `last_name`, `position` and `participant_ref` are optional.
   Gophish-style `First Name,Last Name,Email,Position` headings are also accepted.
   If no participant reference is supplied, the normalized email becomes the reference.
   Duplicate emails/references are rejected instead of silently merging people.
2. Create or select an email template and landing page. Email text and optional
   sanitized HTML support `{{.FirstName}}`, `{{.LastName}}`, `{{.Email}}`,
   `{{.Position}}` and `{{.URL}}`. Preview the stored result. Scripts, forms and
   unsafe HTML attributes are removed from emails.
3. Choose Local preview or create an SMTP sending profile. SMTP supports required
   STARTTLS, implicit TLS, optional username/password and a rate of 1–120 emails per
   minute per campaign. Certificate verification stays enabled. Plain SMTP is
   restricted to a literal loopback address for a local test server. The profile
   editor can send an explicitly requested setup test using the saved configuration.
4. Create a campaign, choose its group/templates/profile and select its end time.
   A start time is optional; times are labeled UTC. Saving copies the recipients and
   content into an unapproved draft. Later library edits do not silently change it.
5. Review the campaign and confirm authorization before launching or approving its
   schedule. Local preview writes delivery state to the local mailbox and never
   contacts SMTP. It is labeled `previewed`, not `sent`. SMTP delivery records
   acceptance by the configured gateway; this does not establish inbox delivery.

For an assigned QR campaign, launch it and download each recipient's QR image from
its results row. The code points to that recipient's campaign landing page. The
separate QR library continues to create images pointing directly to supplied URLs.

## Public participant URLs

Recipients need a reachable HTTPS origin. Keep administration local and proxy only
the separate participant listener, preserving the original Host header:

```sh
./bin/lure --data-dir /private/lure serve \
  --listen 127.0.0.1:3491 \
  --participant-listen 127.0.0.1:3492 \
  --public-url https://awareness.example.com
```

Set up TLS and forwarding on your own reverse proxy. Binding the participant
listener to an explicit non-loopback address is supported, but it still serves only
public campaign routes; an HTTPS `--public-url` is required. No proxy deployment or
external mail is performed by development tests. The configured public origin must
match a campaign's frozen origin before it can launch or resume.

The dashboard and campaign results refresh every 15 seconds while visible. Results
show delivery, email-image loads, landing-page visits, information-entry attempts,
form submissions and reports. Opens/visits can include mail scanners and proxies.
Only the first timestamp for each fixed event is retained; repeated requests do not
inflate unique recipient counts. No IP address, user agent, input value, keystroke,
clipboard value, password or session material is collected. Participant fields have
no HTML `name` attributes; JavaScript sends only literal event labels. Without
JavaScript, form submission records a submission, not a claimed information-entry event.

## Controls and recovery

Pause stops subsequent email delivery and makes participant links unavailable. A
send already in progress finishes before pause returns. Resume requires explicit
confirmation. Finish/cancel revoke participant access; the end time also expires
access and finishes active campaigns. Sent email cannot be recalled by these controls.

Failures before message transfer are marked failed. Errors after transfer may have
begun are marked uncertain; there is no automatic retry. Review the gateway before
explicitly retrying uncertain messages, since a retry may duplicate delivery. While
paused, select an updated sending profile without resetting recipients or results.

After a process restart, running/scheduled campaigns are paused and any in-progress
send becomes uncertain. Saved results, recipients, templates and browser sessions
survive. Review and explicitly resume to send again. Duplicating a campaign creates
an unapproved draft with fresh dates and current library selections, never live links
or delivery authority. Library deletion does not change existing campaign snapshots.
Draft/finished/cancelled campaigns may be explicitly deleted with their results and
participant token mappings; active campaigns must first be stopped.

The database (`library.db`), administrator credential (`admin.token`) and SMTP
credential encryption key (`smtp.key`) stay in the private data directory. Preserve
all three in a stopped-server backup. The new store does not open, migrate or remove
older `exercises.sqlite` development files. This is not Cloud's retention/restore or
legacy migration service.

## Bounds and verification

CSV is limited to 2 MiB and 10,000 recipients per group. Multipart input is bounded,
parsed in memory and never written to an upload path. Administrator forms use
session-bound CSRF, bounded fields and version checks. Public pages have exact-host
and same-origin write checks, no-cache/no-referrer/no-index headers and bounded
request budgets. These application budgets are not a substitute for deployment-edge
capacity controls.

Run `make check` for formatting, vet, race tests and module integrity. Tests include
real loopback SMTP, ambiguous acceptance, campaign authority, restart recovery,
immutable snapshots, bounded imports, stored HTML and fixed-event privacy. Browser
tests additionally exercise complete campaigns, responsive layouts and requests
containing canary input that must never reach the server.
