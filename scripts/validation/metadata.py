#!/usr/bin/env python3
"""Translate Go's in-container package graph into receipt inputs and resources."""
import json
from pathlib import Path
import re
import subprocess


PRODUCTION = ('GoFiles', 'CgoFiles', 'CFiles', 'CXXFiles', 'HFiles', 'SFiles', 'SysoFiles', 'EmbedFiles')
TEST_FILES = ('TestGoFiles', 'XTestGoFiles')
TEST_INPUTS = (*TEST_FILES, 'TestEmbedFiles', 'XTestEmbedFiles')
SQLITE_TESTKIT_MEMBERS = {
    'Each', 'EachWith', 'EachDeployed', 'EachDeployedWith', 'NewSQLite', 'NewDeployedSQLite',
    'CheapHash', 'Clock', 'Env', 'Google', 'NewClock', 'Options', 'PNG', 'Password',
}


def decode_stream(text):
    decoder = json.JSONDecoder()
    whitespace = re.compile(r'\s*')
    offset = whitespace.match(text).end()
    while offset < len(text):
        value, end = decoder.raw_decode(text, offset)
        yield value
        offset = whitespace.match(text, end).end()


def original_packages(records):
    # Test variants are synthetic packages. Follow the original package's test
    # imports, then only production imports of dependencies. A dependency's
    # tests do not participate in this package's test binary.
    return {p['ImportPath']: p for p in records
            if not p.get('ForTest') and not p['ImportPath'].endswith('.test')}


def imports(package, tests):
    production = package.get('Imports', [])
    if tests:
        return [*production, *package.get('TestImports', []), *package.get('XTestImports', [])]
    return production


def package_graph(records, root):
    packages = original_packages(records)
    for name, package in packages.items():
        if not package.get('Module', {}).get('Main'):
            continue
        directory = str(Path(package['Dir']).relative_to(root))
        visited = set()
        dependencies = []

        def visit(import_path, tests=False):
            if import_path in visited or import_path not in packages:
                return
            visited.add(import_path)
            node = packages[import_path]
            if node.get('Module', {}).get('Main'):
                dependencies.append((node, tests))
            for dependency in imports(node, tests):
                visit(dependency)

        visit(name, tests=True)
        module = package['Module']['Path']
        if directory == 'e2e':
            # E2E launches the web binary without importing its package.
            visit(module + '/cmd/arto')
        yield directory, module, dependencies


def package_inputs(records, root):
    result = {}
    for directory, _, dependencies in package_graph(records, root):
        files = set()
        for node, tests in dependencies:
            base = Path(node['Dir']).relative_to(root)
            fields = (*PRODUCTION, *TEST_INPUTS) if tests else PRODUCTION
            for field in fields:
                files.update(str(base / file) for file in node.get(field, []))
            # Fixtures can be opened dynamically and need not be embedded.
            files.add(str(base / 'testdata/**'))
        if any(file.startswith('internal/ui/') for file in files):
            # Generated asset names change between builds. Track the sources
            # of both bundles, including shared icons, tokens and fonts.
            files = {file for file in files if not file.startswith('internal/ui/static/spa/')}
            files.discard('internal/ui/static/css/app.css')
            files.update(('frontend/**', 'internal/ui/css/**', 'internal/ui/icons/**',
                          'internal/ui/static/fonts/**', 'internal/ui/static/js/**', 'internal/**/templates/**',
                          'cmd/devui/templates/**', 'scripts/ci/css.sh'))
        result[directory] = sorted(files)
    return result


def testkit_needs_postgres(package, tests, testkit):
    # Most testkit users are SQLite-only, even though testkit imports storetest.
    # A new member or an import we cannot classify conservatively uses Postgres.
    declaration = re.compile(r'^\s*(?:import\s+)?(?:(\w+|\.)\s+)?["`]'
                             + re.escape(testkit) + r'["`]', re.MULTILINE)
    fields = ('GoFiles', 'CgoFiles', *TEST_FILES) if tests else ('GoFiles', 'CgoFiles')
    found = False
    for field in fields:
        for name in package.get(field, []):
            source = (Path(package['Dir']) / name).read_text()
            match = declaration.search(source)
            if not match:
                continue
            found = True
            alias = match[1] or 'testkit'
            if alias == '.':
                return True
            members = re.findall(r'\b' + re.escape(alias) + r'\s*\.\s*(\w+)', source)
            if set(members) - SQLITE_TESTKIT_MEMBERS:
                return True
    return not found


def package_resources(records, root):
    result = {}
    for directory, module, dependencies in package_graph(records, root):
        resources = set()
        testkit = module + '/internal/testkit'
        storetest = module + '/internal/store/storetest'
        for package, tests in dependencies:
            name = package['ImportPath']
            references = imports(package, tests)
            if name == module + '/internal/ui':
                resources.add('ui')
            if module + '/internal/blob/s3test' in references:
                resources.add('s3')
            if name != testkit and storetest in references:
                resources.add('postgres')
            if 'postgres' not in resources and testkit in references and testkit_needs_postgres(package, tests, testkit):
                resources.add('postgres')
        if directory == 'e2e':
            resources.update(('ui', 'e2e', 'postgres', 's3'))
        elif directory in ('internal/ui', 'internal/web'):
            resources.update(('browser', 'ui'))
        elif directory == 'internal/app':
            resources.add('ui')
        result[directory] = sorted(resources)
    return result


def main():
    output = subprocess.check_output(['go', 'list', '-deps', '-test', '-json', './...'], text=True)
    records = list(decode_stream(output))
    inputs = package_inputs(records, Path.cwd())
    resources = package_resources(records, Path.cwd())
    Path('/artifacts/packages.json').write_text(json.dumps(inputs, sort_keys=True, indent=2) + '\n')
    Path('/artifacts/resources.json').write_text(json.dumps(resources, sort_keys=True, indent=2) + '\n')


if __name__ == '__main__':
    main()
