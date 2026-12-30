#!/usr/bin/env python3
"""Compile selected test executables and run them with Go's JSON converter."""
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import re
import subprocess
import sys
from threading import Lock

from metadata import decode_stream
from selection import arguments, split_standard


PREPARED = Path('/home/validator/prepared')
TEST_GROUPS = ('core', 'application', 'e2e', 'test')
GO_TEST = ['go', 'test', '-race', '-vet=off', '-p', '2']
SQLITE_TEST = '^TestSQLiteFreshAndReopened$'


def binary_name(package):
    parent, _, name = package.rpartition('/')
    if parent and re.fullmatch(r'v(?:[2-9]|[1-9][0-9]+)', name):
        name = parent.rsplit('/', 1)[-1]
    return name + '.test'


def compile_packages(patterns, prepared):
    root = Path.cwd()
    listing = subprocess.check_output([
        'go', 'list', '-race', '-json=ImportPath,Dir,TestGoFiles,XTestGoFiles', *patterns,
    ], text=True)
    packages = []
    for package in decode_stream(listing):
        name = package['ImportPath']
        directory = Path(package['Dir']).relative_to(root)
        tests = package.get('TestGoFiles') or package.get('XTestGoFiles')
        packages.append({'name': name, 'dir': str(directory),
                         'binary': binary_name(name) if tests else None})
    if not packages:
        return None

    target = prepared / 'tests'
    target.mkdir()
    # Go can link a whole group at once when output basenames are distinct.
    names = Counter(binary_name(package['name']) for package in packages)
    if any(count > 1 for count in names.values()):
        (target / 'collisions').mkdir()
    batch = []
    for index, package in enumerate(packages):
        name = package['name']
        if names[binary_name(name)] == 1:
            batch.append(name)
        else:
            output = f'collisions/{index}.test'
            subprocess.run([*GO_TEST, '-c', '-o', str(target / output), name], check=True)
            if package['binary']:
                package['binary'] = output
    if batch:
        subprocess.run([*GO_TEST, '-c', '-o', str(target), *batch], check=True)
    return packages


def prepare(group, prepared):
    prepared.mkdir(parents=True, exist_ok=True)
    if group not in TEST_GROUPS:
        return

    selected = arguments(group)
    standard = split_standard(selected)
    packages, filters = None, []
    if standard and standard[0] and not os.environ.get('GOFLAGS'):
        patterns, filters = standard
        packages = compile_packages(patterns, prepared)
        if packages is not None:
            subprocess.run(['go', 'build', '-o', str(prepared / 'test2json'), 'cmd/test2json'], check=True)

    sqlite = group == 'application' and any(
        p in selected for p in ('./internal/store', './internal/store/...'))
    if sqlite and packages is not None:
        subprocess.run(['go', 'test', '-c', '-p', '2', '-o', str(prepared / 'sqlite.test'),
                        './internal/store'], env=dict(os.environ, CGO_ENABLED='0'), check=True)

    if (group == 'e2e' or os.environ.get('ARTO_VALIDATION_E2E') == '1' or
            any(p['dir'] == 'e2e' for p in packages or ())):
        subprocess.run(['go', 'build', '-buildvcs=false', '-o', str(prepared / 'arto'), './cmd/arto'], check=True)

    manifest = dict(args=selected, packages=packages, filters=filters, sqlite=sqlite)
    (prepared / 'manifest.json').write_text(json.dumps(manifest) + '\n')


def run_package(package, filters, prepared, env, lock):
    name, directory = package['name'], package['dir']
    converter = [str(prepared / 'test2json'), '-t', '-p', name]
    binary = package['binary']
    if not binary:
        skipped = subprocess.check_output(converter, input=f'?   \t{name}\t[no test files]\n', text=True)
        with lock:
            print(skipped, end='', flush=True)
        return 0

    path = prepared / 'tests' / binary
    # The binary enforces Go's ten minute default. Kill the process group
    # after one more minute if a wedged process cannot report its own timeout.
    command = ['timeout', '--kill-after=5s', '11m', *converter, str(path),
               '-test.paniconexit0', '-test.v=test2json', '-test.timeout=10m',
               '-test.parallel=2', '-test.count=1', *filters]
    with subprocess.Popen(command, cwd=directory, env=dict(env, PWD=str(Path(directory).resolve())),
                          stdout=subprocess.PIPE, text=True) as process:
        for line in process.stdout:
            with lock:
                print(line, end='', flush=True)
        status = process.wait()
    if status in (124, 137, -9):
        with lock:
            print(json.dumps(dict(Action='output', Package=name, Output='Test exceeded 11 minutes\n')), flush=True)
            print(json.dumps(dict(Action='fail', Package=name)), flush=True)
    return status


def run(prepared):
    manifest = json.loads((prepared / 'manifest.json').read_text())
    env = dict(os.environ)
    if (prepared / 'arto').is_file():
        env.setdefault('ARTO_E2E_WEB_BINARY', str(prepared / 'arto'))
    packages = manifest['packages']
    if manifest['sqlite']:
        if packages is None:
            command = ['go', 'test', '-count=1', '-run', SQLITE_TEST, './internal/store']
            directory = '.'
        else:
            command = ['timeout', '--kill-after=5s', '11m', str(prepared / 'sqlite.test'),
                       '-test.count=1', '-test.timeout=10m', '-test.paniconexit0', f'-test.run={SQLITE_TEST}']
            directory = 'internal/store'
        status = subprocess.call(command, cwd=directory, env=dict(env, CGO_ENABLED='0'), stdout=sys.stderr)
        if status:
            return 1

    if packages is None:
        return subprocess.call([*GO_TEST, '-json', '-parallel', '2', '-count=1', *manifest['args']], env=env)
    lock = Lock()
    with ThreadPoolExecutor(max_workers=2) as executor:
        statuses = list(executor.map(
            lambda package: run_package(package, manifest['filters'], prepared, env, lock), packages))
    return int(any(statuses))


if __name__ == '__main__':
    if sys.argv[1] == 'run':
        raise SystemExit(run(PREPARED))
    prepare(sys.argv[1], PREPARED)
