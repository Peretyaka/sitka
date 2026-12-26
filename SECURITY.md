# Security

Please report vulnerabilities privately: open the
[Security tab](https://github.com/Peretyaka/sitka/security/advisories/new) and choose **Report a vulnerability**.
Do not open a public issue. Describe the version or commit, the steps and what an attacker gains.

Sitka is at an early stage: only the latest commit on `main` gets fixes, and there has been no independent audit.

## Known limits

- An outsider who knows an email address can block password sign-in to that account for 15 minutes by failing
  on purpose. SSO is not affected.
- Devices trust the server to tell them which public keys belong to a network. A compromised server could add
  a device of its own.
- A node that is a gateway to a subnet, to the internet or for plain WireGuard devices sees that traffic decrypted.
