# Security

Report vulnerabilities through [GitHub's private vulnerability reporting](https://github.com/GillMacedo/genstale/security/advisories/new), not in a public issue.

A wrong answer from `genstale` is a normal bug unless it could hide a problem that matters for security, such as generated code that drops a field used for authorization while genstale reports it up to date. If it could, report it privately. `genstale` reads files and runs `go list`; it doesn't run generators, change files or use the network.
