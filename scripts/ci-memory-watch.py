#!/usr/bin/env python3
"""Print how much memory the machine has left while a long CI step runs.

Usage: python3 scripts/ci-memory-watch.py [--sample-seconds 5] [--report-seconds 60]

Run it in the background and end it with SIGTERM: it then prints a last line.
It samples /proc/meminfo every few seconds and prints a line once a minute, so
that a machine that is cut off still leaves its figures in the job log. Start
it outside any `out=$(...)` capture, or its lines are held back too.

The first time the lowest free memory is under LOW_MIB it prints one warning
for the run page. The warning does not change the exit code.

free = MemAvailable; swap used = SwapTotal - SwapFree.
"""

import argparse
import signal
import time

LOW_MIB = 2048


def read_mib(path):
    """MemTotal, MemAvailable, SwapTotal and swap used, in MiB."""
    values = {}
    with open(path, encoding="ascii") as handle:
        for line in handle:
            key, _, rest = line.partition(":")
            values[key] = int(rest.split()[0]) // 1024
    return (values["MemTotal"], values["MemAvailable"], values["SwapTotal"],
            values["SwapTotal"] - values["SwapFree"])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--meminfo", default="/proc/meminfo")
    parser.add_argument("--sample-seconds", type=float, default=5)
    parser.add_argument("--report-seconds", type=float, default=60)
    args = parser.parse_args()

    # SIGTERM is only taken while the loop waits for it: it cannot come between
    # a reading and its warning, and the last line is always printed.
    signal.pthread_sigmask(signal.SIG_BLOCK, {signal.SIGTERM})
    start = reported = time.monotonic()
    total, free, swap_total, swap = read_mib(args.meminfo)
    lowest, highest = free, swap
    warned = False

    def report(label):
        print(f"memory watch: {label} {(time.monotonic() - start) / 60:.1f} min: "
              f"free now {free} MiB, lowest free {lowest} MiB, "
              f"swap used now {swap} MiB, highest swap used {highest} MiB", flush=True)

    print(f"memory watch: machine has {total} MiB memory, {swap_total} MiB swap; "
          f"free now {free} MiB, swap used now {swap} MiB", flush=True)
    try:
        while True:
            lowest, highest = min(lowest, free), max(highest, swap)
            if lowest < LOW_MIB and not warned:
                warned = True
                print(f"::warning::Low memory: lowest free memory is {lowest} MiB, below {LOW_MIB} MiB. To prevent "
                      "a cut-off machine, run the two parts of this half one after the other.", flush=True)
            if time.monotonic() - reported >= args.report_seconds:
                reported = time.monotonic()
                report("after")
            if signal.sigtimedwait({signal.SIGTERM}, args.sample_seconds):
                break
            _, free, _, swap = read_mib(args.meminfo)
    finally:
        report("end after")


if __name__ == "__main__":
    main()
