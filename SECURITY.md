# Security policy

## Reporting a vulnerability

Please report security issues privately, not in a public issue or pull request.

Use GitHub's private reporting: open the repository's **Security** tab and choose **Report a vulnerability**, or go straight to <https://github.com/garybowers/bootimus/security/advisories/new>. The report is visible only to the maintainers.

A useful report includes the affected version, what an attacker needs (for example a read-only account), the steps to reproduce it and what it exposes.

Once a fix is released, the issue is published as a security advisory that credits the reporter unless they ask otherwise.

## Supported versions

Fixes are made on `main` and shipped in the next release. Only the latest release is supported, so please check that an issue still reproduces there before reporting it.

## Scope

Bootimus is built to run on a trusted provisioning network: PXE clients fetch their boot files over DHCP, TFTP and the boot HTTP port without logging in. Reports about the admin interface, [authentication](docs/en/authentication.md), access levels and the API are in scope, as is anything that lets a boot client reach data it should not.
