# Deploying

Valet is one static binary and one SQLite file. Anywhere that can keep a file
between restarts can host it. Run **one** instance per database: SQLite on
a single volume must not be scaled horizontally.

## Docker

```bash
docker run -d --name valet -p 8080:8080 \
  -e VALET_TOKEN=$(openssl rand -hex 32) \
  -v valet-data:/data \
  ghcr.io/jackiabishop/valet-mcp:latest
```

The image runs `valet --db /data/valet.db --http :8080`.

## Fly.io

[`deploy/fly.toml`](../deploy/fly.toml) runs one small machine with a
persistent volume, and stops it when idle.

```bash
cp deploy/fly.toml fly.toml            # then set a unique app name in it
fly apps create <app>
fly volumes create valet_data --region lhr --size 1 -a <app>
fly secrets set VALET_TOKEN=$(openssl rand -hex 32) -a <app>
fly deploy --ha=false
```

To start from an existing database, copy it onto the volume and restore it:

```bash
fly ssh sftp put valet.db /data/restore.db -a <app>
fly ssh console -a <app> -C "/valet --restore /data/restore.db --db /data/valet.db --force"
fly apps restart <app>
```

`GET /healthz` checks the process and the database without revealing
anything about the wardrobe.

## Backups

```bash
valet --db valet.db --backup backups/valet-$(date +%F).db   # consistent while running
valet export --db valet.db > valet-$(date +%F).json          # readable, re-importable
scripts/backup-fly.sh <app> backups/                         # pull a backup from Fly
```

Wear history cannot be rebuilt from anything else. Schedule one of these.
