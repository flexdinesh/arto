import io
import json
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import compose
import native


class ComposeBackendTest(unittest.TestCase):
    def test_native_linux_engine_required(self):
        for machine, arch in (('arm64', 'arm64'), ('aarch64', 'arm64'),
                              ('amd64', 'amd64'), ('x86_64', 'amd64')):
            target = native.linux_platform(machine)
            self.assertEqual(target, 'linux/' + arch)
            native.check_daemon(target, 'linux/' + machine)
        with self.assertRaisesRegex(ValueError, 'Unsupported architecture'):
            native.linux_platform('s390x')
        for daemon in ('linux/x86_64', 'windows/arm64'):
            with self.assertRaisesRegex(ValueError, 'native linux/arm64'):
                native.check_daemon('linux/arm64', daemon)

    def test_production_image_pins(self):
        pin = '@sha256:' + 'a' * 64
        syntax = '# syntax=docker/dockerfile:1'
        for lines, valid in (
            ([syntax + pin, f'FROM --platform=$BUILDPLATFORM alpine{pin} AS base', 'FROM base AS final'], True),
            ([syntax + pin, 'FROM scratch'], True),
            ([syntax + pin, 'FROM alpine:latest'], False),
            ([syntax, f'FROM alpine{pin}'], False),
        ):
            with self.subTest(lines=lines):
                dockerfile = '\n'.join(lines)
                if valid:
                    compose.check_pins(dockerfile)
                else:
                    with self.assertRaises(RuntimeError):
                        compose.check_pins(dockerfile)

    def test_frontend_toolchain_matches_checkout(self):
        import tomllib
        root = Path(__file__).resolve().parents[2]
        tools = tomllib.loads((root / 'mise.toml').read_text())['tools']
        package = json.loads((root / 'frontend/package.json').read_text())
        self.assertEqual(package['engines']['node'], tools['node'])
        self.assertEqual(package['packageManager'], 'pnpm@' + tools['pnpm'])
        compose.check_pins((root / 'Dockerfile').read_text())
        for name in ('Dockerfile', 'scripts/validation/Dockerfile'):
            dockerfile = (root / name).read_text()
            self.assertIn('node:' + tools['node'] + '-bookworm-slim@sha256:', dockerfile)
            self.assertIn('/pnpm/-/pnpm-' + tools['pnpm'] + '.tgz', dockerfile)

    def test_missing_volume_inspect(self):
        def call(_command, log, **_kwargs):
            log.write('Error response from daemon: get volume: no such volume\n')
            return 1

        self.assertIsNone(compose.inspect(call, io.StringIO(), 'volume', 'missing', {}))

    def test_builder_endpoint_must_match_docker_context(self):
        options = ' '.join(f'{k}="{v}"' for k, v in compose.BUILDER_OPTIONS.items())
        host = 'unix:///var/run/docker.sock'

        def call(command, log, **_kwargs):
            if command[1] == 'buildx':
                print(f'Name: {compose.BUILDER}\nDriver: docker-container\nNodes:\nName: {compose.NODE}\n'
                      f'Endpoint: {host}\nDriver Options: {options}\nStatus: running', file=log)
            elif command[2] == 'show':
                print('default', file=log)
            else:
                print('unix:///var/run/docker.sock', file=log)
            return 0

        self.assertIn('Status: running', compose.builder_config(call, io.StringIO(), {}))
        host = 'ssh://unrelated-builder'
        with self.assertRaisesRegex(RuntimeError, 'Incompatible BuildKit builder'):
            compose.builder_config(call, io.StringIO(), {})

    def test_build_context_keeps_tests_and_scopes_css(self):
        with tempfile.TemporaryDirectory() as temp:
            source = Path(temp) / 'source'
            context = Path(temp) / 'context'
            for name in ('go.mod', 'go.sum', '.dockerignore', 'internal/app/app_test.go',
                         'internal/web/templates/pages/index.html', 'internal/ui/css/app.css'):
                file = source / name
                file.parent.mkdir(parents=True, exist_ok=True)
                file.write_text(name)
            css = compose.prepare_context(source, context, assets=True, desktop=False)
            self.assertFalse((context / '.dockerignore').exists())
            self.assertTrue((context / 'source/internal/app/app_test.go').is_file())
            self.assertEqual({str(path.relative_to(css)) for path in css.rglob('*') if path.is_file()},
                             {'internal/web/templates/pages/index.html', 'internal/ui/css/app.css'})

    def test_cancellation_collects_artifacts_and_cleans_held_slot(self):
        with (tempfile.TemporaryDirectory() as temp,
              patch.object(compose, 'require_builder'), patch.object(compose, 'prepare_image'),
              patch.object(compose, 'run_check', side_effect=KeyboardInterrupt),
              patch.object(compose, 'collect') as collect,
              patch.object(compose, 'cleanup') as cleanup):
            root = Path(temp)
            output = root / 'test'
            call = object()
            with self.assertRaises(KeyboardInterrupt):
                compose.execute(root, 'test', '2-check', output, root, [], set(), call)

            timing = json.loads((output / 'execution.json').read_text())
            project = timing['project']
            self.assertEqual((output / 'exit-code').read_text(), '130\n')
            self.assertIn('cancelled', (output / 'stderr.log').read_text())
            self.assertTrue((output / 'stdout.log').is_file())
            self.assertEqual(collect.call_args.args[:5], (project + '-runner', compose.labels(project, '2'), output, 'test', 130))
            self.assertEqual([invocation.args[-1] for invocation in cleanup.call_args_list],
                             [{compose.OWNER: compose.OWNER_VALUE, compose.SLOT: '2'},
                              {compose.OWNER: compose.OWNER_VALUE, compose.PROJECT: project}])

    def test_build_failure_is_reported_as_failed_artifacts(self):
        failure = subprocess.CalledProcessError(1, ['docker', 'buildx', 'build'])
        with (tempfile.TemporaryDirectory() as temp,
              patch.object(compose, 'require_builder'), patch.object(compose, 'prepare_image', side_effect=failure),
              patch.object(compose, 'run_check') as run, patch.object(compose, 'cleanup')):
            root = Path(temp)
            output = root / 'test'
            compose.execute(root, 'test', '0-check', output, root, [], set(), object())
            self.assertEqual((output / 'exit-code').read_text(), '1\n')
            self.assertIn('buildx', (output / 'stderr.log').read_text())
            run.assert_not_called()

    def test_prepared_image_reuse_follows_the_scoped_source(self):
        with (tempfile.TemporaryDirectory() as temp,
              patch.object(compose, 'inspect') as inspect, patch.object(compose, 'build') as build):
            source = Path(temp)
            (source / 'code.go').write_text('first')
            saved = {}
            inspect.side_effect = lambda *_args: saved or None

            def create(_source, _context, _group, _resources, _selection, _tag, labels, *_args):
                saved.update(Id='sha256:test', Config={'Labels': labels}, Os='linux', Architecture=compose.ARCH)

            build.side_effect = create
            for _ in range(2):
                self.assertEqual(compose.prepare_image(source, 'test', '0', set(), {}, None, io.StringIO(), {}),
                                 'sha256:test')
            build.assert_called_once()
            (source / 'code.go').write_text('second')
            compose.prepare_image(source, 'test', '0', set(), {}, None, io.StringIO(), {})
            self.assertEqual(build.call_count, 2)
            saved['Architecture'] = 'amd64' if compose.ARCH == 'arm64' else 'arm64'
            compose.prepare_image(source, 'test', '0', set(), {}, None, io.StringIO(), {})
            self.assertEqual(build.call_count, 3)


if __name__ == '__main__':
    unittest.main()
