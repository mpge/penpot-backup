#!/bin/sh
# Backs up a real database, then restores it somewhere new and compares.
set -eu
cd "$(dirname "$0")"
export MSYS_NO_PATHCONV=1
dc() { docker compose "$@"; }
inside() { dc run --rm --no-deps -T --entrypoint sh backup -ec "$1"; }

dc down -v >/dev/null 2>&1 || true
rm -rf tmp
mkdir -p tmp/keys tmp/secrets tmp/assets/ab tmp/certs
[ "${KEEP_RUNNING:-}" = 1 ] || trap 'dc down -v >/dev/null 2>&1' EXIT

ssh-keygen -q -t ed25519 -N '' -f tmp/keys/client
cp tmp/keys/client tmp/secrets/sftp-key
printf %s 'e2e-penpot-token' >tmp/secrets/penpot-token
printf %s 'e2e:pass\word' >tmp/secrets/db-password
printf %s 'e2e passphrase for archives' >tmp/secrets/passphrase
printf %s 'e2e panel password' >tmp/secrets/panel-password
printf %s 'image bytes' >tmp/assets/ab/cdef
printf %s 'e2e-secret-key' >tmp/secrets/s3-secret
docker run --rm -v "$PWD/tmp/certs:/certs" alpine:3.22 sh -ec 'apk add -q openssl; openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=s3 -addext subjectAltName=DNS:s3 -keyout /certs/rustfs_key.pem -out /certs/rustfs_cert.pem 2>/dev/null; cp /certs/rustfs_cert.pem /certs/public.crt; chmod 755 /certs; chmod 644 /certs/*'
chmod -R a+rX tmp/secrets tmp/assets

dc up -d --wait postgres penpot sftp
docker build -q -t penpot-backup-e2e ..
dc up -d s3
dc run --rm --no-deps -T -v "$PWD/tmp/secrets:/new" --user root --entrypoint sh backup -ec 'penpot-backup keygen /new/signing-key; chmod a+r /new/signing-key' | sed -n 's/^VERIFY_KEY=//p' | tr -d '\r' >tmp/verify-key
test -s tmp/verify-key
s3() { dc exec -T penpot go run ./e2e/s3check "$@" | tr -d '
'; }
for _ in $(seq 30); do
    dc exec -T penpot go run ./e2e/s3check make 2>/dev/null && break
    sleep 1
done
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

echo "== the S3 copy matches and cannot be deleted"
archive=$(inside 'basename /data/backups/*.age' | tr -d '\r')
test "$here" = "$(s3 sum "penpot/$archive")"
test -n "$(s3 sum "penpot/$archive.sig")"
dc exec -T penpot go run ./e2e/s3check locked "penpot/$archive"

echo "== a replaced archive is refused"
inside "plain=${archive%.age}"'
  cd /tmp && printf x >database.dump && tar czf "$plain" database.dump
  if penpot-backup extract "$plain" /tmp/out; then exit 1; fi
  test ! -e /tmp/out'

echo "== Git has the design"
inside 'git --git-dir=/data/remote.git ls-tree -r --name-only main' | grep 'designs/team/site/home--.*/files/a.json'

echo "== restore"
inside "VERIFY_KEY=$(cat tmp/verify-key) sh -eu /restore.sh"

echo "== panel"
dc up -d --no-deps backup
for _ in $(seq 30); do
    curl -sf localhost:18090/healthz >/dev/null && break
    sleep 1
done
test "$(curl -s -o /dev/null -w '%{http_code}' localhost:18090/api/status)" = 401
curl -sf -H 'Authorization: Bearer e2e panel password' localhost:18090/api/status | grep -q '"download":true'
echo "all passed"
