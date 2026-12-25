# Moneyer

A web app for a coin collection. A moneyer was the person who struck the coins.

![A tray of ten coins drawn to scale, from an Athenian tetradrachm to an 1817 sovereign](docs/screenshots/tray.webp)

- A tray of coins drawn to scale with each other, or a table, with search, filters, tags, saved searches and statistics
- Sets as things in their own right: a whole Maundy set from one form, with prices for the set or for each piece
- Photographs, prices, catalogue numbers, legends, varieties, grading and provenance, in the fields OpenNumismat uses
- Import from OpenNumismat and CSV; export to both, and a full backup
- Look-up in the [Numista](https://en.numista.com) catalogue, which fills in the form
- A webcam that finds the coin, reads both faces and offers ranked matches to confirm, with spoken guidance
- Local accounts, OpenID Connect and SCIM 2.0, and sharing with chosen people or groups
- Every colour, size, typeface, column and shortcut can be changed, and is kept in a plain file

## Run it

With [Go](https://go.dev/dl/) 1.27 or later:

```bash
make run
```

The log shows an address for making the first account. The collection, photographs and settings go in `data/`.

## Documentation

- [Install](docs/install.md): container, database, reverse proxy, backup and upgrades
- [Single sign-on and directories](docs/sign-on.md): OpenID Connect and SCIM, with Authentik as the example
- [Settings](docs/settings.md): the files, the environment variables, and API keys and their costs
- [Using it](docs/using.md): sets, the webcam, import and export, sharing, and the keyboard
- [Security and privacy](docs/security.md): what is kept where, and what leaves the server

## Development

```bash
make test
```

The database tests use SQLite. Set `MONEYER_TEST_DATABASES` to the addresses of empty PostgreSQL and MariaDB databases, separated by a space, to add those.

The coins in the screenshots are in the [Cleveland Museum of Art](https://www.clevelandart.org), whose photographs of them are in the public domain (CC0). There is also a [dark one](docs/screenshots/dark.webp) and [a single coin](docs/screenshots/coin.webp).

Moneyer is free software under the [GNU Affero General Public Licence, version 3](LICENSE).
