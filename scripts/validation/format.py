#!/usr/bin/env python3
"""Host-only formatting. Never follow links or write outside the selected tree."""
import argparse
from pathlib import Path
import subprocess


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--check', action='store_true')
    parser.add_argument('--root', type=Path)
    args = parser.parse_args()
    root = args.root or Path(__file__).resolve().parents[2]
    if args.root:
        files = sorted(p for p in root.rglob('*.go') if p.is_file() and not p.is_symlink())
    else:
        names = subprocess.check_output(['git', 'ls-files', '-z', '--cached', '--others',
            '--exclude-standard', '--', '*.go'], cwd=root).split(b'\0')
        files = sorted({root / name.decode() for name in names if name})
        files = [p for p in files if p.is_file() and not p.is_symlink()]
    failed = False
    # Batches avoid ARG_MAX while never changing cwd or a shared output file.
    for offset in range(0, len(files), 200):
        result = subprocess.run(['gofmt', '-l' if args.check else '-w',
            *map(str, files[offset:offset + 200])], capture_output=True, text=True)
        print(result.stdout, end='')
        print(result.stderr, end='')
        failed |= result.returncode != 0 or (args.check and bool(result.stdout))
    return int(failed)


if __name__ == '__main__':
    raise SystemExit(main())
