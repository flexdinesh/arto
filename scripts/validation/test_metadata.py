"""Dependency receipts must follow the test binary's actual inputs."""
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import metadata
import run
import selection


class MetadataTest(unittest.TestCase):
    def records(self):
        def package(name, **extra):
            return dict(ImportPath='example/' + name, Dir='/src/' + name,
                        Module={'Main': True, 'Path': 'example'}, GoFiles=['code.go'], **extra)
        return [package('internal/consumer', Imports=['example/internal/dependency'],
                        TestImports=['example/internal/helper'], TestGoFiles=['code_test.go'],
                        TestEmbedFiles=['cases/test.txt']),
                package('internal/dependency', EmbedFiles=['assets/runtime.txt'], TestGoFiles=['unused_test.go'],
                        CgoFiles=['bridge.go'], CFiles=['bridge.c'], HFiles=['bridge.h']),
                package('internal/helper'), package('internal/unrelated')]

    def test_graph_includes_test_imports_embeds_fixtures_but_not_dependency_tests(self):
        inputs = metadata.package_inputs(self.records(), Path('/src'))['internal/consumer']
        for name in ('internal/consumer/code_test.go', 'internal/consumer/cases/test.txt',
                     'internal/dependency/code.go', 'internal/dependency/assets/runtime.txt',
                     'internal/dependency/bridge.go', 'internal/dependency/bridge.c', 'internal/dependency/bridge.h',
                     'internal/dependency/testdata/**', 'internal/helper/code.go'):
            self.assertIn(name, inputs)
        self.assertNotIn('internal/dependency/unused_test.go', inputs)
        self.assertNotIn('internal/unrelated/code.go', inputs)

    def test_synthetic_test_variants_do_not_replace_original_graph(self):
        records = self.records()
        variant = dict(records[0], ImportPath='example/internal/consumer [example/internal/consumer.test]',
                       ForTest='example/internal/consumer', GoFiles=['wrong.go'])
        self.assertEqual(metadata.package_inputs(records, Path('/src')),
                         metadata.package_inputs([*records, variant], Path('/src')))

    def test_e2e_tracks_built_programs_without_their_tests(self):
        records = [dict(ImportPath='example/' + name, Dir='/src/' + name,
                        Module={'Main': True, 'Path': 'example'}, GoFiles=['main.go'],
                        TestGoFiles=['main_test.go']) for name in ('e2e', 'cmd/arto')]
        files = metadata.package_inputs(records, Path('/src'))['e2e']
        self.assertIn('cmd/arto/main.go', files)
        self.assertNotIn('cmd/arto/main_test.go', files)

    def test_decode_real_go_json_stream(self):
        values = [{'ImportPath': 'one'}, {'ImportPath': 'two'}]
        self.assertEqual(list(metadata.decode_stream('\n'.join(map(json.dumps, values)))), values)

    def test_selection_retains_filters_and_exact_batch(self):
        with patch.dict(selection.os.environ, {
                'ARTO_VALIDATION_TEST_ARGS': '["-run", "TestBoundary"]',
                'ARTO_VALIDATION_PACKAGES': '["internal/consumer", "internal/helper"]'}):
            self.assertEqual(selection.arguments('application'),
                             ['./internal/consumer', './internal/helper', '-run', 'TestBoundary'])

    def test_standard_selection_preserves_filters_with_go_binary_flags(self):
        self.assertEqual(selection.split_standard([
            './internal/consumer/...', './internal/helper', '-run', 'TestBoundary',
            '-skip=TestSlow', '-short=false', '-count=1', '-v',
        ]), (['./internal/consumer/...', './internal/helper'],
             ['-test.run=TestBoundary', '-test.skip=TestSlow', '-test.short=false',
              '-test.count=1', '-test.v=test2json']))
        for arguments in (['./internal/helper', '-cover'], ['./internal/helper', '-args', '-custom'],
                          ['./internal/helper', '-run'], ['-run', 'TestBoundary', './internal/helper']):
            self.assertIsNone(selection.split_standard(arguments), arguments)

    def test_resource_selection_follows_test_helpers_but_skips_sqlite_only_postgres(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            def package(name, **extra):
                return dict(ImportPath='example/' + name, Dir=str(root / name),
                            Module={'Main': True, 'Path': 'example'}, **extra)

            records = [
                package('internal/ui'),
                package('internal/web', Imports=['example/internal/ui']),
                package('internal/testkit', Imports=['example/internal/store/storetest']),
                package('internal/store/storetest'),
                package('internal/blob/s3test'),
                package('internal/blob', XTestImports=['example/internal/blob/s3test']),
                package('internal/app', TestImports=['example/internal/store/storetest']),
                package('cmd/example', Imports=['example/internal/ui', 'example/internal/blob']),
                package('e2e'),
            ]
            for name, helper in (('sqlite', 'EachDeployed'), ('postgres', 'EachEngineDeployed')):
                directory = root / name
                directory.mkdir()
                (directory / 'fixture_test.go').write_text(
                    'package fixture\nimport fixturekit "example/internal/testkit"\n'
                    f'var fixture = fixturekit.{helper}\n')
                records.append(package(name, TestImports=['example/internal/testkit'],
                                       TestGoFiles=['fixture_test.go']))

            resources = metadata.package_resources(records, root)
            self.assertEqual(resources['sqlite'], [])
            self.assertEqual(resources['postgres'], ['postgres'])
            self.assertEqual(resources['internal/app'], ['postgres', 'ui'])
            self.assertEqual(resources['internal/ui'], ['browser', 'ui'])
            self.assertEqual(resources['internal/web'], ['browser', 'ui'])
            self.assertEqual(resources['internal/blob'], ['s3'])
            self.assertEqual(resources['cmd/example'], ['ui'])
            self.assertEqual(resources['e2e'], ['e2e', 'postgres', 's3', 'ui'])

    def test_ui_receipts_follow_sources_instead_of_generated_hashes(self):
        records = [dict(ImportPath='example/' + name, Dir='/src/' + name,
                        Module={'Main': True, 'Path': 'example'}, GoFiles=['main.go'])
                   for name in ('e2e', 'cmd/arto', 'internal/ui', 'internal/other')]
        records[1]['Imports'] = ['example/internal/ui']
        records[2]['EmbedFiles'] = ['static/css/app.css', 'static/spa/assets/main-123.js']
        inventory = metadata.package_inputs(records, Path('/src'))
        self.assertFalse(any(name.startswith('internal/ui/static/spa/') for name in inventory['e2e']))
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            config = root / 'scripts/validation/groups.json'
            config.parent.mkdir(parents=True)
            config.write_bytes(Path(__file__).with_name('groups.json').read_bytes())

            def digests():
                return {package: run.digest_paths(root, run.package_paths(root, package, inventory))
                        for package in inventory}

            for file in ('frontend/pnpm-lock.yaml', 'frontend/src/main.tsx', 'frontend/api/openapi.json',
                         'internal/ui/icons/arto/test.svg', 'internal/ui/css/tokens.css',
                         'internal/ui/static/js/clipboard.js'):
                before = digests()
                groups = ('workflow', 'frontend', 'lint', 'images', 'installer', 'extended')
                previous = {group: run.input_digest(root, group) for group in groups}
                path = root / file
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text('changed')
                after = digests()
                self.assertEqual({key for key in after if before[key] != after[key]},
                                 {'e2e', 'cmd/arto', 'internal/ui'}, file)
                for group in groups:
                    self.assertNotEqual(previous[group], run.input_digest(root, group), (file, group))

    def test_package_digest_invalidation_matrix(self):
        inventory = metadata.package_inputs(self.records(), Path('/src'))
        with tempfile.TemporaryDirectory() as temp:
            source = Path(temp)
            config = source / 'scripts/validation/groups.json'
            config.parent.mkdir(parents=True)
            config.write_text(json.dumps({'foreign_reads': {'internal/consumer': ['plugins/**']}}))
            for paths in inventory.values():
                for name in paths:
                    if '*' in name:
                        continue
                    path = source / name
                    path.parent.mkdir(parents=True, exist_ok=True)
                    path.write_text('first')
            def digest():
                return run.digest_paths(source, run.package_paths(source, 'internal/consumer', inventory))
            original = digest()
            for name in ('README.md', 'internal/unrelated/code.go', 'internal/dependency/unused_test.go'):
                (source / name).write_text('unrelated')
                self.assertEqual(digest(), original, name)
            for name in ('internal/consumer/code_test.go', 'internal/dependency/code.go',
                         'internal/dependency/assets/runtime.txt', 'internal/consumer/cases/test.txt',
                         'internal/dependency/testdata/new.json', 'plugins/arto/plugin.json',
                         'go.sum', 'go.mod'):
                before = digest()
                path = source / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text('changed')
                self.assertNotEqual(digest(), before, name)

    def test_workflow_tests_docs_and_extended_changes_do_not_invalidate_packages(self):
        with tempfile.TemporaryDirectory() as temp:
            source = Path(temp)
            config = source / 'scripts/validation/groups.json'
            config.parent.mkdir(parents=True)
            config.write_text('{}')
            inventory = {'internal/example': []}
            def digest():
                return run.digest_paths(source, run.package_paths(source, 'internal/example', inventory))
            before = digest()
            for name in ('README.md', 'scripts/validation/README.md',
                         'scripts/validation/extended.sh', 'scripts/validation/test_workflow.py',
                         'scripts/validation/test_compose.py'):
                path = source / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text('changed')
                self.assertEqual(before, digest(), name)

    def test_foreign_read_contracts_invalidate_owning_packages(self):
        config_path = Path(__file__).with_name('groups.json')
        with tempfile.TemporaryDirectory() as temp:
            source = Path(temp)
            config = source / 'scripts/validation/groups.json'
            config.parent.mkdir(parents=True)
            config.write_bytes(config_path.read_bytes())
            cases = [('internal/app', 'internal/other/new.go'),
                     ('internal/app', 'compose.dev.yml'),
                     ('internal/ui', 'internal/web/templates/artifact.html'),
                     ('internal/ui', 'cmd/devui/devui.css'),
                     ('internal/ui', 'Dockerfile')]
            inventory = {package: [] for package, _ in cases}
            for package, name in cases:
                before = run.digest_paths(source, run.package_paths(source, package, inventory))
                path = source / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text('changed')
                after = run.digest_paths(source, run.package_paths(source, package, inventory))
                self.assertNotEqual(before, after, (package, name))

    def test_selected_source_carries_config_identity_dependency_closure(self):
        with tempfile.TemporaryDirectory() as temp:
            source = Path(temp) / 'source'
            config = source / 'scripts/validation/groups.json'
            config.parent.mkdir(parents=True)
            config.write_text(json.dumps({'core': {'inputs': ['internal/config/**']}}))
            files = ['internal/config/config.go', 'internal/identity/service.go',
                     'internal/store/migrations/0001_init.sql']
            for name in files:
                path = source / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text('source')
            target = Path(temp) / 'selected'
            run.select_source(source, 'core', target, {'internal/config': files}, ['internal/config'])
            for name in files:
                self.assertEqual((target / name).read_text(), 'source')

    def test_metadata_key_reuses_docs_and_asset_edits_but_detects_new_embeds(self):
        with tempfile.TemporaryDirectory() as temp:
            source = Path(temp)
            asset = source / 'internal/ui/static/a.txt'
            asset.parent.mkdir(parents=True)
            asset.write_text('first')
            before = run.metadata_key(source)
            asset.write_text('second')
            (source / 'README.md').write_text('docs')
            self.assertEqual(before, run.metadata_key(source))
            (asset.parent / 'new.txt').write_text('new embedded input')
            self.assertNotEqual(before, run.metadata_key(source))


if __name__ == '__main__':
    unittest.main()
