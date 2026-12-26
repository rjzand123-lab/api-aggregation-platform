set -eu
uname -a
export GOMAXPROCS=2
ret=0
for t in internal/*/linux.test internal/*/*/linux.test; do
 d=$(dirname "$t")
 chmod +x "$t"
 echo "== $d =="
 rc=0
 (cd "$d" && ./linux.test -test.v -test.timeout 5m) >"$d/result" 2>&1 || rc=$?
 grep -F "49.6 万字符耗时" "$d/result" || true
 if [ "$rc" -ne 0 ]; then
   ret=1
   grep -B 4 -E 'FAIL:|panic:|fatal error:' "$d/result" | head -60 || true
   tail -4 "$d/result"
 fi
 awk '/--- PASS:/{p++} /--- SKIP:/{s++} /--- FAIL:/{f++} END{printf "passed=%d skipped=%d failed=%d\n",p,s,f}' "$d/result"
done
awk '/--- PASS:/{p++} /--- SKIP:/{s++} /--- FAIL:/{f++} END{printf "TOTAL passed=%d skipped=%d failed=%d\n",p,s,f}' internal/*/result internal/*/*/result
exit "$ret"
