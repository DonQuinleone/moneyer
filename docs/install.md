# Install

## Container

The image builds on amd64 and arm64, and builds one from the other without emulation:

```bash
docker build -t moneyer .
```

A `compose.yaml` to go with it:

```yaml
services:
  moneyer:
    image: moneyer
    restart: unless-stopped
    read_only: true
    cap_drop: [ALL]
    security_opt: [no-new-privileges:true]
    tmpfs: [/tmp]
    environment:
      MONEYER_SERVER_URL: https://coins.example.com
      MONEYER_SERVER_TRUST_PROXY: "true"
    volumes:
      - data:/data
    ports:
      - 127.0.0.1:8080:8080

volumes:
  data:
```

Then:

```bash
docker compose up -d
```

```bash
docker compose logs moneyer
```

The log shows an address ending in `/setup?code=…`. Open it to make the first account, which is an administrator. The address stops working once it has been used.

`MONEYER_SERVER_URL` must be the address people type. Sign-in, cookies and the webcam depend on it. Browsers only allow the webcam over HTTPS or on `localhost`.

The container runs as user 65532. If you use a folder on the host instead of a volume, make it theirs:

```bash
sudo chown 65532:65532 ./data
```

## Reverse proxy

Any proxy that ends TLS and passes the `Host` header will do. Set `MONEYER_SERVER_TRUST_PROXY` to `true` only when every request comes through the proxy: it makes Moneyer believe the last address in `X-Forwarded-For`, which it uses to slow down password guessing.

With Traefik, drop `ports` and add:

```yaml
    labels:
      traefik.enable: "true"
      traefik.http.routers.moneyer.rule: Host(`coins.example.com`)
      traefik.http.routers.moneyer.entrypoints: websecure
      traefik.http.services.moneyer.loadbalancer.server.port: "8080"
```

Moneyer does its own sign-in, so do not put a forward-auth middleware in front of it. SCIM and OpenID Connect would not get through.

## Database

SQLite is the default and needs nothing. To use another, make an empty database and set `MONEYER_SERVER_DATABASE`:

| Database | Address |
|----------|---------|
| SQLite | `sqlite:/data/moneyer.db` |
| PostgreSQL | `postgres://moneyer:password@db.example.com/moneyer?sslmode=verify-full` |
| MariaDB | `mariadb://moneyer:password@db.example.com/moneyer?tls=true` |

Tested with PostgreSQL 18 and MariaDB 11.4. If the server's certificate comes from your own authority, mount that authority's certificate and point `SSL_CERT_FILE` at it.

Any setting can be read from a file instead, by adding `_FILE` to the name, such as `MONEYER_SERVER_DATABASE_FILE=/run/secrets/database`.

To move between databases, export a Moneyer backup of each collection from the old one and import it into the new one.

## Backup

Everything is in the data folder:

| Path | What it holds |
|------|---------------|
| `moneyer.db` | The collections, when the database is SQLite |
| `photos/` | Photographs |
| `config/moneyer.toml` | The installation's settings |
| `config/users/` | One settings file for each person |
| `secret.key` | Encrypts saved API keys |
| `cache/`, `captures/`, `imports/` | Can be left out |

Stop Moneyer while you copy the folder, or take a snapshot of the volume, so that the database is whole. With PostgreSQL or MariaDB, dump that database as well. Without `secret.key`, saved API keys have to be entered again.

Each person can also download a backup of a collection from **Import and export**.

## Upgrade

Build or pull the new image and start it. The database is brought up to date on its own. Take a backup first: an older version cannot read a newer database.
