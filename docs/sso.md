# Single sign-on

People can sign in through Authentik, Keycloak, Google, GitLab, Microsoft Entra ID, any other OpenID Connect provider,
and GitHub. SAML and SCIM are not supported.

## Add a service

Only a platform administrator can do it.

1. In the panel open **Sign-in services**. The page shows the redirect addresses, which look like
   `https://vpn.example.com/v1/sso/callback`.
2. Register an application (a web application with a secret) with the service and allow all these addresses there.
3. Choose the service in the panel and enter the issuer, the client ID and the client secret. Sitka checks the issuer at once.
4. Add people in **Members** by the email they have in that service, or let [groups of the service](#groups-of-the-service)
   decide.

| Service | Issuer |
|---|---|
| Google | `https://accounts.google.com` |
| GitHub | `https://github.com`, or the address of your GitHub Enterprise Server |
| GitLab | `https://gitlab.com`, or the address of your GitLab |
| Authentik | `https://AUTHENTIK/application/o/APPLICATION/` |
| Keycloak | `https://KEYCLOAK/realms/REALM` |
| Entra ID | `https://login.microsoftonline.com/TENANT-ID/v2.0` |

The application needs the scopes `openid email profile`; for GitHub it is an OAuth app.

In Authentik the provider must allow the grant type `authorization_code`. A provider created through Terraform or the API
may have an empty `grant_types` list, and then Authentik answers every sign-in with "The request is otherwise malformed".

## Unverified addresses

The first sign-in finds the account by email, so Sitka accepts only addresses that the service has confirmed. Authentik
by default, and Entra ID, do not say that an address is confirmed, and people see that their email is not accepted.
**Trust unverified addresses** solves it. Turn it on only if people cannot change their own address in that service,
otherwise somebody could enter the address of a colleague and get their account.

Later sign-ins use the permanent identifier in the service, so a changed email does not matter.

## How long devices stay signed in

After a sign-in through a service a device stays signed in for 90 days. **Sign in again after** makes it shorter, from
1 day.

With **Check devices every hour** Sitka also asks the service about each device and disconnects it when the service refuses.
If the service does not answer, devices stay connected. Without the check, a person who was blocked there stays connected
until the next sign-in. To disconnect somebody at once, use **Sign out** or **Disable** in **Users**.

The check needs a refresh token:

- Authentik: add the scope mapping `offline_access` to the provider and allow the grant type `refresh_token`.
- Keycloak: the client scope `offline_access` must be allowed for the client. It is by default.
- Google shows its consent page at every sign-in then.
- GitHub cannot be checked.

If a service gives no refresh token, the sign-in works, and `docker compose logs api-public` says that the device will not
be checked. Devices that signed in before the check was turned on are checked after their next sign-in.
A person with a password of Sitka can still sign in with it.

A new value applies from the next sign-in of each device. Sign-ins with a password of Sitka always last 90 days.

## Groups of the service

In **Groups of services** a platform administrator says what a group at the service means in Sitka: membership in an
organization, the role `admin` there, or a group of that organization, which gives networks.

- The service decides about everything that a rule names. At every sign-in, and at every check of devices, people get it or
  lose it, even if somebody has changed it by hand. Everything else stays as it is.
- Owners are never appointed or changed.
- A person who leaves all groups loses the groups and the role, but stays a member, without the networks of those groups.
- Turn on **Check devices every hour**, otherwise a change at the service has no effect until the next sign-in.
- Two services cannot manage the same group or the role `admin` of the same organization.

**Create accounts for new people** lets in people who were not added in **Members**, if they are in a group from the rules. A
person without such a group sees "There is no account for your email address".

Sitka reads the claim `groups`:

- Authentik sends it with the scope `profile`, with names of groups.
- Keycloak needs a mapper **Group Membership** with the claim name `groups`. With **Full group path** names look like `/Admins`.
- Entra ID sends identifiers of groups instead of names, and only after the claim is added in **Token configuration**. For people in
  more than 200 groups it sends none, and Sitka leaves their groups as they are.
- Google and GitHub do not send groups.

## The admin panel through SSO

Set `ADMIN_URL` to all addresses where you open the panel, for example
`http://localhost:8421,http://10.255.0.1`, and allow the redirect addresses for them too. The panel still asks for a
two-factor code of Sitka.

To use a separate application with a stricter policy for the panel, add the service twice, under two names, and choose **Shown in**: one
for the app, the other for the admin panel. Each application then needs only the redirect address of its own place. The
account page belongs to the app.

## Messages

| Message | What to do |
|---|---|
| There is no account for your email address | Add the person in **Members** with exactly this email, or check their groups at the service |
| Your account is linked to a different identity | The person signed in before with another account of the same service. They should use that one |
| The sign-in service refused or did not answer | See `docker compose logs api-public`: most often a wrong secret or a redirect address that is not allowed |
| This account does not manage any organization | The person is a `member` and cannot open the panel |
| This sign-in has expired | Start again: there are 10 minutes for it |
