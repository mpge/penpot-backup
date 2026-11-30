#!/bin/sh
# Backs up a real database, then restores it somewhere new and compares.
set -eu
cd "$(dirname "$0")"
export MSYS_NO_PATHCONV=1
dc() { docker compose "$@"; }
inside() { dc run --rm --no-deps -T --entrypoint sh backup -ec "$1"; }

dc down -v >/dev/null 2>&1 || true
rm -rf tmp
mkdir -p tmp/keys tmp/secrets tmp/assets/ab
[ "${KEEP_RUNNING:-}" = 1 ] || trap 'dc down -v >/dev/null 2>&1' EXIT

ssh-keygen -q -t ed25519 -N '' -f tmp/keys/client
cp tmp/keys/client tmp/secrets/sftp-key
printf %s 'e2e-penpot-token' >tmp/secrets/penpot-token
printf %s 'e2e:pass\word' >tmp/secrets/db-password
printf %s 'e2e passphrase for archives' >tmp/secrets/passphrase
printf %s 'e2e panel password' >tmp/secrets/panel-password
printf %s 'image bytes' >tmp/assets/ab/cdef
chmod -R a+rX tmp/secrets tmp/assets

dc up -d --build --wait postgres penpot sftp
dc build -q backup
printf 'sftp %s\n' "$(cut -d' ' -f1,2 tmp/keys/host.pub)" >tmp/secrets/known_hosts
chmod a+r tmp/secrets/known_hosts
dc exec -T postgres psql -qU penpot -c "create table design (id int primary key, name text); insert into design select i, 'design ' || i from generate_series(1, 5000) i"

inside 'git init -q --bare -b main /data/remote.git'

echo "== back up"
dc run --rm --no-deps -T backup run

echo "== nothing is readable in the archive"
inside 'if grep -aq "design 42\|image bytes" /data/backups/*.age; then exit 1; fi'

echo "== the SFTP copy matches"
here=$(inside 'cd /data/backups && sha256sum -c *.sha256 >/dev/null && sha256sum *.age | cut -d" " -f1' | tr -d '\r')
there=$(dc exec -T sftp sh -ec 'cd /home/backup/penpot-backups && sha256sum *.age | cut -d" " -f1' | tr -d '\r')
test -n "$here"
test "$here" = "$there"

echo "== Git has the design"
inside 'git --git-dir=/data/remote.git ls-tree -r --name-only main' | grep 'designs/team/site/home--.*/files/a.json'

echo "== restore"
inside 'sh -eu /restore.sh'

echo "== panel"
dc up -d --no-deps backup
for _ in $(seq 30); do
    curl -sf localhost:18090/healthz >/dev/null && break
    sleep 1
done
test "$(curl -s -o /dev/null -w '%{http_code}' localhost:18090/api/status)" = 401
curl -sf -H 'Authorization: Bearer e2e panel password' localhost:18090/api/status | grep -q '"download":true'
echo "all passed"
