# Runs inside the backup container.
penpot-backup extract /data/backups/*.age /tmp/out
test "$(cat /tmp/out/assets/ab/cdef)" = "image bytes"
export PGPASSWORD="$(cat /secrets/db-password)" PGHOST=postgres PGUSER=penpot
createdb restored
pg_restore --no-owner --exit-on-error --dbname=restored /tmp/out/database.dump
q="select count(*), md5(string_agg(name, '-' order by id)) from design"
a=$(psql -Atd penpot -c "$q")
b=$(psql -Atd restored -c "$q")
test -n "$a"
test "$a" = "$b"
echo "restored rows match: $b"
