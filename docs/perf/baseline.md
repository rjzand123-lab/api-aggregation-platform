# 本机微基准

2026-12-26 在 Windows amd64、Core i9-12900H 上采样。仅覆盖 SkeletonScan，不能外推 Linux 原生吞吐量或线上延迟。首轮中位数 5,925,842 ns/op，复测 6,287,534 ns/op，增加 6.1%。优化后五次中位数为 1,660,965 ns/op，约为首轮的 28%。本项回归预警线为耗时增加 25%。

- [首轮五次](runs/baseline-windows.txt) · [第二轮五次](runs/candidate-windows.txt) · [优化后五次](runs/optimized-windows.txt) · [冻结数据](baseline.json)
- 在空闲、相同平台与相同 Go 版本复测，保存 UTF-8 原始输出。新平台用 `record` 和新文件名留存，避免覆盖旧基线。

```bash
go test -run '^$' -bench '^BenchmarkSkeletonScan$' -benchtime=400ms -count=5 ./internal/app > candidate.txt
python3 scripts/acceptance/perf.py compare candidate.txt docs/perf/baseline.json
```

发布前在目标 Linux 主机另测并发、首字节、流式长连接、错误率、内存与队列积压。QEMU 软件模拟的耗时单列，保留原有单测门槛。
