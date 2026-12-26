"""For the script tests: run a program with a time limit and leave no child behind.

Load it by path, as the tests do with the other scripts here.
"""

import contextlib
import subprocess
import threading
import time


def kill_session(process):
    """End `process`, started with start_new_session=True, and all it started.

    The session, not the process group: `timeout` makes a group of its own.
    """
    for _ in range(100):  # again, for what was started in the meantime
        if subprocess.run(["pkill", "-KILL", "-s", str(process.pid)], check=False).returncode != 0:
            break
        process.poll()  # else the killed process stays in the list
        time.sleep(0.05)
    process.wait()


@contextlib.contextmanager
def ended_after(seconds, what, end):
    """Nothing in this block waits longer: `end` stops what the test reads from."""
    expired = threading.Event()
    timer = threading.Timer(seconds, lambda: (expired.set(), end()))
    timer.daemon = True
    timer.start()
    try:
        yield
    finally:
        timer.cancel()
        if expired.is_set():
            raise AssertionError(f"{what} was not finished after {seconds} s, so the test ended it")


def run(argv, seconds, what, **options):
    """subprocess.run with captured text output, a time limit and no child left behind."""
    process = subprocess.Popen(argv, text=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                               start_new_session=True, **options)
    try:
        with ended_after(seconds, what, lambda: kill_session(process)):
            output, errors = process.communicate()
    finally:
        kill_session(process)
    return subprocess.CompletedProcess(argv, process.returncode, output, errors)
