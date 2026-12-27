# Security Policy

## Supported versions

Security fixes are provided for the latest tagged release.

## Reporting a vulnerability

Please do not open a public issue for security problems. Use GitHub's private
vulnerability reporting on this repository (Security -> Report a vulnerability)
or contact the maintainer directly through GitHub.

Include:

- A description of the issue and its impact.
- Steps to reproduce or a minimal proof of concept.
- Affected version or commit.
- Any suggested mitigation.

Please allow time for confirmation and a fix before public disclosure.

## Scope

Relevant areas include path containment and symlink handling, file size and
resource limits, repository content leaking outside the configured root, and
denial-of-service behavior on untrusted repositories. The library does not make
network calls or hold credentials.
