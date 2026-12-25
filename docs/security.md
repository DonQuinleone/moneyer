# Security and privacy

## What leaves the server

| To | What | When |
|----|------|------|
| Anthropic | The one or two photographs being read, without their location and other metadata | You use **Identify a coin** |
| Numista | Search words and catalogue numbers | You look up or identify a coin |
| Your identity provider | The usual sign-in exchange | You use single sign-on |

Anthropic deletes what it is sent through its API within 30 days by default, and does not train on it without permission. Moneyer has no analytics and loads no fonts, scripts or pictures from elsewhere. Numista's pictures are fetched by the server, so Numista does not see your browser.

## What is kept, and how

- Passwords are hashed with Argon2id. After 8 wrong passwords for a name, or 40 altogether, from one address, sign-in from there waits 15 minutes.
- Session cookies are `HttpOnly` and `SameSite`, and `Secure` over HTTPS. Only their hashes are in the database, as with directory tokens.
- API keys are encrypted with `secret.key` and are never shown again. Keys set by an administrator are in `config/moneyer.toml` in plain text, readable only by the user Moneyer runs as.
- Photographs lose their location and other metadata when they are uploaded.
- Photographs from the webcam that you never confirm are deleted after a day.

## Who can do what

- A collection is visible to its owner and the people and groups it is shared with. Administrators do not see other people's collections in the app. They can still get to them if they choose, by resetting a password, joining a group or reading the server's files, so make administrators only of people you trust with everything.
- An account made with a password is never taken over by a provider or a directory.
- Deactivating somebody ends their sessions at once.
- The required and administrators groups are checked when somebody signs in. Taking them out of a group takes effect at their next sign-in, or at once if you deactivate them, which SCIM does when the directory does. For a shorter wait, lower **Stay signed in for**.
- A directory token keeps working until it is deleted, whoever made it.
