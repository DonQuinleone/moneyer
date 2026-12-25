# Single sign-on and directories

Local accounts, OpenID Connect (OIDC) and SCIM can be used together. Everything here is under **Administration**, and can also be set in [the settings file or the environment](settings.md).

## OpenID Connect

Works with any provider that has a discovery document. The redirect address is your public address followed by `/auth/callback`.

In Authentik:

1. Make a provider of type **OAuth2/OpenID**, with a confidential client.
2. Set the redirect URI, strict, to `https://coins.example.com/auth/callback`.
3. Choose a signing key.
4. Make an application with the slug `moneyer` that uses the provider.

In Moneyer, under **Administration**, **Single sign-on**:

| Setting | Value |
|---------|-------|
| Issuer address | `https://auth.example.com/application/o/moneyer/`, with the slash at the end |
| Client ID and secret | From the provider |
| Required group | People outside this group are refused. Leave it empty to let in anyone the provider lets through |
| Administrators group | Members are administrators, decided again at each sign-in. Local accounts are not affected |
| Create an account on first sign-in | Off: only people who already have an account, or whom the directory has added, may sign in |

An account made with a password is never matched to a provider by name or e-mail, as that would let the provider take it over. Its owner connects the two under **Settings**, **Account**.

To allow single sign-on only, turn off **Sign in with a password** once you have signed in as an administrator that way.

## SCIM

A directory can add, change, deactivate and remove people and groups. The address is your public address followed by `/scim/v2`.

Make a token under **Administration**, **Directory**. It is shown once.

In Authentik:

1. Make a provider of type **SCIM** with that address and token.
2. Add it to the `moneyer` application as a backchannel provider.

Authentik sends everyone it knows unless you limit the provider to a group or bind the application to one.

What to expect:

- Somebody deactivated in the directory is signed out as soon as the directory says so, and cannot sign in again.
- Authentik can take a minute or so to send the first people after you make the provider.
- Removing somebody from the directory deactivates them. An administrator can then delete the account and its collections.
- SCIM and OIDC meet on the user ID, which Authentik sends as both the SCIM external ID and the OIDC subject. Leave the provider's subject mode on its default, the hashed user ID.
- With other providers that use different IDs, a verified e-mail address links the two the first time.
- A directory does not take over a local account with the same username. An administrator hands one over with **Let the directory manage this account**.
- Collections can be shared with groups from the directory.
