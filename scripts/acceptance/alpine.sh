#!/bin/sh
# Only use with the disposable Alpine snapshot launcher. Never run on a site.
set -eu
test -f ./snapshot-only && test -b /dev/vdb && grep -qw batch /proc/cmdline || exit 99
mkdir -p /usr/share/zoneinfo/Asia
cp Shanghai /usr/share/zoneinfo/Asia/Shanghai
cp Shanghai /etc/localtime
export TZ=Asia/Shanghai
date
export GOMAXPROCS=2
if ls ./apks/*.apk >/dev/null 2>&1; then
  apk --repositories-file /dev/null --no-progress add --no-network --no-cache ./apks/*.apk >/tmp/apklog || { tail /tmp/apklog; exit 10; }
else
  apk add --no-progress --no-cache bash curl redis mariadb mariadb-client >/tmp/apklog
fi
tail -1 /tmp/apklog
mariadbd --version
mkdir -p /run/mysqld /var/lib/mysql
chown mysql:mysql /run/mysqld /var/lib/mysql
mariadb-install-db --no-defaults --user=mysql --datadir=/var/lib/mysql --skip-test-db >/tmp/setup 2>&1 || { tail -20 /tmp/setup; exit 11; }
sql() { mariadb --no-defaults --protocol=SOCKET -h localhost --socket=/run/mysqld/mysqld.sock -uroot -N -B "$@"; }
mariadbd --no-defaults --user=mysql --datadir=/var/lib/mysql --socket=/run/mysqld/mysqld.sock --bind-address=127.0.0.1 --skip-name-resolve --innodb-flush-log-at-trx-commit=2 --innodb-buffer-pool-size=64M >/tmp/dblog 2>&1 &
dbpid=$!
for i in $(seq 1 40); do if sql -e "SELECT 1" >/dev/null 2>&1; then break; fi; kill -0 "$dbpid" || { tail /tmp/dblog; exit 12; }; sleep 1; done
redis-server --bind 127.0.0.1 --daemonize no --dir /tmp --save "" >/tmp/redislog 2>&1 &
redispid=$!
trap 'kill -CONT "$redispid" "$dbpid" 2>/dev/null || true; kill -TERM "$redispid" "$dbpid" 2>/dev/null || true; wait "$redispid" 2>/dev/null || true; wait "$dbpid" 2>/dev/null || true' EXIT
for i in $(seq 1 30); do if redis-cli ping 2>/dev/null | grep -q PONG; then break; fi; sleep 1; done
redis-cli ping || { tail /tmp/redislog; exit 15; }
export MYSQL_HOST=127.0.0.1 MYSQL_PORT=3306 MYSQL_USER=vm
export MYSQL_PASSWORD=$(head -c 18 /dev/urandom | base64)
sql -e "CREATE DATABASE api_worker_test; CREATE DATABASE kill_worker_test; CREATE DATABASE api_site CHARACTER SET utf8mb4; CREATE USER 'vm'@'127.0.0.1' IDENTIFIED BY '$MYSQL_PASSWORD'; GRANT ALL ON api_worker_test.* TO 'vm'@'127.0.0.1'; GRANT ALL ON kill_worker_test.* TO 'vm'@'127.0.0.1'; GRANT ALL ON api_site.* TO 'vm'@'127.0.0.1';"
sql -e "CREATE DATABASE ledger_acceptance_test; GRANT ALL ON ledger_acceptance_test.* TO 'vm'@'127.0.0.1';"
chmod +x app.test
MYSQL_DB=ledger_acceptance_test ./app.test -test.run '^TestLedgerAcceptance$' -test.v
chmod +x notifier-webhook exporter-jsonl check app.test
bash examples.sh
MYSQL_DB=api_worker_test ./app.test -test.v -test.run '^(TestWorkerRegistration|TestWorkerDB)$' -test.timeout 3m || exit 13
MYSQL_DB=api_worker_test ./app.test -test.run '^TestPlugin' -test.v
HA_TEST=1 ./app.test -test.run '^TestClusterAdmission' -test.v
chmod +x http.test
HA_TEST=1 ./http.test -test.run '^TestClusterRedis' -test.v
MYSQL_DB=api_worker_test ./http.test -test.v -test.run '^TestAdminWriteAuditDB$' -test.timeout 120s
export MYSQL_DB=kill_worker_test WORKER_CLAIM_FILE=/tmp/claimed
CRASH=1 ./app.test -test.run '^TestLinuxLeaseCrash$' -test.v >/tmp/before 2>&1 &
wpid=$!
for i in $(seq 1 60); do if test -s /tmp/claimed; then break; fi; kill -0 "$wpid" || break; sleep 0.2; done
test -s /tmp/claimed || { cat /tmp/before; exit 14; }
kill -KILL "$wpid"
krc=0; wait "$wpid" || krc=$?
echo "Killed worker exit=$krc"
test "$krc" -eq 137
sql kill_worker_test -e 'SELECT id,status,attempt,lease_until,NOW() FROM worker_runs'
./app.test -test.run '^TestLinuxLeaseCrash$' -test.v >/tmp/after 2>&1 &
restarted=$!
unset MYSQL_DB

cat >/tmp/checksite <<'END_CHECK'
set -eu
cd site
chmod 755 run.sh bin/aiapigo
addgroup -S www
adduser -D -S -G www www
chown -R www:www .
chmod 755 ..
bash -n run.sh
runsite() {
  su -s /bin/sh www -c 'echo $$ > site.pid; exec ./run.sh' >"$1" 2>&1 &
  parent=$!
  for i in $(seq 1 100); do
    if curl -fs --max-time 4 http://127.0.0.1:23188/healthz -o health; then break; fi
    kill -0 "$parent" || { tail -22 "$1"; exit 20; }
    sleep 1
  done
  curl -fsS --max-time 5 http://127.0.0.1:23188/healthz | head -c 650
  echo
  pid=$(cat site.pid)
  test -d "/proc/$pid"
   grep -q "aiapigo" /proc/$pid/comm
  echo "pid=$pid $(readlink /proc/$pid/exe)"
}
runsite freshlog
grep -q '"mode":"install"' health
curl -fsS -o page http://127.0.0.1:23188/install
test -s page
test -s yqapi/worker.html
test -s static/js/admin-worker.js
test -s static/css/admin-worker.css
echo 'Installer and worker assets OK'
timeout 8 ./run.sh >collision 2>&1 && exit 21
grep '端口.*已被占用' collision
kill -TERM "$pid"
wait "$parent" || true
mkdir -p common .keys
umask 077
printf '{"db":{"host":"127.0.0.1","user":"vm","pass":"%s","name":"api_site"},"redis":{"host":"127.0.0.1","port":6379,"prefix":"vm:"},"timezone":"Asia/Shanghai"}' "$MYSQL_PASSWORD" >common/config.json
head -c 32 /dev/urandom >.keys/enc.key
chown -R www:www .keys common
su -s /bin/sh www -c 'exec ./bin/aiapigo -root "$PWD" -install' >/tmp/installer 2>&1 || { tail -10 /tmp/installer | grep -v -i -E 'password|密码'; exit 22; }
echo 'CLI installed'
runsite installedlog
sleep 3
curl -fsS http://127.0.0.1:23188/readyz
curl -fSs -o /tmp/act http://127.0.0.1:23188/healthz
sql api_site -e "SELECT COUNT(*) FROM worker_jobs"
test "$(sql api_site -e 'SELECT COUNT(*) FROM worker_jobs')" = "40"
for n in $(seq 1 16); do
   [ "$(sql api_site -e "SELECT COUNT(*) FROM worker_runs WHERE status='running'")" -eq 0 ] && [ "$(sql api_site -e "SELECT COUNT(*) FROM worker_runs WHERE status='succeeded'")" -ge 31 ] && break
   sleep 1
done
sql api_site -e "SELECT COUNT(*) AS jobs FROM worker_jobs; SELECT status,COUNT(*) FROM worker_runs GROUP BY status; SELECT job_code,error_code,LEFT(error_summary,150) FROM worker_runs WHERE error_code<>'' LIMIT 6"
test "$(sql api_site -e "SELECT COUNT(*) FROM worker_runs WHERE status='succeeded'")" -gt 0
stat -c '%n %U:%G %a' run.sh bin/aiapigo
test "$(stat -c '%U:%G:%a' run.sh)" = 'www:www:755'
test "$(stat -c '%U:%G:%a' bin/aiapigo)" = 'www:www:755'
kill -TERM "$pid"
wait "$parent"
echo 'Site shutdown OK'
sql api_site -e 'SELECT status,COUNT(*) FROM worker_runs GROUP BY status'
test "$(sql api_site -e "SELECT count(*) FROM worker_runs WHERE status='dead'")" -eq 0
echo "starting roll and restore"
cd ..
export MYSQL_CNF=/tmp/root.cnf BACKUP_DIR=/tmp/dumps MYSQL_DB=api_site RESTORE_DB=vm_restore
unset MYSQL_HOST MYSQL_PORT MYSQL_PASSWORD MYSQL_USER
printf '[client]\nprotocol=socket\nuser=root\nsocket=/run/mysqld/mysqld.sock\n' > "$MYSQL_CNF"
sql -e 'CREATE DATABASE vm_restore'
start=$(date +%s)
snapshot=$(bash scripts/backup-mysql.sh)
bash scripts/restore-mysql.sh "$snapshot"
test "$(sql vm_restore -e 'SELECT COUNT(*) FROM worker_jobs')" = "$(sql api_site -e 'SELECT COUNT(*) FROM worker_jobs')"
test "$(sql vm_restore -e 'SELECT COUNT(*) FROM worker_attempts')" = "$(sql api_site -e 'SELECT COUNT(*) FROM worker_attempts')"
echo "backup + restore seconds $(($(date +%s)-start))"
SITE_ROOT="$PWD/site" KEY_BACKUP_DIR=/tmp/private bash scripts/backup-keys.sh
cd site
node(){
 local role=$1 port=$2
 su -s /bin/sh www -c "echo \$\$ > pid.$port; exec ./bin/aiapigo -root '$PWD' -mode $role -addr 127.0.0.1:$port -node-id node-$port" >"node.$port" 2>&1 &
}
ready(){
 for _ in $(seq 1 60); do
 if curl -fs --max-time 2 "http://127.0.0.1:$1/readyz" >/tmp/r;then cat /tmp/r;echo;return 0;fi
 sleep 1
 done
 tail -10 "node.$1";return 1
}
node worker 24100
node api 24101
node api 24102
ready 24101
ready 24102
if curl -fs http://127.0.0.1:24100/healthz;then exit 48; fi
kill -0 "$(cat pid.24100)"
curl -fsS -c cookies 'http://127.0.0.1:24101/api/admin?route=csrf' >csrfA
curl -fsS -b cookies 'http://127.0.0.1:24102/api/admin?route=csrf' >csrfB
test -s csrfA
grep -q 'token' csrfA
cmp csrfA csrfB
echo 'shared csrf passed'
kill -TERM "$(cat pid.24101)"
sleep 3
ready 24102
node api 24101
ready 24101
curl -fsS -b cookies 'http://127.0.0.1:24101/api/admin?route=csrf' >csrfC
cmp csrfA csrfC
echo 'rolling restart passed'
node worker 24103
node api 24104
ready 24104
kill -0 "$(cat pid.24103)"
kill -TERM "$(cat pid.24100)"
sleep 3
ready 24104
echo '3 API, 2 Worker and worker failover passed'
chmod +x ../probes.test
AIAPIGO_SNAPSHOT_TEST=1 ../probes.test -test.v -test.timeout 60s
for service in redis db; do
 if [ "$service" = redis ]; then dep=$redispid; else dep=$dbpid; fi
 kill -STOP "$dep"
 code=$(curl -s --max-time 22 -o /dev/null -w '%{http_code}' http://127.0.0.1:24101/readyz || true)
 live=$(curl -s --max-time 5 -o /dev/null -w '%{http_code}' http://127.0.0.1:24101/healthz || true)
 kill -CONT "$dep"
 echo "$service pause: ready=$code live=$live"
 test "$code" = 503 && test "$live" = 200 || exit 59
 ready 24101
done
for n in 24101 24102 24103 24104; do kill -TERM "$(cat pid.$n)";done
sleep 3
END_CHECK
chmod +x /tmp/checksite
sitecode=0
( set -eu; . /tmp/checksite ) > /tmp/siteoutput 2>&1 &
sitechild=$!
wait "$sitechild" || sitecode=$?
cat /tmp/siteoutput
kill -CONT "$redispid" "$dbpid" || true
if [ "$sitecode" -ne 0 ]; then for log in site/freshlog site/collision site/installedlog; do if [ -f "$log" ]; then tail -12 "$log"; fi; done; fi
dbret=0; wait "$restarted" || dbret=$?
cat /tmp/after
sql kill_worker_test -e 'SELECT id,status,attempt,reclaim_count FROM worker_runs; SELECT run_id,attempt,error_code FROM worker_attempts ORDER BY attempt'
test "$dbret" = 0 || exit 31
test "$(sql kill_worker_test -e 'SELECT count(*) FROM worker_runs')" = "1"
test "$(sql kill_worker_test -e 'SELECT count(*) FROM worker_attempts')" = "2"
kill -TERM "$dbpid" "$redispid"
wait "$dbpid"
wait "$redispid"
trap - EXIT
echo "Site exit=$sitecode"
exit "$sitecode"
