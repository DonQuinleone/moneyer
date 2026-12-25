# Settings

## Your own

Everything under **Settings** is yours alone: theme, colours, text size, typeface, spacing, how coins are drawn, table columns, filters, form sections, the webcam and the shortcuts. Appearance changes show at once and are kept when you save.

They live in `config/users/<username>.toml`:

```toml
[appearance]
palette = "baize"
scheme = "dark"
text_size = 150

[coins]
captions = ["year", "grade"]

[keyboard]
camera = "i"
```

Only what you have changed is in the file. Edit it by hand if you like: Moneyer reads it again when it changes. Saving from the app writes the file afresh, without any comments you added. A value it cannot use is ignored.

**Settings**, **Backup** downloads the file and restores it. A Moneyer backup of a collection you own includes it too.

To draw coins at their real size, choose **Actual size** under **Coins** and adjust **Screen calibration** until the ruler on that page measures 5 cm.

## The installation's

Administrators have **Administration**, kept in `config/moneyer.toml`. An environment variable wins over the file, and is shown as fixed. Its name is `MONEYER_` and the key in capitals with an underscore for the dot. Add `_FILE` to read the value from a file.

| Key | Default | |
|-----|---------|---|
| `server.url` | `http://localhost:8080` | Public address. Needs a restart |
| `server.listen` | `127.0.0.1:8080` | `:8080` in the container. Needs a restart |
| `server.database` | SQLite in the data folder | [Addresses](install.md#database). Needs a restart |
| `server.trust_proxy` | `false` | [When to turn it on](install.md#reverse-proxy) |
| `accounts.local` | `true` | Sign in with a password |
| `accounts.session_days` | `30` | |
| `oidc.name` | `single sign-on` | Name on the button |
| `oidc.issuer`, `oidc.client_id`, `oidc.client_secret` | | [Single sign-on](sign-on.md) |
| `oidc.scopes` | `openid profile email` | |
| `oidc.create` | `true` | Create an account on first sign-in |
| `oidc.groups_claim` | `groups` | |
| `oidc.required_group`, `oidc.admin_group` | | |
| `numista.key` | | A key for everyone |
| `numista.address` | `https://api.numista.com/v3` | |
| `claude.key` | | A key for everyone |
| `claude.monthly` | `200` | How many coins each person may read in a month with the key for everyone. `0` is no limit |
| `claude.address` | `https://api.anthropic.com` | |
| `claude.model` | `claude-opus-5-6` | |
| `claude.effort` | `medium` | `low`, `medium` or `high` |
| `limits.photo_mb` | `25` | |
| `limits.import_mb` | `2048` | |
| `limits.bin_days` | `30` | How long deleted coins can be brought back |

The data folder is `data`, or `MONEYER_DATA`, or the `-data` flag. It is `/data` in the container.

## API keys and what they cost

Moneyer works without either key. Each person can enter their own under **Settings**, **Services**, or an administrator can enter one for everyone. The page counts this month's requests. A personal key goes to whatever API address the installation is set to.

| Service | Used for | Cost |
|---------|----------|------|
| [Numista](https://en.numista.com/api/) | Look-up and auto-fill | Free, up to 2,000 requests a month |
| [Claude](https://platform.claude.com) | Reading a coin from photographs | Paid by use: about 2 to 3 US cents a coin with the default model at December 2026 prices |

Reading one coin uses one Claude request and up to about ten Numista requests. Numista's terms cover a private collection. Ask Numista before sharing its text with others.

Claude Opus 5.6 needs an Anthropic organisation that keeps data for 30 days. With zero data retention, choose another model.
