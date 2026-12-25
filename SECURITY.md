# Security policy

## Supported versions

The latest release tag and `main` receive security fixes.

## Reporting a vulnerability

Report vulnerabilities privately, through <https://github.com/GeorgeIpsum/nazr/security/advisories/new> ("Report a vulnerability" on the Security tab). Do not open a public issue or pull request for a vulnerability.

## What to expect

- Acknowledgement within 7 days. The project has one maintainer.
- Fixes ship in a new release. The reporter is credited unless they decline.

## Scope

In scope: `apps/api`, `packages/thumbmark`, `packages/widget`, `deploy/`, the published container image and the release workflow.

Out of scope:

- Ways to evade or spoof fingerprinting that do not cross a security boundary. Report those as ordinary issues.
- Findings that need a deployment configured against `docs/configuration.md`.

## Verifying a release

Images of releases after v0.1.0 carry a build provenance attestation. v0.1.0 predates attestations. To verify one:

```bash
gh attestation verify oci://ghcr.io/georgeipsum/nazr:<tag> --repo GeorgeIpsum/nazr
```
