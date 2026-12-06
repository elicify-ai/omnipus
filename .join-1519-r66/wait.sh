#!/usr/bin/env bash
until [ -f /workspace/logs/settings-1519/r66/out-20261206-fda3061f/heavy.exit ]; do sleep 15; done
printf "R66_WRAPPER_FINISHED\n"
python3 -I -c 'from pathlib import Path; print("raw heavy.exit="+Path("/workspace/logs/settings-1519/r66/out-20261206-fda3061f/heavy.exit").read_text().strip())'
