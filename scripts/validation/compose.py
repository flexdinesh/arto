"""Build committed snapshots and run them in private Compose projects."""
import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import subprocess
import tempfile
import time
import uuid

import native

PLATFORM = native.host_platform()
ARCH = PLATFORM.split('/')[1]
BUILDER = f'arto-validation-buildkit-v031-{ARCH}'
NODE = BUILDER + '0'
BUILDER_CONTAINER = 'buildx_buildkit_' + NODE
BUILDER_VOLUME = BUILDER_CONTAINER + '_state'
BUILDER_IMAGE = 'docker.io/moby/buildkit@sha256:a095b3d11ce1a9a05b6064ef515dfca0291ec5bcf2ea8178da8f6461924294e1'
BUILDER_OWNER = 'ARTO_VALIDATION_OWNER'
OWNER = 'arto.validation.owner'
OWNER_VALUE = 'compose-v1'
PROJECT = 'arto.validation.project'
SLOT = 'arto.validation.slot'
PREPARATION = 'arto.validation.preparation'
PREPARED_REPOSITORY = 'arto-validation-prepared'
CPU_PERIOD = 100_000
CPU_QUOTA = 300_000
MEMORY = 8 * 1024**3
BUILDER_OPTIONS = {'image': BUILDER_IMAGE, 'cpu-period': str(CPU_PERIOD), 'cpu-quota': str(CPU_QUOTA),
                   'memory': '8g', 'memory-swap': '8g', f'env.{BUILDER_OWNER}': BUILDER}
SETUP_HINT = 'Run mise run check:setup explicitly to provision the Arto BuildKit builder.'
RESOURCES = {'ui', 'postgres', 's3', 'browser', 'e2e', 'install'}


def client_environment():
    names = ('PATH', 'HOME', 'XDG_CONFIG_HOME', 'XDG_CACHE_HOME', 'DOCKER_HOST', 'DOCKER_CONTEXT',
             'DOCKER_CONFIG', 'DOCKER_CERT_PATH', 'DOCKER_TLS_VERIFY', 'SSL_CERT_FILE', 'SSL_CERT_DIR')
    return {name: os.environ[name] for name in names if name in os.environ}


def capture(call, command, log, *, env=None, check=True):
    """Capture the CLI result separately so diagnostic output cannot mask a failure."""
    with tempfile.TemporaryFile(mode='w+', encoding='utf-8', errors='replace') as captured:
        status = call(command, captured, env=env, check=False)
        captured.seek(0)
        value = captured.read().strip()
    if status:
        print(value, file=log, flush=True)
        if check:
            raise subprocess.CalledProcessError(status, command, output=value)
    return status, value


def inspect(call, log, kind, name, env):
    status, value = capture(call, ['docker', kind, 'inspect', '--format', '{{json .}}', name],
                            log, env=env, check=False)
    if status and re.search(r'\bno such (container|image|object|volume)\b', value, re.I):
        return None
    if status:
        raise RuntimeError(f'Cannot inspect Docker {kind} {name}: {value}')
    return json.loads(value)


def builder_config(call, log, env):
    status, config = capture(call, ['docker', 'buildx', 'inspect', BUILDER], log, env=env, check=False)
    if status and ('no builder' in config.lower() or 'not found' in config.lower()):
        return None
    if status:
        raise RuntimeError(f'Cannot inspect BuildKit builder: {config}')
    context = capture(call, ['docker', 'context', 'show'], log, env=env)[1]
    host = None if env.get('DOCKER_CONTEXT') else env.get('DOCKER_HOST')
    if not host:
        host = capture(call, ['docker', 'context', 'inspect', context,
                              '--format', '{{(index .Endpoints "docker").Host}}'], log, env=env)[1]
    nodes = re.findall(r'^Name:\s*(\S+)', config, re.M)
    endpoint = re.findall(r'^Endpoint:\s*(\S+)', config, re.M)
    options = re.search(r'^Driver Options:[ \t]*(.+)$', config, re.M)
    if (nodes != [BUILDER, NODE] or len(endpoint) != 1 or endpoint[0] not in {context, host}
            or not re.search(r'^Driver:[ \t]+docker-container$', config, re.M)
            or not options or dict(option.split('=', 1) for option in shlex.split(options[1])) != BUILDER_OPTIONS):
        raise RuntimeError(f'Incompatible BuildKit builder {BUILDER}; inspect its driver, node, endpoint and options.')
    return config


def builder_container(call, log, env):
    container = inspect(call, log, 'container', BUILDER_CONTAINER, env)
    volume = inspect(call, log, 'volume', BUILDER_VOLUME, env)
    if volume is not None and (volume.get('Labels') or {}).get(OWNER) != BUILDER:
        raise RuntimeError(f'BuildKit volume {BUILDER_VOLUME} lacks the Arto ownership label.')
    if container is None:
        return None, volume
    config, host = container['Config'], container['HostConfig']
    mounts = [(m['Type'], m.get('Name'), m['Destination']) for m in container['Mounts']]
    if (config['Image'] != BUILDER_IMAGE or f'{BUILDER_OWNER}={BUILDER}' not in (config['Env'] or [])
            or (host['CpuPeriod'], host['CpuQuota']) != (CPU_PERIOD, CPU_QUOTA)
            or (host['Memory'], host['MemorySwap']) != (MEMORY, MEMORY)
            or mounts != [('volume', BUILDER_VOLUME, '/var/lib/buildkit')] or volume is None):
        raise RuntimeError(f'Incompatible or unowned BuildKit container {BUILDER_CONTAINER}; inspect its configuration.')
    return container, volume


def require_builder(call, log, env):
    native.check_daemon(PLATFORM, capture(call, native.DOCKER_INFO, log, env=env)[1])
    container, _ = builder_container(call, log, env)
    config = builder_config(call, log, env) if container and container['State']['Running'] else None
    if not config or not re.search(r'^Status:[ \t]+running$', config, re.M):
        raise RuntimeError(SETUP_HINT)


def setup():
    """Provision or start the dedicated builder while the caller holds its setup lock."""
    import sys

    def call(command, log, *, env=None, check=True):
        return subprocess.run(command, stdout=log, stderr=subprocess.STDOUT, env=env, check=check).returncode

    env = client_environment()
    log = sys.stdout
    native.check_daemon(PLATFORM, capture(call, native.DOCKER_INFO, log, env=env)[1])
    container, volume = builder_container(call, log, env)
    config = builder_config(call, log, env)
    if container and not config:
        raise RuntimeError(f'BuildKit container {BUILDER_CONTAINER} has no matching buildx configuration.')
    if config and not container and not volume:
        raise RuntimeError(f'BuildKit builder {BUILDER} has no Arto-owned state volume.')
    if not volume:
        call(['docker', 'volume', 'create', '--label', f'{OWNER}={BUILDER}', BUILDER_VOLUME], log, env=env)
    if not config:
        call(['docker', 'buildx', 'create', '--name', BUILDER, '--node', NODE, '--driver', 'docker-container',
              '--driver-opt', ','.join(f'{key}={value}' for key, value in BUILDER_OPTIONS.items())], log, env=env)
    call(['docker', 'buildx', 'inspect', '--bootstrap', BUILDER], log, env=env)
    require_builder(call, log, env)


def check_pins(dockerfile):
    """Require immutable external FROM instructions and frontend for production builds."""
    digest = re.compile(r'@sha256:[a-f0-9]{64}$')
    stages = {'scratch'}
    frontend = False
    for line in dockerfile.splitlines():
        line = line.strip()
        if line.lower().startswith('# syntax='):
            frontend = bool(digest.search(line))
        fields = line.split()
        if not fields or fields[0].lower() != 'from':
            continue
        parts = [word for word in fields[1:] if not word.startswith('--')]
        if not parts or (parts[0].lower() not in stages and not digest.search(parts[0])):
            raise RuntimeError(f'Digest-pin external FROM images before caching validation: {line}')
        if len(parts) == 3 and parts[1].lower() == 'as':
            stages.add(parts[2].lower())
    if not frontend:
        raise RuntimeError('Digest-pin the Dockerfile # syntax= frontend before caching validation.')


def labels(project, slot):
    return {OWNER: OWNER_VALUE, PROJECT: project, SLOT: slot}


def filter_labels(values):
    return [arg for key, value in values.items() for arg in ('--filter', f'label={key}={value}')]


def docker_resources(call, log, env, kind, owned, *options):
    return capture(call, ['docker', kind, 'ls', *options, *filter_labels(owned)], log, env=env)[1].splitlines()


def cleanup(call, log, env, owned):
    """Remove only Arto resources carrying the held slot or this run's project label."""
    errors = []
    for kind, options, remove in (
        ('container', ('--all', '--quiet'), ('rm', '--force')),
        ('network', ('--quiet',), ('rm',)),
        ('volume', ('--quiet',), ('rm',)),
        ('image', ('--format', '{{if eq .Tag "<none>"}}{{.ID}}{{else}}{{.Repository}}:{{.Tag}}{{end}}'), ('rm',)),
    ):
        try:
            found = docker_resources(call, log, env, kind, owned, *options)
            if kind == 'image':
                found = [name for name in found if not name.startswith(PREPARED_REPOSITORY + ':')]
            if found:
                call(['docker', kind, *remove, *found], log, env=env)
        except (OSError, subprocess.CalledProcessError) as err:
            errors.append(str(err))
    if errors:
        raise RuntimeError('Arto project teardown failed. See the Compose log. ' + ' '.join(errors))


def prepare_context(source, context, assets, desktop):
    # The production .dockerignore excludes tests and scripts. Nest the
    # already scoped snapshot so that rule only applies to the image check.
    shutil.copytree(source, context / 'source', symlinks=True)
    for name in ('go.mod', 'go.sum') + (('desktop/app/go.mod', 'desktop/app/go.sum') if desktop else ()):
        target = context / name
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(source / name, target)
    css = context / 'css'
    css.mkdir()
    if assets:
        for pattern in ('internal/ui/css/**', 'internal/**/templates/**', 'cmd/devui/templates/**'):
            for path in source.glob(pattern + '/*'):
                if path.is_file():
                    target = css / path.relative_to(source)
                    target.parent.mkdir(parents=True, exist_ok=True)
                    shutil.copy2(path, target)
    return css


def build(source, context, group, resources, selections, image, owned, call, log, env):
    command = ['docker', 'buildx', 'build', '--builder', BUILDER, '--platform', PLATFORM,
               '--progress', 'plain', '--provenance=false', '--load', '--tag', image]
    for key, value in owned.items():
        command.extend(('--label', f'{key}={value}'))
    if group == 'images':
        dockerfile, target, path = source / 'Dockerfile', 'arto', source
        args = {'VERSION': 'validation'}
    else:
        dockerfile, target, path = source / 'scripts/validation/Dockerfile', 'runner', context
        desktop = group == 'workflow' or 'install' in resources
        css = prepare_context(source, context, 'ui' in resources, desktop)
        command.extend(('--build-context', f'validation_css={css}'))
        runtime = 'toolchain'
        if 'install' in resources:
            runtime = 'installer-runtime'
        elif 'browser' in resources:
            runtime = 'browser'
        elif group == 'frontend':
            runtime = 'frontend-runtime'
        elif group == 'workflow':
            runtime = 'workflow-runtime'
        args = {**selections, 'VALIDATION_GROUP': group, 'VALIDATION_RUNTIME': runtime,
                'VALIDATION_ASSETS': 'ui' if 'ui' in resources else 'no-ui',
                'VALIDATION_MODULES': 'desktop-modules' if desktop else 'modules',
                'VALIDATION_PREPARED': 'installer-prepared' if group == 'installer' else 'prepared'}
    for key, value in args.items():
        command.extend(('--build-arg', f'{key}={value}'))
    call([*command, '--file', str(dockerfile), '--target', target, str(path)], log, env=env)

def prepare_image(source, group, slot, resources, selections, call, log, env):
    """Keep one immutable image per slot and group so Docker retains its layers."""
    image = f'{PREPARED_REPOSITORY}:{ARCH}-{group}-s{slot}'
    fingerprint = hashlib.sha256(json.dumps([PLATFORM, group, sorted(resources), selections],
                                             sort_keys=True).encode())
    for path in sorted(source.rglob('*')):
        if path.is_symlink():
            data = os.fsencode(os.readlink(path))
        elif path.is_file():
            data = path.read_bytes()
        else:
            continue
        fingerprint.update(json.dumps([str(path.relative_to(source)), path.lstat().st_mode, len(data)]).encode())
        fingerprint.update(b'\0' + data)
    key = fingerprint.hexdigest()
    previous = inspect(call, log, 'image', image, env)
    if previous:
        previous_labels = previous['Config']['Labels'] or {}
        if previous_labels.get(OWNER) != OWNER_VALUE:
            raise RuntimeError(f'Prepared image tag {image} is already owned by another build.')
        if previous_labels.get(PREPARATION) == key and native_image(previous):
            print(f'Reused prepared image {image}', file=log, flush=True)
            return previous['Id']
    with tempfile.TemporaryDirectory(prefix='arto-build-') as temp:
        build(source, Path(temp), group, resources, selections, image,
              {OWNER: OWNER_VALUE, SLOT: slot, PREPARATION: key}, call, log, env)
    prepared = inspect(call, log, 'image', image, env)
    if not native_image(prepared) or (prepared['Config']['Labels'] or {}).get(PREPARATION) != key:
        raise RuntimeError(f'BuildKit did not load the expected prepared image {image}.')
    return prepared['Id']


def native_image(info):
    return info is not None and f"{info['Os']}/{info['Architecture']}" == PLATFORM


def wait_container(call, log, env, name):
    status = int(capture(call, ['docker', 'wait', name], log, env=env)[1])
    return status


def run_image(image, name, owned, output, call, log, env):
    info = inspect(call, log, 'image', image, env)
    (output / 'image.json').write_text(json.dumps(info, indent=2) + '\n')
    if (not native_image(info)
            or info['Config']['User'] != 'nonroot:nonroot' or info['Config']['Entrypoint'] != ['/arto']
            or info['Config']['Labels'].get('org.opencontainers.image.version') != 'validation'):
        raise RuntimeError('Unexpected production image platform, user, entrypoint or version. See image.json.')
    command = ['docker', 'create', '--platform', PLATFORM, '--name', name, '--network', 'none', '--cpus', '2', '--memory', '4g',
               '--cap-drop', 'ALL', '--security-opt', 'no-new-privileges', '--pull', 'never']
    for key, value in owned.items():
        command.extend(('--label', f'{key}={value}'))
    call([*command, image, '-h'], log, env=env)
    call(['docker', 'start', name], log, env=env)
    status = wait_container(call, log, env, name)
    with (output / 'stderr.log').open('a') as err:
        call(['docker', 'logs', name], err, env=env)
    if not status and 'Usage of arto:' not in (output / 'stderr.log').read_text(errors='replace'):
        raise RuntimeError('Production image help did not report Usage of arto.')
    if not status:
        (output / 'stdout.log').write_text(f'arto: {PLATFORM}, nonroot, entrypoint /arto, VERSION=validation; help passed\n')
    return status


def run_check(source, group, execution, project, name, resources, selections, call, log, env):
    services = sorted(resources & {'postgres', 's3'})
    compose = ['docker', 'compose', '--ansi', 'never', '--env-file', '/dev/null',
               '--project-name', project, '--file', str(source / 'scripts/validation/compose.yaml')]
    for service in services:
        compose.extend(('--profile', service))
    if services:
        call([*compose, 'up', '--no-build', '--wait', '--wait-timeout', '90', *services], log, env=env)
    runner_env = {**selections, 'ARTO_VALIDATION_EXECUTION': execution, 'ARTO_TEST_ARTIFACT_DIR': '/artifacts'}
    if 'postgres' in services:
        runner_env['ARTO_TEST_DATABASE_URL'] = 'postgres://postgres:validation@postgres:5432/postgres?sslmode=disable'
    if 's3' in services:
        runner_env['ARTO_TEST_S3_URL'] = 'http://validation:validation-secret@s3:7070'
    command = [*compose, 'run', '--detach', '--name', name, '--no-deps', '--pull', 'never', '-T', '--interactive=false']
    for key, value in runner_env.items():
        command.extend(('--env', f'{key}={value}'))
    check = (['python3', 'scripts/validation/metadata.py'] if group == 'metadata'
             else ['bash', 'scripts/validation/execute.sh', group])
    script = 'exec python3 scripts/validation/timed.py "$@" >/artifacts/stdout.log 2>/artifacts/stderr.log'
    call([*command, 'runner', 'bash', '-c', script, 'validation', *check], log, env=env)
    return wait_container(call, log, env, name)


def collect(name, owned, output, group, status, call, log, env):
    containers = docker_resources(call, log, env, 'container', owned, '--all', '--format', '{{.Names}}')
    if not status and name not in containers:
        raise RuntimeError('Validation runner disappeared before artifact collection.')
    if name in containers:
        if status:
            call(['docker', 'stop', '--timeout', '5', name], log, env=env, check=False)
        if group != 'images':
            with tempfile.TemporaryDirectory(prefix='arto-artifacts-') as temp:
                call(['docker', 'cp', name + ':/artifacts/.', temp], log, env=env)
                for path in sorted(Path(temp).rglob('*')):
                    if path.is_symlink() or (not path.is_file() and not path.is_dir()):
                        raise RuntimeError(f'Unexpected artifact file type: {path.relative_to(temp)}')
                    if path.is_file():
                        target = output / path.relative_to(temp)
                        target.parent.mkdir(parents=True, exist_ok=True)
                        shutil.copy2(path, target)
            if not status and not all((output / artifact).is_file() for artifact in ('stdout.log', 'stderr.log', 'execution.json')):
                raise RuntimeError('Validation runner exited without complete artifacts.')
    if status:
        for container in containers:
            with (output / f'{container}.log').open('w') as dest:
                call(['docker', 'logs', container], dest, env=env, check=False)


def execute(source, group, execution, output, run_dir, test_args, resources, call):
    """Run one group in the caller's held slot. Report check status in exit-code."""
    start = time.monotonic()
    output.mkdir(parents=True, exist_ok=True)
    slot = execution.partition('-')[0]
    slot = slot if slot.isascii() and slot.isdecimal() else 'unassigned'
    project = 'arto-validation-' + uuid.uuid4().hex
    owned = labels(project, slot)
    runner = project + '-runner'
    env = {**client_environment(), 'VALIDATION_PROJECT': project, 'VALIDATION_SLOT': slot,
           'VALIDATION_PLATFORM': PLATFORM}
    timings = {'project': project, 'platform': PLATFORM}
    errors = []
    status = 1
    build_started = False
    runtime_started = False
    with (run_dir / f'{group}.compose.log').open('w') as log:
        try:
            if resources - RESOURCES:
                raise RuntimeError(f'Unknown validation resources: {sorted(resources - RESOURCES)}')
            if group == 'images':
                check_pins((source / 'Dockerfile').read_text())
            require_builder(call, log, env)
            if slot != 'unassigned':
                cleanup(call, log, env, {OWNER: OWNER_VALUE, SLOT: slot})
            selection = test_args if isinstance(test_args, dict) else {'args': test_args}
            selections = {'ARTO_VALIDATION_TEST_ARGS': json.dumps(selection.get('args', [])),
                          'ARTO_VALIDATION_PACKAGES': json.dumps(selection.get('packages', [])),
                          'ARTO_VALIDATION_E2E': str(int('e2e' in resources))}
            build_started = True
            build_start = time.monotonic()
            try:
                image = prepare_image(source, group, slot, resources, selections, call, log, env)
                env['VALIDATION_IMAGE'] = image
            finally:
                timings['build_seconds'] = time.monotonic() - build_start
            runtime_started = True
            run_start = time.monotonic()
            try:
                if group == 'images':
                    status = run_image(image, runner, owned, output, call, log, env)
                else:
                    status = run_check(source, group, execution, project, runner, resources, selections,
                                       call, log, env)
            finally:
                timings['runtime_seconds'] = time.monotonic() - run_start
        except KeyboardInterrupt:
            status = 130
            errors.append('Validation cancelled.')
            raise
        except (OSError, RuntimeError, ValueError, subprocess.CalledProcessError) as err:
            errors.append(str(err))
        finally:
            try:
                if runtime_started:
                    collect(runner, owned, output, group, status, call, log, env)
            except KeyboardInterrupt:
                status = 130
                errors.append('Validation cancelled during artifact collection.')
                raise
            except (OSError, RuntimeError, subprocess.CalledProcessError) as err:
                errors.append(str(err))
            finally:
                try:
                    if build_started:
                        cleanup(call, log, env, {OWNER: OWNER_VALUE, PROJECT: project})
                except KeyboardInterrupt:
                    status = 130
                    errors.append('Validation cancelled during project teardown.')
                    cleanup(call, log, env, {OWNER: OWNER_VALUE, PROJECT: project})
                    raise
                except (OSError, RuntimeError) as err:
                    errors.append(str(err))
                finally:
                    details = output / 'execution.json'
                    runner_timing = {}
                    if details.exists():
                        try:
                            runner_timing = json.loads(details.read_text())
                            if not isinstance(runner_timing, dict):
                                raise ValueError('expected a JSON object')
                        except (OSError, ValueError) as err:
                            runner_timing = {}
                            errors.append(f'Invalid runner timing artifact: {err}')
                    (output / 'stdout.log').touch()
                    with (output / 'stderr.log').open('a') as stderr:
                        for error in errors:
                            print(error, file=stderr)
                    (output / 'exit-code').write_text(f'{status or int(bool(errors))}\n')
                    timings['total_seconds'] = time.monotonic() - start
                    details.write_text(json.dumps({**runner_timing, **timings}, indent=2) + '\n')
    return timings['total_seconds']
