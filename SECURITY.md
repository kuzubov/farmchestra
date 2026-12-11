# Security policy

## Supported versions

Security fixes go into the latest release. Please update to it before reporting.

## Reporting a vulnerability

Please do **not** open a public issue. Report it privately on GitHub:
**[Report a vulnerability](https://github.com/kuzubov/farmchestra/security/advisories/new)**
(Security tab of the repository, "Report a vulnerability"). Only the maintainer sees it.

Include what you found, how to reproduce it, the Farmchestra version and, if you can, a suggested fix.
You will get an answer within 7 days. Once fixed, the advisory is published with credit to you unless you
prefer otherwise.

## Scope and design

Farmchestra is built for a trusted local network (a workshop or office LAN):

- It never connects to the internet and does not need to be reachable from it. **Do not expose the
  Farmchestra server to the internet** (no port forwarding); use a VPN to reach it from outside.
- The web pages and API have no login: everyone on the local network who can open the page can operate
  the farm. Stopping the server (`POST /api/server/stop`) is accepted only from the computer it runs on.
- Printer access codes are stored in the database in the data folder; keep that folder private and
  include it only in backups you trust.

Reports that matter most: ways to reach files outside the data folder, to run programs on the server
computer, to read stored access codes over the network, or anything that makes the server talk to the
internet.
