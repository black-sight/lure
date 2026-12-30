# Contributing to Blacksight Lure

Blacksight Lure is the free, open source self-hosted edition: email and assigned-QR
phishing-simulation campaigns plus a standalone QR generator. Bug reports,
documentation feedback, and reports about accessibility, privacy or confusing
behavior are welcome. Use fictional examples only — never real employee records,
customer data, or secrets.

## License and contributions

Blacksight Lure is licensed under the [GNU AGPL-3.0](LICENSE). By submitting a
contribution you agree that it is licensed under the AGPL-3.0 on the same terms as
the project, and that you have the right to contribute it. Public and private forks
are welcome; keep the copyright and license notices and keep forks under the AGPL-3.0.

Submit focused changes from a branch of your fork. Describe the behavior, the reason
for the change, and the checks you ran.

## Scope

This edition covers self-hosted email/QR campaigns, recipient groups, templates, SMTP
delivery and local results, plus standalone QR generation. Training, organizations and
roles, management API/MCP, translations and advanced reporting belong to the managed
Cloud edition. Campaigns record fixed interaction events only — never submitted field
values, passwords or session material.

## Review expectations

For Go changes, run `make check` (formatting, vet, race tests, module verification).
Keep input bounded, controls accessible, QR destinations exact, and preserve the
privacy guarantees (no credential/session/field capture, loopback-only administration).

## Security reports

Report suspected vulnerabilities privately to
[security@blacksight.com](mailto:security@blacksight.com). Keep sensitive details out
of public issues and pull requests. See [SECURITY.md](SECURITY.md).
