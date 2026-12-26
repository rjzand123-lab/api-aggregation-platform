"""Compare repeated benchmark medians from the same host and toolchain."""
from pathlib import Path
import json, re, statistics, sys
mode, raw, reference = sys.argv[1:]
if mode not in ('record','compare'):
    raise SystemExit('record|compare INPUT BASELINE')
s = Path(raw).read_text(encoding='utf-8-sig')
rows = {}
for name, ns in re.findall(r'^(Benchmark\S+)\s+\d+\s+([0-9.]+) ns/op', s, re.M):
    rows.setdefault(name, []).append(float(ns))
if not rows or any(len(v) < 5 for v in rows.values()):
    raise SystemExit('need five samples per benchmark')
medians = {k:statistics.median(v) for k,v in rows.items()}
platform = re.findall(r'^(?:goos|goarch|cpu): .+$',s,re.M)
if not platform:
    raise SystemExit('missing platform identity')
if mode == 'record':
    with open(reference, 'x', encoding='utf-8') as f:
        json.dump(dict(platform=platform,ns_op=medians,regression=0.25), f, indent=2)
        f.write('\n')
else:
    base = json.loads(Path(reference).read_text())
    if base['platform'] != platform or set(medians) != set(base['ns_op']):
        raise SystemExit('incompatible environment or sample set')
    failed = False
    for k,v in medians.items():
        ratio = v / base['ns_op'][k]
        print(k, v, 'ns/op', format(ratio, '.3f'))
        failed |= ratio > 1 + base['regression']
    sys.exit(int(failed))
