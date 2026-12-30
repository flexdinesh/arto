#!/usr/bin/env python3
"""Committed Git snapshots and local successful-result receipts."""
import argparse
import contextlib
import ctypes
import fcntl
import hashlib
import json
import fnmatch
import os
from pathlib import Path
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import uuid

import compose
from selection import split_standard

LAUNCHER_PID = os.getpid()
GROUPS = ('format', 'workflow', 'frontend', 'lint', 'core', 'application', 'e2e', 'images', 'installer')
ROOT = Path(__file__).resolve().parents[2]
STATE = Path(os.environ.get('XDG_STATE_HOME', Path.home() / '.local/state')) / 'arto-validation'
SCHEDULER = STATE
RUNNER_ENVIRONMENT = (compose.PLATFORM, 2, 'compose-v2')
TEST_RESOURCES = frozenset(('ui', 'postgres', 's3', 'browser', 'e2e'))

def git(*args):
    return subprocess.check_output(['git', *args], cwd=ROOT)

def clean():
    if git('status', '--porcelain', '--untracked-files=no'):
        raise RuntimeError('Commit tracked changes before validation')

def stop(process):
    if process.poll() is not None:
        return
    try:
        os.killpg(process.pid, signal.SIGTERM)
        process.wait(timeout=15)
    except subprocess.TimeoutExpired:
        os.killpg(process.pid, signal.SIGKILL)
        process.wait()
    except ProcessLookupError:
        process.wait()

def snapshot(sha, destination):
    """Read objects directly, without archive attributes or checkout filters."""
    entries = git('ls-tree', '-rz', '--full-tree', sha).split(b'\0')
    with subprocess.Popen(['git', 'cat-file', '--batch'], cwd=ROOT,
                          stdin=subprocess.PIPE, stdout=subprocess.PIPE) as objects:
        for entry in filter(None, entries):
            meta, raw = entry.split(b'\t', 1)
            mode, kind, oid = meta.split()
            if kind != b'blob':
                raise RuntimeError('Submodules are not modeled')
            objects.stdin.write(oid + b'\n')
            objects.stdin.flush()
            header = objects.stdout.readline().split()
            if header[:2] != [oid, b'blob'] or len(header) != 3:
                raise RuntimeError('Git did not return the requested blob')
            size = int(header[2])
            data = objects.stdout.read(size)
            if len(data) != size or objects.stdout.read(1) != b'\n':
                raise RuntimeError('Incomplete Git blob')
            name = os.fsdecode(raw)
            path = destination / name
            path.parent.mkdir(parents=True, exist_ok=True)
            if mode == b'120000':
                target = os.fsdecode(data)
                if os.path.isabs(target) or not (path.parent / target).resolve().is_relative_to(destination.resolve()):
                    raise RuntimeError('Snapshot symlink escapes source: ' + name)
                path.symlink_to(target)
            else:
                path.write_bytes(data)
                path.chmod(0o755 if mode == b'100755' else 0o644)

@contextlib.contextmanager
def slot():
    SCHEDULER.mkdir(parents=True, exist_ok=True, mode=0o700)
    config = SCHEDULER / 'config.json'
    count = json.loads(config.read_text()).get('slots', 1) if config.exists() else 1
    if type(count) is not int or count < 1:
        raise RuntimeError('Invalid Arto validation slot count')
    queued = False
    while True:
        for index in range(count):
            handle = (SCHEDULER / f'slot-{index}.lock').open('a')
            try:
                fcntl.flock(handle, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError:
                handle.close()
                continue
            try:
                yield handle
            finally:
                handle.close()
            return
        if not queued:
            print('waiting for Arto validation capacity', flush=True)
            queued = True
        time.sleep(0.2)

@contextlib.contextmanager
def input_locks(keys, shared=False):
    directory = STATE / 'inputs'
    directory.mkdir(parents=True, exist_ok=True, mode=0o700)
    with contextlib.ExitStack() as stack:
        for key in sorted(set(keys)):
            handle = stack.enter_context((directory / (key + '.lock')).open('a'))
            mode = fcntl.LOCK_SH | fcntl.LOCK_NB if shared else fcntl.LOCK_EX
            fcntl.flock(handle, mode)
        yield

def parent_death_signal():
    # Linux can also cancel Docker clients if the launcher is abruptly killed.
    libc = ctypes.CDLL(None, use_errno=True)
    if libc.prctl(1, signal.SIGTERM, 0, 0, 0) != 0:
        raise OSError(ctypes.get_errno(), 'prctl(PR_SET_PDEATHSIG)')
    if os.getppid() != LAUNCHER_PID:
        os.kill(os.getpid(), signal.SIGTERM)

CHILD_SETUP = parent_death_signal if sys.platform == 'linux' else None

def atomic(path, value):
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = path.with_name(path.name + '.' + uuid.uuid4().hex)
    temporary.write_text(json.dumps(value, indent=2) + '\n')
    os.replace(temporary, path)

def identity(inputs, group, test_args=()):
    if group == 'format':
        version = subprocess.check_output(['mise', 'exec', '--', 'go', 'version'], cwd=ROOT).decode().strip()
        return hashlib.sha256(json.dumps([inputs, group, version, 'host-format-v1']).encode()).hexdigest()
    return hashlib.sha256(json.dumps([inputs, group, list(test_args),
        RUNNER_ENVIRONMENT], sort_keys=True).encode()).hexdigest()

COMMON_INPUTS = ['scripts/validation/Dockerfile', 'scripts/validation/compose.yaml',
    'scripts/validation/run.py', 'scripts/validation/compose.py', 'scripts/validation/native.py',
    'scripts/validation/execute.sh', 'scripts/validation/selection.py',
    'scripts/validation/metadata.py', 'scripts/validation/prepare.py',
    'scripts/validation/timed.py', 'scripts/validation/groups.json',
    'mise.toml', 'go.mod', 'go.sum']


def expand_paths(source, patterns, excludes=()):
    paths = set()
    for pattern in patterns:
        for path in source.glob(pattern):
            if path.is_dir() and not path.is_symlink():
                paths.update(p for p in path.rglob('*') if p.is_file() or p.is_symlink())
            elif path.is_file() or path.is_symlink():
                paths.add(path)
    return sorted(p for p in paths if not any(fnmatch.fnmatch(str(p.relative_to(source)), pattern) for pattern in excludes))


def input_paths(source, group, config=None):
    if config is None:
        config = json.loads((source / 'scripts/validation/groups.json').read_text())
    if group == 'format':
        patterns = ['**/*']
    else:
        patterns = config[group]['inputs'] if group in config else ['**/*']
        patterns = [*patterns, *COMMON_INPUTS]
    return expand_paths(source, patterns, config.get(group, {}).get('excludes', []))

def digest_paths(source, paths):
    digest = hashlib.sha256()
    for path in paths:
        name = str(path.relative_to(source))
        mode = path.lstat().st_mode
        data = os.fsencode(os.readlink(path)) if path.is_symlink() else path.read_bytes()
        digest.update(json.dumps([name, mode, len(data)]).encode() + b'\0' + data)
    return digest.hexdigest()


def input_digest(source, group):
    digest = digest_paths(source, input_paths(source, group))
    if group == 'workflow':
        # The package inventory gate reads directories, not Go contents.
        package_dirs = sorted({str(p.parent.relative_to(source))
            for root in ('cmd', 'internal', 'e2e') for p in (source / root).rglob('*.go')})
        digest = hashlib.sha256(json.dumps([digest, package_dirs]).encode()).hexdigest()
    return digest

def installer_required(source, sha, inputs):
    try:
        base = git('merge-base', sha, 'origin/main').decode().strip()
    except subprocess.CalledProcessError:
        return True
    if base == sha:
        return False
    config = json.loads((source / 'scripts/validation/groups.json').read_text())
    with tempfile.TemporaryDirectory(prefix='arto-installer-base-') as temp:
        baseline = Path(temp)
        snapshot(base, baseline)
        return digest_paths(baseline, input_paths(baseline, 'installer', config)) != inputs


def metadata_key(source):
    # File additions/removals can change embed globs and package membership.
    # Existing asset contents do not change the Go dependency graph.
    roots = ('cmd', 'internal', 'e2e', 'ondine', 'tools/release')
    names = sorted(str(p.relative_to(source)) for root in roots
                   for p in (source / root).rglob('*') if p.is_file() or p.is_symlink())
    graph = digest_paths(source, expand_paths(source, [*COMMON_INPUTS, *(root + '/**/*.go' for root in roots)]))
    return identity(hashlib.sha256(json.dumps([graph, names]).encode()).hexdigest(), 'metadata-v1')


def read_inventory(source, field='packages'):
    key = metadata_key(source)
    record = reusable(STATE / 'receipts' / (key + '.json'), key)
    if not record:
        return None
    inventory = json.loads((Path(record['artifacts']) / (field + '.json')).read_text())
    valid_value = (lambda value: value in TEST_RESOURCES or value == 'install') if field == 'resources' else (
        lambda value: not Path(value).is_absolute() and '..' not in Path(value).parts)
    if not isinstance(inventory, dict) or not all(isinstance(name, str) and isinstance(paths, list)
            and all(isinstance(p, str) and valid_value(p) for p in paths)
            for name, paths in inventory.items()):
        raise RuntimeError('Invalid validation package metadata')
    return inventory


def scoped_packages(source, group, inventory):
    config = json.loads((source / 'scripts/validation/groups.json').read_text())
    if not config.get(group, {}).get('package_receipts'):
        return None
    if inventory is None:
        raise RuntimeError('Missing validation package metadata; run mise run check:pr')
    roots = config[group]['packages']
    selected = sorted(p for p in inventory if any(p == root or p.startswith(root + '/') for root in roots))
    expected = {str(p.parent.relative_to(source)) for root in roots for p in (source / root).rglob('*.go')}
    if not expected.issubset(selected):
        raise RuntimeError('Incomplete validation package metadata')
    return selected


def package_paths(source, package, inventory):
    config = json.loads((source / 'scripts/validation/groups.json').read_text())
    return expand_paths(source, [*COMMON_INPUTS, *inventory[package],
        *config.get('foreign_reads', {}).get(package, [])])


def group_identity(source, group, inventory=None):
    packages = scoped_packages(source, group, inventory)
    if packages is None:
        inputs = input_digest(source, group)
        return identity(inputs, group), inputs, {}
    members = {}
    for package in packages:
        inputs = digest_paths(source, package_paths(source, package, inventory))
        members[package] = {'inputs': inputs, 'identity': identity(inputs, group + ':' + package)}
    inputs = hashlib.sha256(json.dumps(members, sort_keys=True).encode()).hexdigest()
    return identity(inputs, group), inputs, members

def select_source(source, group, destination, inventory=None, packages=()):
    destination.mkdir()
    paths = set(expand_paths(source, COMMON_INPUTS) if packages else input_paths(source, group))
    if group == 'workflow':
        # Keep package membership visible to the inventory gate.
        paths.update(p for root in ('cmd', 'internal', 'e2e') for p in (source / root).rglob('*.go'))
    for package in packages:
        paths.update(package_paths(source, package, inventory))
    for path in sorted(paths):
        target = destination / path.relative_to(source)
        target.parent.mkdir(parents=True, exist_ok=True)
        if path.is_symlink():
            target.symlink_to(os.readlink(path))
        else:
            shutil.copy2(path, target)

def artifact_digest(output):
    if output.is_symlink() or not output.is_dir():
        raise ValueError('Missing artifacts')
    for name in ('exit-code', 'stdout.log', 'stderr.log'):
        path = output / name
        if path.is_symlink() or not path.is_file():
            raise ValueError('Incomplete artifacts')
    if (output / 'exit-code').read_text().strip() != '0':
        raise ValueError('Failed artifacts')
    files = {}
    for path in sorted(output.rglob('*')):
        if path.is_symlink():
            raise ValueError('Artifact symlink')
        if path.is_file():
            files[str(path.relative_to(output))] = hashlib.sha256(path.read_bytes()).hexdigest()
    return files

def reusable(receipt, key):
    try:
        record = json.loads(receipt.read_text())
        if record['identity'] != key or record['status'] != 'passed':
            return None
        if artifact_digest(Path(record['artifacts'])) != record['artifact_hashes']:
            return None
        return record
    except (OSError, ValueError, KeyError, TypeError):
        return None

def client_environment():
    # Host client configuration only. Never forward arbitrary application variables.
    names = ('PATH', 'HOME', 'XDG_STATE_HOME', 'XDG_CACHE_HOME', 'XDG_CONFIG_HOME',
             'DOCKER_HOST', 'DOCKER_CONTEXT', 'DOCKER_CONFIG', 'DOCKER_CERT_PATH',
             'DOCKER_TLS_VERIFY', 'SSL_CERT_FILE', 'SSL_CERT_DIR')
    return {name: os.environ[name] for name in names if name in os.environ}

def execute(source, group, execution, output, run_dir, active, test_args=(), resources=()):
    queued = time.monotonic()
    with slot() as lease:
        queued = time.monotonic() - queued

        def call(command, log, *, env=None, check=True):
            process = subprocess.Popen(command, cwd=source, stdout=log, stderr=subprocess.STDOUT,
                start_new_session=True, pass_fds=(lease.fileno(), active.fileno()),
                preexec_fn=CHILD_SETUP,
                env=dict(client_environment(), **(env or {})))
            try:
                code = process.wait()
            except BaseException:
                stop(process)
                raise
            if code and check:
                raise subprocess.CalledProcessError(code, command)
            return code

        print(f'run {group}; artifacts: {output}', flush=True)
        started = time.monotonic()
        slot_index = Path(lease.name).stem.removeprefix('slot-')
        compose.execute(source, group, slot_index + '-' + execution, output, run_dir,
                        test_args, set(resources), call)
        elapsed = time.monotonic() - started
    if output.is_dir():
        atomic(output / 'host-timings.json', {'compose_seconds': elapsed, 'queue_seconds': queued})
    if not (output / 'exit-code').exists() or (output / 'exit-code').read_text().strip() != '0':
        rerun = f'mise run check:group -- {group} --force' if group in GROUPS else 'rerun the targeted command with --force'
        raise RuntimeError(f'{group} failed; artifacts: {run_dir}; {rerun}')
    return elapsed


def lease_receipt(receipt, key, leases):
    previous = reusable(receipt, key)
    if not previous:
        return None
    try:
        with (STATE / 'prune.lock').open('a') as guard:
            fcntl.flock(guard, fcntl.LOCK_EX)
            evidence_lease = (Path(previous['artifacts']).parent / 'active.lock').open('a')
            try:
                fcntl.flock(evidence_lease, fcntl.LOCK_SH | fcntl.LOCK_NB)
            except BlockingIOError:
                evidence_lease.close()
                raise
            leases.append(evidence_lease)
            return reusable(receipt, key)
    except (FileNotFoundError, BlockingIOError):
        return None


def ensure_inventory(source, groups, run_dir, active, leases, test_args):
    config = json.loads((source / 'scripts/validation/groups.json').read_text())
    standard = tuple(groups) == ('test',) and split_standard(list(test_args)) is not None
    if not standard and not any(config.get(group, {}).get('package_receipts') for group in groups):
        return None, None
    key = metadata_key(source)
    receipt = STATE / 'receipts' / (key + '.json')
    with input_locks([key]):
        if not lease_receipt(receipt, key, leases):
            output = run_dir / 'metadata'
            with tempfile.TemporaryDirectory(prefix='arto-metadata-') as temp:
                scoped = Path(temp) / 'source'
                select_source(source, 'metadata', scoped)
                elapsed = execute(scoped, 'metadata', uuid.uuid4().hex, output, run_dir, active, resources={'ui'})
            atomic(receipt, {'identity': key, 'status': 'passed', 'artifacts': str(output),
                             'artifact_hashes': artifact_digest(output), 'seconds': elapsed})
        return read_inventory(source), read_inventory(source, 'resources')

def targeted_packages(test_args, inventory):
    standard = split_standard(list(test_args))
    if standard is None or not inventory:
        return []
    patterns, _ = standard
    if not patterns:
        return [] if test_args else sorted(inventory)
    selected = set()
    for pattern in patterns:
        if pattern in ('./...', '...'):
            selected.update(inventory)
            continue
        if not pattern.startswith('./') or '..' in Path(pattern).parts:
            return []
        name = pattern[2:].rstrip('/')
        matches = [name] if name in inventory else []
        if name.endswith('/...'):
            root = name.removesuffix('/...')
            matches = [package for package in inventory if package == root or package.startswith(root + '/')]
        if not matches:
            return []
        selected.update(matches)
    return sorted(selected)

def required_resources(group, packages, inventory):
    if group in ('metadata', 'lint', 'workflow'):
        return {'ui'}
    if group == 'installer':
        return {'ui', 'install'}
    if group == 'extended':
        return {'ui', 'postgres'}
    if group in ('frontend', 'images'):
        return set()
    if not packages or inventory is None or any(package not in inventory for package in packages):
        return TEST_RESOURCES
    return {resource for package in packages for resource in inventory[package]}


def valid_members(record, members):
    return record and record.get('members', {}) == members and all(
        reusable(STATE / 'receipts' / (member['identity'] + '.json'), member['identity'])
        for member in members.values())

def check_group(source, group, key, inputs, members, target, inventory, resources,
                run_dir, active, leases, manifest, force, test_args):
    receipt = STATE / 'receipts' / (key + '.json')
    if force:
        # A failed forced rerun must not leave an older success valid.
        receipt.unlink(missing_ok=True)
        for member in members.values():
            (STATE / 'receipts' / (member['identity'] + '.json')).unlink(missing_ok=True)
    previous = None if force else lease_receipt(receipt, key, leases)
    if valid_members(previous, members) and all(
            lease_receipt(STATE / 'receipts' / (member['identity'] + '.json'),
                          member['identity'], leases)
            for member in members.values()):
        return dict(previous, provenance='reused')

    selected = []
    for package, member in members.items():
        saved = None if force else lease_receipt(STATE / 'receipts' / (member['identity'] + '.json'),
                                                 member['identity'], leases)
        if not saved:
            selected.append(package)
    output = run_dir / group
    execution = uuid.uuid4().hex
    started = time.monotonic()
    provenance = 'executed'
    elapsed = 0
    if group == 'format':
        output.mkdir()
        with (output / 'stdout.log').open('w') as stdout, (output / 'stderr.log').open('w') as stderr:
            process = subprocess.Popen(['mise', 'exec', '--', 'python3',
                str(source / 'scripts/validation/format.py'), '--check', '--root', str(source)],
                cwd=ROOT, env=client_environment(), stdout=stdout, stderr=stderr,
                start_new_session=True, pass_fds=(active.fileno(),), preexec_fn=CHILD_SETUP)
            try:
                status = process.wait()
            except BaseException:
                stop(process)
                raise
        (output / 'exit-code').write_text(str(status) + '\n')
        if status:
            raise RuntimeError(f'format failed; artifacts: {output}')
    elif members and not selected:
        # Reassemble using retained evidence for every package.
        output.mkdir()
        (output / 'stdout.log').write_text('All package checks reused\n')
        (output / 'stderr.log').write_text('')
        (output / 'exit-code').write_text('0\n')
        provenance = 'assembled'
    else:
        with tempfile.TemporaryDirectory(prefix='arto-group-') as temporary:
            group_source = Path(temporary) / 'source'
            packages = selected or target
            select_source(source, group, group_source, inventory, packages)
            args = {'args': list(test_args), 'packages': selected} if members else list(test_args)
            elapsed = execute(group_source, group, execution, output, run_dir, active, args,
                              required_resources(group, packages, resources))

    record = {'identity': key, 'inputs': inputs, 'sha': manifest['sha'], 'tree': manifest['tree'],
              'environment': 'host pinned gofmt' if group == 'format' else RUNNER_ENVIRONMENT,
              'coverage': group if group in GROUPS and not test_args else 'targeted',
              'status': 'passed', 'execution': execution, 'artifacts': str(output),
              'artifact_hashes': artifact_digest(output), 'provenance': provenance,
              'members': members, 'executed_packages': selected or target,
              'timings': {'compose_seconds': elapsed, 'total_seconds': time.monotonic() - started}}
    for package in selected:
        member = dict(record, identity=members[package]['identity'], inputs=members[package]['inputs'],
                      coverage='package', package=package, members={})
        atomic(STATE / 'receipts' / (member['identity'] + '.json'), member)
    atomic(receipt, record)
    return record

def run(groups, force=False, test_args=()):
    clean()
    sha = git('rev-parse', 'HEAD').decode().strip()
    tree = git('rev-parse', sha + '^{tree}').decode().strip()
    prune()
    run_dir = STATE / 'runs' / uuid.uuid4().hex
    STATE.mkdir(parents=True, exist_ok=True, mode=0o700)
    with (STATE / 'prune.lock').open('a') as guard:
        fcntl.flock(guard, fcntl.LOCK_EX)
        run_dir.mkdir(parents=True, mode=0o700)
        active = (run_dir / 'active.lock').open('w')
        # Pruning requires an exclusive lock. Other runs may lease completed
        # group evidence before this aggregate has finished.
        fcntl.flock(active, fcntl.LOCK_SH)
    manifest = {'sha': sha, 'tree': tree, 'status': 'incomplete',
                'coverage': 'aggregate' if tuple(groups) == GROUPS else 'targeted', 'groups': {}, 'timings': {}}
    atomic(run_dir / 'manifest.json', manifest)
    reused_leases = []
    try:
        with tempfile.TemporaryDirectory(prefix='arto-validation-') as temp:
            source = Path(temp)
            started = time.monotonic()
            snapshot(sha, source)
            manifest['timings']['snapshot_seconds'] = time.monotonic() - started
            started = time.monotonic()
            inventory, resources = ensure_inventory(source, groups, run_dir, active, reused_leases, test_args)
            manifest['timings']['metadata_seconds'] = time.monotonic() - started
            for group in groups:
                target = targeted_packages(test_args, inventory) if group == 'test' else []
                if target:
                    paths = {path for package in target for path in package_paths(source, package, inventory)}
                    inputs = digest_paths(source, sorted(paths))
                    key, members = identity(inputs, group, test_args), {}
                else:
                    key, inputs, members = group_identity(source, group, inventory)
                    if test_args:
                        key = identity(inputs, group, test_args)
                        members = {}
                if group == 'installer' and manifest['coverage'] == 'aggregate' and not installer_required(source, sha, inputs):
                    record = {'identity': identity(inputs, 'installer-unchanged'), 'inputs': inputs,
                              'provenance': 'not applicable'}
                else:
                    with input_locks([key, *(member['identity'] for member in members.values())]):
                        record = check_group(source, group, key, inputs, members, target, inventory, resources,
                                             run_dir, active, reused_leases, manifest, force, test_args)
                manifest['groups'][group] = record
                atomic(run_dir / 'manifest.json', manifest)
                print(f"ok {group} {record['provenance']}", flush=True)
        clean()
        if git('rev-parse', 'HEAD').decode().strip() != sha:
            raise RuntimeError('HEAD changed during validation')
        manifest['status'] = 'passed'
        if manifest['coverage'] == 'aggregate':
            keys = {group: record['identity'] for group, record in manifest['groups'].items()}
            aggregate = hashlib.sha256(json.dumps(keys, sort_keys=True).encode()).hexdigest()
            atomic(STATE / 'aggregates' / (aggregate + '.json'), {'sha': sha, 'inputs': keys, 'status': 'passed'})
    finally:
        atomic(run_dir / 'manifest.json', manifest)
        active.close()
        for lease in reused_leases:
            lease.close()
        print(run_dir)
    return sha

def status():
    clean()
    sha = git('rev-parse', 'HEAD').decode().strip()
    passed = True
    keys = {}
    with tempfile.TemporaryDirectory(prefix='arto-status-') as temp:
        source = Path(temp)
        snapshot(sha, source)
        inventory = read_inventory(source)
        for group in GROUPS:
            try:
                key, inputs, members = group_identity(source, group, inventory)
            except RuntimeError:
                print(group, 'missing package metadata')
                passed = False
                continue
            if group == 'installer' and not installer_required(source, sha, inputs):
                keys[group] = identity(inputs, 'installer-unchanged')
                print(group, 'not applicable')
                continue
            keys[group] = key
            try:
                with input_locks([key, *(member['identity'] for member in members.values())], shared=True):
                    complete_group = bool(valid_members(reusable(STATE / 'receipts' / (key + '.json'), key), members))
            except BlockingIOError:
                complete_group = False
            print(group, 'passed' if complete_group else 'missing')
            passed = passed and complete_group
    aggregate = hashlib.sha256(json.dumps(keys, sort_keys=True).encode()).hexdigest()
    try:
        record = json.loads((STATE / 'aggregates' / (aggregate + '.json')).read_text())
        complete = record['status'] == 'passed' and record['inputs'] == keys
    except (OSError, ValueError, KeyError, TypeError):
        complete = False
    print('aggregate', 'passed' if passed and complete else 'missing; run mise run check:pr')
    clean()
    if git('rev-parse', 'HEAD').decode().strip() != sha:
        raise RuntimeError('HEAD changed during status')
    return passed and complete

def prune():
    """Bound retained evidence. Never delete a directory leased by an execution."""
    base = STATE / 'runs'
    if not base.exists():
        return
    config_path = STATE / 'config.json'
    config = json.loads(config_path.read_text()) if config_path.exists() else {}
    days = config.get('retention_days', 14)
    limit = config.get('retention_bytes', 10 * 1024**3)
    if not isinstance(days, (int, float)) or days < 0 or not isinstance(limit, int) or limit < 0:
        raise RuntimeError('Invalid retention configuration')
    STATE.mkdir(parents=True, exist_ok=True)
    with (STATE / 'prune.lock').open('a') as guard:
        fcntl.flock(guard, fcntl.LOCK_EX)
        entries = []
        for directory in base.iterdir():
            if directory.is_symlink() or not directory.is_dir():
                continue
            size = 0
            for path in directory.rglob('*'):
                try:
                    if path.is_file() and not path.is_symlink():
                        size += path.lstat().st_size
                except FileNotFoundError:
                    # An active export may rename temporary files while measured.
                    continue
            entries.append((directory.stat().st_mtime, directory, size))
        total = sum(entry[2] for entry in entries)
        for modified, directory, size in sorted(entries):
            if modified >= time.time() - days * 86400 and total <= limit:
                continue
            try:
                lock = (directory / 'active.lock').open('a')
            except FileNotFoundError:
                continue
            with lock:
                try:
                    fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                except BlockingIOError:
                    continue
                for receipt in (STATE / 'receipts').glob('*.json'):
                    try:
                        record = json.loads(receipt.read_text())
                        if Path(record['artifacts']).parent == directory:
                            receipt.unlink()
                    except (OSError, ValueError, KeyError, TypeError):
                        continue
                shutil.rmtree(directory)
                total -= size
        if total > limit:
            print('Retention budget exceeded by active artifacts; left untouched')

def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('command', choices=['check', 'group', 'test', 'format', 'status', 'prune', 'extended', 'setup'])
    parser.add_argument('--force', action='store_true')
    args, remaining = parser.parse_known_args()
    if args.command == 'status':
        if not status():
            raise SystemExit(1)
    elif args.command == 'prune':
        prune()
    elif args.command == 'setup':
        if remaining or args.force:
            parser.error('setup takes no arguments')
        with input_locks(['builder-setup']):
            compose.setup()
    elif args.command == 'extended':
        if remaining:
            parser.error('unexpected arguments')
        run(['extended'], force=True)
    elif args.command == 'test':
        run(['test'], args.force, remaining)
    elif args.command == 'format':
        run(['format'], args.force)
    elif args.command == 'group':
        if len(remaining) != 1 or remaining[0] not in GROUPS:
            parser.error('one aggregate group required')
        run(remaining, args.force)
    else:
        if remaining:
            parser.error('unexpected arguments')
        run(GROUPS, args.force)

def cancel(*_):
    # A terminal and its task wrapper can both send a signal for the same stop.
    for interruption in (signal.SIGINT, signal.SIGTERM):
        signal.signal(interruption, lambda *_: None)
    raise KeyboardInterrupt

if __name__ == '__main__':
    for interruption in (signal.SIGINT, signal.SIGTERM):
        signal.signal(interruption, cancel)
    try:
        main()
    except KeyboardInterrupt:
        print('Arto validation cancelled.', file=sys.stderr)
        raise SystemExit(130)
