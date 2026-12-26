#!/usr/bin/env bash
# Read-only soak collector for a monitored local process, one CSV row per sample.
set -euo pipefail
: "${API_PID:?}" "${REPORT:?}"
[[ $API_PID =~ ^[1-9][0-9]*$ && ! -e $REPORT ]]
seconds=${DURATION_SECONDS:-259200}
step=${SAMPLE_SECONDS:-60}
[[ $seconds =~ ^[1-9][0-9]*$ && $step =~ ^[1-9][0-9]*$ ]]
umask 077
echo 'utc,rss_kib,threads,fds,ready,latency_s' >"$REPORT"
finish=$((SECONDS+seconds))
bad=0
while ((SECONDS<finish)); do
  [[ -r /proc/$API_PID/status ]] || exit 3
  read -r rss threads < <(awk '/VmRSS:/{r=$2} /Threads:/{t=$2} END{print r,t}' "/proc/$API_PID/status")
  fds=$(find "/proc/$API_PID/fd" -maxdepth 1 -type l | wc -l)
  sample=$(curl --max-time 5 -sS -o /dev/null -w '%{response_code},%{time_total}' "http://127.0.0.1:${PORT:-23188}/readyz" || true)
  [[ $sample = 200,* ]] || bad=1
  echo "$(date -u +%FT%TZ),$rss,$threads,$fds,$sample" >>"$REPORT"
  sleep "$step"
done
exit "$bad"
