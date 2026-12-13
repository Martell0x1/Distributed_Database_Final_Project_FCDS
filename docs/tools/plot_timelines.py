"""Plot per-second throughput from the load-test logs in results/.

Usage: python docs/tools/plot_timelines.py   (needs matplotlib)
"""
import pathlib
import re

import matplotlib

matplotlib.use("Agg")
import matplotlib.pyplot as plt

ROOT = pathlib.Path(__file__).resolve().parents[2]

# (log file, title, [(t, label, color)])
RUNS = [
    ("results/node_failure_kill.log", "cockroach2 hard-killed (SIGKILL) under load",
     [(20, "kill node", "red"), (70, "restart node", "green")]),
    ("results/node_failure_stop.log", "cockroach4 gracefully stopped (drain) under load",
     [(15, "stop node", "red")]),
    ("results/haproxy_failure.log", "HAProxy killed under load (fallback to direct node connections)",
     [(11, "kill HAProxy", "red"), (43, "restart HAProxy", "green")]),
]


def timeline(path):
    rows, started = [], False
    for line in (ROOT / path).read_text().splitlines():
        if "t(s)" in line:
            started = True
            continue
        m = re.match(r"\s+(\d+)\s+(\d+)\s+(\d+)\s+(\d+)\s+([\d.]+)\s+([\d.]+)", line)
        if started and m:
            rows.append(tuple(float(x) for x in m.groups()))
        elif started and rows:
            break
    return rows


fig, axes = plt.subplots(len(RUNS), 1, figsize=(9, 2.6 * len(RUNS)), sharex=False)
for ax, (path, title, events) in zip(axes, RUNS):
    rows = timeline(path)
    t = [r[0] for r in rows]
    ok = [r[1] for r in rows]
    fail = [r[2] for r in rows]
    ax.plot(t, ok, color="#2b5797", label="committed transfers/s")
    ax.plot(t, fail, color="#b91d47", label="failed requests/s")
    for x, label, color in events:
        ax.axvline(x, color=color, linestyle="--", linewidth=1)
        ax.text(x + 0.5, max(ok) * 0.92, label, color=color, fontsize=8)
    ax.set_title(title, fontsize=10)
    ax.set_ylabel("req/s")
    ax.set_ylim(bottom=0)
    ax.grid(alpha=0.3)
    ax.legend(fontsize=7, loc="lower right")
axes[-1].set_xlabel("seconds since start of transfer phase")
fig.tight_layout()
out = ROOT / "docs/failover_timelines.png"
fig.savefig(out, dpi=140)
print("wrote", out)
