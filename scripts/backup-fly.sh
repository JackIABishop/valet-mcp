#!/bin/sh
set -eu

if [ "$#" -ne 2 ]; then
  echo "usage: $0 fly-app-name /path/to/off-machine-backups" >&2
  exit 2
fi

app=$1
backup_dir=$2

if ! command -v fly >/dev/null 2>&1; then
  echo "flyctl is required" >&2
  exit 1
fi
if ! command -v sqlite3 >/dev/null 2>&1; then
  echo "sqlite3 is required to verify the downloaded backup" >&2
  exit 1
fi

mkdir -p "$backup_dir"
stamp=$(date -u +%Y%m%dT%H%M%SZ)
temporary="$backup_dir/.valet-$stamp.tmp.db"
destination="$backup_dir/valet-$stamp.db"
remote=/data/valet-transfer.db
trap 'rm -f "$temporary"' EXIT HUP INT TERM

# The binary uses SQLite's online backup API (the same mechanism as .backup),
# then SFTP puts the resulting database somewhere outside Fly's volume.
fly ssh console --pty=false -a "$app" -C "/valet --db /data/valet.db --backup $remote"
fly ssh sftp get -a "$app" "$remote" "$temporary"

integrity=$(sqlite3 "$temporary" "PRAGMA integrity_check;")
if [ "$integrity" != "ok" ]; then
  echo "downloaded backup failed integrity check: $integrity" >&2
  exit 1
fi

chmod 600 "$temporary"
mv "$temporary" "$destination"
trap - EXIT HUP INT TERM
echo "$destination"
