"""Exercise receipts and PR guards without a Docker daemon."""
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
from threading import Event
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).parent))
import run


class WorkflowTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name) / 'repo'
        self.root.mkdir()
        self.state = Path(self.temp.name) / 'state'
        for name, value in [('ROOT', self.root), ('STATE', self.state), ('SCHEDULER', self.state / 'scheduler')]:
            mock = patch.object(run, name, value)
            mock.start()
            self.addCleanup(mock.stop)
        self.git('init', '-q')
        scripts = self.root / 'scripts/validation'
        scripts.mkdir(parents=True)
        (scripts / 'groups.json').write_text(json.dumps({'core': {'inputs': ['code']}}))
        self.inventory = {}
        self.exit_code = 0
        stub = patch.object(run.compose, 'execute', side_effect=self.compose)
        self.container = stub.start()
        self.addCleanup(stub.stop)
        (self.root / 'code').write_text('first')
        (self.root / '.gitignore').write_text('dist/\n')
        self.commit('initial')

    def compose(self, source, group, execution, output, run_dir, test_args, resources, call):
        output.mkdir()
        (output / 'exit-code').write_text(f'{self.exit_code}\n')
        (output / 'stdout.log').write_text('test executed\n')
        (output / 'stderr.log').write_text('')
        (output / 'selection.json').write_text(json.dumps(test_args))
        (output / 'resources.json').write_text(json.dumps(
            {package: [] for package in self.inventory} if group == 'metadata' else sorted(resources)))
        if group == 'metadata':
            (output / 'packages.json').write_text(json.dumps(self.inventory))

    def git(self, *args):
        return subprocess.check_output(['git', '-c', 'core.hooksPath=/dev/null',
            '-c', 'commit.gpgsign=false', '-c', 'user.name=Test',
            '-c', 'user.email=test@example.invalid', *args], cwd=self.root)

    def commit(self, message):
        self.git('add', '.')
        self.git('commit', '-qm', message)

    def records(self):
        return [json.loads(p.read_text()) for p in (self.state / 'runs').glob('*/manifest.json')]

    def test_reuse_force_and_history_only_commit(self):
        first = run.run(['core'])
        run.run(['core'])
        self.git('commit', '--allow-empty', '-qm', 'history only')
        latest = run.run(['core'])
        self.assertNotEqual(first, latest)
        run.run(['core'], force=True)
        records = self.records()
        self.assertEqual(sum(r['groups']['core']['provenance'] == 'executed' for r in records), 2)
        self.assertEqual(sum(r['groups']['core']['provenance'] == 'reused' for r in records), 2)
        self.assertTrue(all(r['status'] == 'passed' for r in records))

    def test_source_lock_and_configuration_invalidate(self):
        run.run(['core'])
        for filename in ('code', 'go.sum', 'mise.toml'):
            (self.root / filename).write_text('changed')
            self.commit(filename)
            run.run(['core'])
        keys = {r['groups']['core']['identity'] for r in self.records()}
        self.assertEqual(len(keys), 4)

    def test_aggregate_and_metadata_cannot_cross_architectures(self):
        with patch.object(run, 'GROUPS', ('core',)):
            run.run(run.GROUPS)
            key = run.metadata_key(self.root)
            self.assertTrue(run.status())
            platform, cpus, policy = run.RUNNER_ENVIRONMENT
            other = 'linux/arm64' if platform == 'linux/amd64' else 'linux/amd64'
            with patch.object(run, 'RUNNER_ENVIRONMENT', (other, cpus, policy)):
                self.assertNotEqual(key, run.metadata_key(self.root))
                self.assertFalse(run.status())

    def test_unrelated_documentation_reuses_evidence(self):
        run.run(['core'])
        (self.root / 'README.md').write_text('documentation only')
        self.commit('docs')
        run.run(['core'])
        self.assertEqual(sum(r['groups']['core']['provenance'] == 'reused'
            for r in self.records()), 1)

    def test_evidence_survives_checkout_removal(self):
        import shutil
        run.run(['core'])
        record = self.records()[0]['groups']['core']
        shutil.rmtree(self.root)
        receipt = self.state / 'receipts' / (record['identity'] + '.json')
        self.assertIsNotNone(run.reusable(receipt, record['identity']))

    def test_retention_keeps_recent_evidence(self):
        run.run(['core'])
        run.prune()
        self.assertEqual(len(self.records()), 1)
        (self.state / 'config.json').write_text('{"retention_bytes": 0}')
        run.prune()
        self.assertEqual(self.records(), [])

    def test_targeted_success_requires_complete_aggregate(self):
        run.run(['core'])
        with patch.object(run, 'GROUPS', ('core',)):
            self.assertFalse(run.status())
            run.run(run.GROUPS)
            self.assertTrue(run.status())
            self.git('commit', '--allow-empty', '-qm', 'history only')
            self.assertTrue(run.status())

    def test_host_formatter_ignores_external_symlink(self):
        script = Path(__file__).with_name('format.py')
        outside = Path(self.temp.name) / 'outside.go'
        outside.write_text('package outside;var X=1\n')
        (self.root / 'linked.go').symlink_to(outside)
        local = self.root / 'local.go'
        local.write_text('package local;var X=1\n')
        original = outside.read_bytes()
        before = local.read_bytes()
        check = subprocess.run([sys.executable, str(script), '--root', str(self.root), '--check'])
        self.assertNotEqual(check.returncode, 0)
        self.assertEqual(local.read_bytes(), before)
        subprocess.run([sys.executable, str(script), '--root', str(self.root)], check=True)
        self.assertNotEqual(local.read_bytes(), before)
        self.assertEqual(outside.read_bytes(), original)

    def test_failure_has_artifacts_and_no_receipt(self):
        self.exit_code = 42
        with self.assertRaises(RuntimeError):
            run.run(['core'])
        self.assertFalse(list((self.state / 'receipts').glob('*.json')))
        record = self.records()[0]
        self.assertEqual(record['status'], 'incomplete')
        self.assertTrue(list((self.state / 'runs').glob('*/core/stderr.log')))

    def test_failed_force_revokes_previous_success(self):
        run.run(['core'])
        key = self.records()[0]['groups']['core']['identity']
        receipt = self.state / 'receipts' / (key + '.json')
        self.exit_code = 42
        with self.assertRaisesRegex(RuntimeError, 'core failed'):
            run.run(['core'], force=True)
        self.assertFalse(receipt.exists())

    def test_aggregate_refuses_changed_head(self):
        original = run.artifact_digest
        def change_head(output):
            self.git('commit', '--allow-empty', '-qm', 'concurrent change')
            return original(output)
        with patch.object(run, 'artifact_digest', side_effect=change_head):
            with self.assertRaisesRegex(RuntimeError, 'HEAD changed'):
                run.run(['core'])
        self.assertEqual(self.records()[0]['status'], 'incomplete')

    def test_snapshot_rejects_external_symlink(self):
        (self.root / 'escape').symlink_to('/etc/passwd')
        self.commit('external link')
        with tempfile.TemporaryDirectory() as target:
            with self.assertRaisesRegex(RuntimeError, 'escapes'):
                run.snapshot('HEAD', Path(target))

    def test_prune_preserves_active_runs(self):
        import fcntl
        run.run(['core'])
        (self.state / 'config.json').write_text('{"retention_days": 0}')
        directory = next((self.state / 'runs').iterdir())
        with (directory / 'active.lock').open('a') as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            run.prune()
            self.assertTrue(directory.exists())
        run.prune()
        self.assertFalse(directory.exists())
        self.assertFalse(list((self.state / 'receipts').glob('*.json')))

    def test_slot_released_when_owner_is_killed(self):
        run.SCHEDULER.mkdir(parents=True)
        (run.SCHEDULER / 'config.json').write_text('{"slots": 1}')
        code = '''import pathlib, sys, time
sys.path.insert(0, sys.argv[1])
import run
run.SCHEDULER = pathlib.Path(sys.argv[2])
with run.slot():
 print("held", flush=True)
 time.sleep(60)
'''
        child = subprocess.Popen([sys.executable, '-c', code,
            str(Path(__file__).parent), str(run.SCHEDULER)], stdout=subprocess.PIPE, text=True)
        try:
            self.assertEqual(child.stdout.readline().strip(), 'held')
            child.kill()
            child.wait(timeout=5)
            with run.slot():
                pass
        finally:
            if child.poll() is None:
                child.kill()
                child.wait()
            child.stdout.close()

    def enable_package_receipts(self):
        config = self.root / 'scripts/validation/groups.json'
        config.write_text(json.dumps({'core': {'inputs': ['internal/**'],
            'packages': ['internal/a', 'internal/b', 'internal/c'], 'package_receipts': True}}))
        for name in ('a', 'b', 'c'):
            package = 'internal/' + name
            directory = self.root / package
            directory.mkdir(parents=True)
            (directory / 'code.go').write_text('package ' + name)
            (directory / 'code_test.go').write_text('package ' + name)
            self.inventory[package] = [package + '/**']
        self.inventory['internal/a'].extend(['internal/b/code.go', 'internal/b/testdata/**'])
        self.commit('package receipts')

    def test_batches_only_invalid_packages_and_retains_dependency_evidence(self):
        self.enable_package_receipts()
        run.run(['core'])
        self.assertEqual(self.records()[0]['groups']['core']['executed_packages'],
                         ['internal/a', 'internal/b', 'internal/c'])
        for name, expected in [('internal/b/code_test.go', ['internal/b']),
                               ('internal/b/code.go', ['internal/a', 'internal/b']),
                               ('internal/c/testdata/new.json', ['internal/c'])]:
            path = self.root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text('changed')
            self.commit(name)
            run.run(['core'])
            latest = max(self.records(), key=lambda record: Path(record['groups']['core']['artifacts']).stat().st_mtime)
            self.assertEqual(latest['groups']['core']['executed_packages'], expected)
            selection = json.loads((Path(latest['groups']['core']['artifacts']) / 'selection.json').read_text())
            self.assertEqual(selection, {'args': [], 'packages': expected})

    def test_package_status_offline_and_missing_member_cannot_certify(self):
        self.enable_package_receipts()
        with patch.object(run, 'GROUPS', ('core',)):
            run.run(['core'])
            with patch.object(run, 'execute', side_effect=AssertionError('status started a container')):
                self.assertTrue(run.status())
            group = self.records()[0]['groups']['core']
            member = group['members']['internal/a']['identity']
            (self.state / 'receipts' / (member + '.json')).unlink()
            self.assertFalse(run.status())

    def test_forced_package_failure_revokes_aggregate_members(self):
        self.enable_package_receipts()
        with patch.object(run, 'GROUPS', ('core',)):
            run.run(['core'])
            self.assertTrue(run.status())
            with patch.object(run, 'execute', side_effect=RuntimeError('forced failure')):
                with self.assertRaisesRegex(RuntimeError, 'forced failure'):
                    run.run(['core'], force=True)
            self.assertFalse(run.status())

    def test_missing_metadata_cannot_certify_or_start_a_container(self):
        self.enable_package_receipts()
        with patch.object(run, 'GROUPS', ('core',)):
            run.run(['core'])
            for path in (self.state / 'runs').glob('*/metadata/packages.json'):
                path.unlink()
            with patch.object(run, 'execute', side_effect=AssertionError('status started a container')):
                self.assertFalse(run.status())

    def test_extended_always_forced_and_separate_from_required_coverage(self):
        with patch.object(sys, 'argv', ['run.py', 'extended']), \
                patch.object(run, 'run') as execute:
            run.main()
            execute.assert_called_once_with(['extended'], force=True)
        run.run(['extended'], force=True)
        self.assertEqual(self.records()[0]['coverage'], 'targeted')
        self.assertFalse(list((self.state / 'aggregates').glob('*.json')))

    def test_cancelled_package_run_cannot_restore_success(self):
        self.enable_package_receipts()
        with patch.object(run, 'GROUPS', ('core',)):
            run.run(['core'])
            with patch.object(run, 'execute', side_effect=KeyboardInterrupt):
                with self.assertRaises(KeyboardInterrupt):
                    run.run(['core'], force=True)
            self.assertFalse(run.status())
            self.assertEqual(sum(record['status'] == 'incomplete' for record in self.records()), 1)

    def test_identical_concurrent_runs_share_completed_evidence(self):
        in_flight, finish = Event(), Event()

        def execute(*args):
            in_flight.set()
            self.assertTrue(finish.wait(10), 'test did not release the running check')
            return self.compose(*args)

        self.container.side_effect = execute
        with ThreadPoolExecutor(max_workers=2) as pool:
            first = pool.submit(run.run, ['core'])
            self.assertTrue(in_flight.wait(10), 'first check did not start')
            second = pool.submit(run.run, ['core'])
            finish.set()
            self.assertEqual(first.result(10), second.result(10))
        self.container.assert_called_once()
        self.assertEqual({r['groups']['core']['provenance'] for r in self.records()}, {'executed', 'reused'})

    def test_installer_applies_to_build_inputs_and_can_run_on_demand(self):
        config = self.root / 'scripts/validation/groups.json'
        config.write_text(json.dumps({'installer': {'inputs': ['code']}}))
        self.commit('installer rules')
        self.git('update-ref', 'refs/remotes/origin/main', 'HEAD')
        (self.root / 'README.md').write_text('documentation only')
        self.commit('docs')
        with patch.object(run, 'GROUPS', ('installer',)):
            run.run(run.GROUPS)
            self.assertTrue(run.status())
        self.container.assert_not_called()
        run.run(['installer'])
        self.container.assert_called_once()
        (self.root / 'code').write_text('new installer input')
        self.commit('installer change')
        with patch.object(run, 'GROUPS', ('installer',)):
            run.run(run.GROUPS)
            self.assertTrue(run.status())
        self.assertEqual(self.container.call_count, 2)


if __name__ == '__main__':
    unittest.main()
