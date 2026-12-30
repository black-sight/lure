# Blacksight Lure

The free self-hosted edition runs email phishing simulations and assigned QR campaigns.
Create recipient groups, reusable email templates and landing pages, configure SMTP,
review and schedule campaigns, and follow delivery and participant results in the
local dashboard. A local preview mailbox lets you exercise the entire workflow
without sending external email. Standalone PNG/SVG QR generation is also included.

**Version 1.0.0 is the release target.** The local application is implemented and tested. Linux amd64 release candidates have been tested locally; no release is published. See the [installation guide](docs/install.md) to build, run and sign in, or [local development](docs/development.md) for build internals and the image API.

## Install and first login

Follow the [installation guide](docs/install.md) for the full walkthrough. In short:

```sh
make build        # or extract a release archive; builds bin/lure
./bin/lure init   # creates the private admin.token credential
./bin/lure serve  # opens the dashboard on http://127.0.0.1:3491
```

Then open `http://127.0.0.1:3491` and sign in. **The username is always `admin`.**
**The password is the contents of the `admin.token` file** that `init` created in the
data directory (`~/.config/lure` by default); read it with `cat ~/.config/lure/admin.token`.
It is a random per-install secret — there is no default password, and the application
never prints it, so the file is the only copy. Keep it private.

## Editions

| | Self-hosted Go | Private Lure Cloud |
| --- | --- | --- |
| Purpose | Self-hosted email/QR phishing simulations | Managed awareness campaigns and training |
| Interface | Campaign dashboard, local SMTP/preview delivery, QR CLI/image API | Managed organization workspace |
| Exercises and participants | Recipient groups, email and assigned QR campaigns, landing simulations | Assigned and shared anonymous campaigns |
| Training | None | Videos, quizzes, scores and completion |
| Results and data tools | Current dashboard and per-recipient delivery/interaction results | Advanced reports, CSV/JSON exports, PDFs, audit, retention and recovery |
| Cost | Free and open source (AGPL-3.0) | Planned assigned campaigns: $0.50 per unique participant |

Cloud is under development. Assigned campaigns use one payment before launch, with no subscriptions or automatic renewal. Shared anonymous QR campaigns are planned and included in the standard Cloud price, with no separate charge. The planned public destination is [lure.blacksight.io](https://lure.blacksight.io).

## Local generation

The Go generator encodes the exact supplied URL without visiting it. The browser and image API save each exact destination once in a private local database, so you can reopen and download its code later. Standalone QR images open their exact destination directly. Campaign QR links instead open the campaign landing page and record fixed interaction events. The dashboard requires a private local credential and listens only on loopback. Direct CLI generation works without a Blacksight account or a dashboard setup and writes only the requested image. Generating a code does not assess the destination's safety.

Campaign operators must have organizational authorization for the selected recipients and scope. They use fictional scenarios and fixed interaction outcomes without reading or sending entered values, participant passwords, MFA codes or session material. See [campaign setup](docs/campaigns.md) for CSV, SMTP, public URLs, controls and delivery-recovery behavior.

## Help and first campaign

Select **Help** in the top bar, or open `/help` on your local administrator app.
The searchable manual is available before login; signing in adds a setup checklist.
Follow **Create your first test campaign** to use the local mailbox before configuring
real delivery. It includes an example recipient CSV, SMTP testing, DNS/HTTPS setup,
templates, campaign controls, results, troubleshooting and backup instructions.
Configuration checks do not claim that SMTP delivery or public reachability has been tested.

## License

Copyright 2026 Blacksight LLC. Blacksight Lure is free and open source software, licensed under the **[GNU Affero General Public License v3.0](LICENSE)** (AGPL-3.0).

- You may use, study, modify and share it — including commercially — under the AGPL-3.0 terms.
- If you run a modified version to provide a network service, the AGPL requires you to offer that version's complete corresponding source to its users.
- Third-party components retain their own licenses; see [licenses/third-party](licenses/third-party).

See [Contributing](CONTRIBUTING.md) for the review process. Report security concerns privately to [security@blacksight.com](mailto:security@blacksight.com).
