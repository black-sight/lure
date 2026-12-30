# Security Policy

## Supported versions

| Version | Supported |
| ------- | --------- |
| 1.0.x   | ✅        |
| < 1.0   | ❌        |

Security fixes are provided for the latest released version of Blacksight Lure.

## Reporting a vulnerability

Please report security vulnerabilities **privately** to
**security@blacksight.com**.

- Do not open a public GitHub issue or pull request for a security vulnerability.
- Where possible, include a description, the affected version or commit, and the
  steps to reproduce.
- We will acknowledge your report and coordinate with you on a fix and on
  responsible disclosure.

## Scope and handling

Blacksight Lure runs phishing-simulation campaigns for authorized security-awareness
testing. By design its administrator dashboard binds to loopback only, and campaigns
record fixed interaction events without reading, storing, or logging submitted field
values, passwords, or session material.

When sending a report, please do not include real participant data, live credentials,
or the contents of a private `admin.token` / `smtp.key` file.
