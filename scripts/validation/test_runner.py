import importlib.util
from pathlib import Path
import subprocess
import tempfile
import unittest

spec = importlib.util.spec_from_file_location('runner', Path(__file__).with_name('run.py'))
runner = importlib.util.module_from_spec(spec)
spec.loader.exec_module(runner)

class SnapshotTest(unittest.TestCase):
    def test_objects_ignore_archive_attributes_and_untracked_files(self):
        with tempfile.TemporaryDirectory() as root, tempfile.TemporaryDirectory() as target:
            repo = Path(root)
            old_root = runner.ROOT
            runner.ROOT = repo
            try:
                def git(*args):
                    return subprocess.check_output(['git', '-c', 'user.name=Test', '-c', 'user.email=test@example.com', *args], cwd=repo)
                git('init', '-q')
                (repo / '.gitattributes').write_text('keep export-ignore\n')
                (repo / 'keep').write_text('$Format:%H$\n')
                (repo / 'executable').write_text('test')
                (repo / 'executable').chmod(0o755)
                (repo / 'link').symlink_to('keep')
                git('add', '.')
                git('commit', '-qm', 'snapshot')
                (repo / 'untracked').write_text('private')
                runner.snapshot('HEAD', Path(target))
                self.assertEqual((Path(target) / 'keep').read_text(), '$Format:%H$\n')
                self.assertTrue((Path(target) / 'link').is_symlink())
                self.assertEqual((Path(target) / 'executable').stat().st_mode & 0o777, 0o755)
                self.assertFalse((Path(target) / 'untracked').exists())
                runner.clean()
                (repo / 'keep').write_text('changed')
                with self.assertRaises(RuntimeError):
                    runner.clean()
            finally:
                runner.ROOT = old_root

    def test_receipts_are_group_and_content_scoped(self):
        self.assertNotEqual(runner.identity('tree', 'core'), runner.identity('tree', 'lint'))
        self.assertNotEqual(runner.identity('tree', 'core'), runner.identity('changed', 'core'))
        self.assertEqual(runner.identity('tree', 'core'), runner.identity('tree', 'core'))

class EvidenceTest(unittest.TestCase):
    def test_image_inputs_track_packaging_but_exclude_tests_and_docs(self):
        import shutil
        with tempfile.TemporaryDirectory() as temp:
            source = Path(temp)
            config = source / 'scripts/validation'
            config.mkdir(parents=True)
            shutil.copyfile(Path(__file__).with_name('groups.json'), config / 'groups.json')
            package = source / 'internal/example'
            package.mkdir(parents=True)
            (package / 'code.go').write_text('package example\n')
            original = runner.input_digest(source, 'images')
            (package / 'code_test.go').write_text('package example\n')
            (source / 'README.md').write_text('documentation')
            self.assertEqual(original, runner.input_digest(source, 'images'))
            for name in ('Dockerfile', '.dockerignore', 'Dockerfile.dockerignore', 'go.sum', 'internal/example/code.go'):
                before = runner.input_digest(source, 'images')
                (source / name).write_text('changed')
                self.assertNotEqual(before, runner.input_digest(source, 'images'), name)

    def test_artifacts_require_logs_and_detect_mutation(self):
        with tempfile.TemporaryDirectory() as temp:
            output = Path(temp) / 'output'
            output.mkdir()
            (output / 'exit-code').write_text('0')
            with self.assertRaises(ValueError):
                runner.artifact_digest(output)
            (output / 'stdout.log').write_text('passed')
            (output / 'stderr.log').write_text('')
            receipt = Path(temp) / 'receipt.json'
            runner.atomic(receipt, {'identity': 'key', 'status': 'passed',
                'artifacts': str(output), 'artifact_hashes': runner.artifact_digest(output)})
            self.assertIsNotNone(runner.reusable(receipt, 'key'))
            (output / 'stdout.log').write_text('altered')
            self.assertIsNone(runner.reusable(receipt, 'key'))

    def test_scoped_inputs_include_config_modes_and_symlinks(self):
        import json
        with tempfile.TemporaryDirectory() as temp:
            source = Path(temp)
            config = source / 'scripts/validation'
            config.mkdir(parents=True)
            (config / 'groups.json').write_text(json.dumps({'core': {'inputs': ['core/**']}}))
            (source / 'core').mkdir()
            file = source / 'core/code.go'
            file.write_text('code')
            original = runner.input_digest(source, 'core')
            (source / 'README.md').write_text('unrelated')
            self.assertEqual(original, runner.input_digest(source, 'core'))
            file.chmod(0o755)
            executable = runner.input_digest(source, 'core')
            self.assertNotEqual(original, executable)
            (source / 'go.sum').write_text('lock')
            locked = runner.input_digest(source, 'core')
            self.assertNotEqual(executable, locked)
            (source / 'core/link').symlink_to('code.go')
            self.assertNotEqual(locked, runner.input_digest(source, 'core'))

    def test_client_does_not_forward_application_secrets(self):
        from unittest.mock import patch
        with patch.dict(runner.os.environ, {'ARTO_SECRET': 'secret', 'GOFLAGS': '-bad'}):
            environment = runner.client_environment()
            self.assertNotIn('ARTO_SECRET', environment)
            self.assertNotIn('GOFLAGS', environment)

if __name__ == '__main__':
    unittest.main()
