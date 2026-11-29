#!/bin/sh
# D7 eBPF spike: try OBI (and Grafana Beyla) privileged against the stub SAB (host port 18080 in the
# real run would be the stub's published port). On this host both images exit at startup, see RESULTS.md s.eBPF.
for img in otel/ebpf-instrument:main grafana/beyla:latest; do
  docker rm -f proto-netcap-obi >/dev/null 2>&1
  docker run -d --name proto-netcap-obi --privileged --pid=host \
    -v /sys/kernel/tracing:/sys/kernel/tracing -v /sys/kernel/debug:/sys/kernel/debug \
    -e OTEL_EBPF_OPEN_PORT=18080 -e BEYLA_OPEN_PORT=18080 \
    -e OTEL_EBPF_TRACE_PRINTER=text -e BEYLA_TRACE_PRINTER=text \
    -e OTEL_EBPF_LOG_LEVEL=debug -e BEYLA_LOG_LEVEL=debug "$img" >/dev/null
  sleep 6; echo "== $img"; docker logs proto-netcap-obi 2>&1 | grep -E "level=ERROR|kprobe" | cut -c1-400
done
docker rm -f proto-netcap-obi >/dev/null 2>&1
echo "kernel: $(uname -r)"; ls -la /sys/kernel/btf/vmlinux
zcat /proc/config.gz | grep -E "CONFIG_(KPROBES|KPROBE_EVENTS|UPROBE_EVENTS|DEBUG_INFO_BTF|FPROBE)[= ]"
ls /sys/kernel/tracing | grep -E "kprobe|uprobe"
