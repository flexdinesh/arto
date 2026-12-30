#!/usr/bin/env python3
"""Time only the check command, apart from build preparation and export."""
import json
from pathlib import Path
import subprocess
import sys
import time

start = time.monotonic()
try:
    result = subprocess.call(sys.argv[1:])
finally:
    Path('/artifacts/execution.json').write_text(json.dumps({'run_seconds': time.monotonic() - start}) + '\n')
raise SystemExit(result)
