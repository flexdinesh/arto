"""One package selection for preparation and actual execution."""
import json
import os
from pathlib import Path


def arguments(group):
    args = json.loads(os.environ.get('ARTO_VALIDATION_TEST_ARGS', '[]'))
    if not isinstance(args, list) or not all(isinstance(a, str) for a in args):
        raise ValueError('testArgs must be a JSON string array')
    selected = json.loads(os.environ.get('ARTO_VALIDATION_PACKAGES', '[]'))
    if not isinstance(selected, list) or not all(isinstance(p, str) and p and not p.startswith('-') for p in selected):
        raise ValueError('packages must be a JSON string array')
    if selected:
        return ['./' + package for package in selected] + args
    if group in ('test', 'extended'):
        return args or ['./...']
    config = json.loads(Path('scripts/validation/groups.json').read_text())
    return ['./' + package + '/...' for package in config[group]['packages']] + args


def split_standard(args):
    """Return local package patterns and binary flags, or defer to go test."""
    packages, filters = [], []
    remaining = iter(args)
    for arg in remaining:
        if not filters and (arg == '.' or arg.startswith('./')):
            if arg.endswith('.go') or '..' in Path(arg).parts:
                return None
            packages.append(arg)
            continue
        flag, equals, value = arg.partition('=')
        name = flag.removeprefix('--' if flag.startswith('--') else '-').removeprefix('test.')
        if not flag.startswith('-'):
            return None
        if name in ('run', 'skip', 'list', 'count'):
            if not equals:
                value = next(remaining, None)
                if value is None:
                    return None
            if name == 'count' and value != '1':
                return None
            filters.append(f'-test.{name}={value}')
        elif name == 'short' and (not equals or value in ('true', 'false')):
            filters.append(f'-test.short={value if equals else "true"}')
        elif name == 'v' and (not equals or value == 'true'):
            filters.append('-test.v=test2json')
        else:
            return None
    return packages, filters
