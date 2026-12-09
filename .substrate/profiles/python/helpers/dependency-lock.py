import os
import re
import subprocess
import sys
from fnmatch import fnmatchcase
from functools import cache
from pathlib import Path, PurePosixPath

try:
    import tomllib
except ImportError:
    print('Python dependency-lock consistency requires Python 3.11 or newer (tomllib)', file=sys.stderr)
    sys.exit(2)


def git(*args):
    return subprocess.check_output(('git', *args))


def git_file(revision, path):
    literal = f':(literal){path}'
    if revision:
        listing = git('ls-tree', '-z', revision, '--', literal)
    else:
        listing = git('ls-files', '--stage', '-z', '--', literal)
    if not listing:
        return None
    mode, field, last = listing.partition(b'\t')[0].split()
    if listing.count(b'\0') != 1 or mode not in (b'100644', b'100755') or (field != b'blob' if revision else last != b'0'):
        raise ValueError(f'{path}: expected a tracked regular file')
    return git('cat-file', 'blob', (last if revision else field).decode()).decode()


def name_key(name):
    return re.sub(r'[-_.]+', '-', name).lower()


def requirement_names(dependencies, allow_includes=False):
    for requirement in dependencies:
        if allow_includes and isinstance(requirement, dict) and set(requirement) == {'include-group'}:
            continue
        if not isinstance(requirement, str):
            raise ValueError('expected a dependency requirement string')
        match = re.match(r'\s*([a-zA-Z0-9][a-zA-Z0-9_.-]*)', requirement)
        if match is None:
            raise ValueError(f'invalid dependency requirement: {requirement}')
        yield name_key(match[1])


def declarations(config):
    project = config.get('project', {})
    groups = {('project', ''): set(requirement_names(project.get('dependencies', [])))}
    for group, requirements in project.get('optional-dependencies', {}).items():
        groups['extra', name_key(group)] = set(requirement_names(requirements))
    for group, requirements in config.get('dependency-groups', {}).items():
        groups['dev', name_key(group)] = set(requirement_names(requirements, allow_includes=True))
    tool = config.get('tool', {})
    groups.setdefault(('dev', 'dev'), set()).update(requirement_names(tool.get('uv', {}).get('dev-dependencies', [])))
    poetry = tool.get('poetry', {})
    groups['poetry', 'main'] = {name_key(name) for name in poetry.get('dependencies', {}) if name.lower() != 'python'}
    groups['poetry', 'dev'] = {name_key(name) for name in poetry.get('dev-dependencies', {})}
    for group, details in poetry.get('group', {}).items():
        groups.setdefault(('poetry', name_key(group)), set()).update(name_key(name) for name in details.get('dependencies', {}))
    return groups


def match_parts(path, pattern):
    if not pattern:
        return not path
    if pattern[0] == '**':
        return match_parts(path, pattern[1:]) or bool(path) and match_parts(path[1:], pattern)
    return bool(path) and fnmatchcase(path[0], pattern[0]) and match_parts(path[1:], pattern[1:])


@cache
def read_manifest(path, revision):
    if revision:
        data = git_file(revision, path)
        return tomllib.loads(data) if data is not None else None
    if path.is_symlink() or not path.is_file():
        if path.exists() or path.is_symlink():
            raise ValueError(f'{path}: expected a regular file')
        return None
    return tomllib.loads(path.read_text(encoding='utf-8'))


def workspace(directory, revision):
    for root in directory.parents:
        config = read_manifest(root / 'pyproject.toml', revision) or {}
        workspace_config = config.get('tool', {}).get('uv', {}).get('workspace', {})
        member = directory.relative_to(root)
        included = any(match_parts(member.parts, PurePosixPath(pattern).parts) for pattern in workspace_config.get('members', []))
        excluded = any(match_parts(member.parts, PurePosixPath(pattern).parts) for pattern in workspace_config.get('exclude', []))
        if included and not excluded:
            return root, member.as_posix()
    return directory, '.'


@cache
def read_lock(revision, root):
    path = root / 'uv.lock'
    data = git_file(revision, path)
    if data is None:
        raise ValueError(f'{path}: stage or commit a uv.lock for this workspace; other Python lock formats are not supported')
    try:
        lock = tomllib.loads(data)
    except ValueError as error:
        raise ValueError(f'{path}: {error}') from error
    if lock.get('version') != 1:
        raise ValueError(f'{path}: unsupported uv lockfile version {lock.get("version")}')
    packages = {}
    for package in lock.get('package', []):
        if 'version' in package and 'source' in package:
            packages.setdefault(name_key(package['name']), []).append(package)
    return path, lock, packages


def package_at(packages, config, member):
    project = config.get('project', {})
    if not project.get('name'):
        return None
    records = packages.get(name_key(project['name']), [])
    for record in records:
        source = record['source']
        if any(source.get(kind) == member for kind in ('editable', 'virtual', 'directory')):
            return record
    return None


def group_edges(record, lock, kind, group, virtual_root):
    if record is None:
        if virtual_root and kind == 'dev':
            return lock.get('manifest', {}).get('dependency-groups', {}).get(group, [])
        return []
    if kind == 'project':
        return record.get('dependencies', [])
    key = 'optional-dependencies' if kind == 'extra' else 'dev-dependencies'
    return record.get(key, {}).get(group, [])


def resolves(edges, packages, name):
    for edge in edges:
        if name_key(edge['name']) != name:
            continue
        if any(all(key not in edge or edge[key] == package[key] for key in ('version', 'source')) for package in packages.get(name, [])):
            return True
    return False


def check(path, before, base, revision):
    current = read_manifest(path, revision)
    if current is None:
        return []
    raw = git_file(base, before)
    previous = declarations(tomllib.loads(raw)) if raw is not None else {}
    added = {scope: names - previous.get(scope, set()) for scope, names in declarations(current).items()}
    if not any(added.values()):
        return []
    uv = current.get('tool', {}).get('uv', {})
    if uv.get('managed') is False or any(names for (kind, _), names in added.items() if kind == 'poetry'):
        raise ValueError('the new dependency declaration is not managed by uv; only uv.lock is supported')
    root, member = workspace(path.parent, revision)
    lock_path, lock, packages = read_lock(revision, root)
    record = package_at(packages, current, member)
    virtual_root = member == '.' and not current.get('project')
    findings = []
    for (kind, group), names in added.items():
        if not names:
            continue
        edges = group_edges(record, lock, kind, group, virtual_root)
        for name in sorted(names):
            if not resolves(edges, packages, name):
                label = f'{kind}/{group}' if group else kind
                findings.append(f'{path}: new {label} dependency {name} does not resolve for this workspace in {lock_path}')
    return findings


def main():
    base, revision = sys.argv[1:]
    rc = 0
    paths = iter(sys.stdin.buffer.read().split(b'\0')[:-1])
    for before, binary_name in zip(paths, paths, strict=True):
        path = Path(os.fsdecode(binary_name))
        try:
            findings = check(path, Path(os.fsdecode(before)), base, revision)
            for message in findings:
                print(message, file=sys.stderr)
            if findings:
                rc = max(rc, 1)
        except (AttributeError, KeyError, OSError, TypeError, ValueError, subprocess.CalledProcessError) as error:
            print(f'{path}: {error}', file=sys.stderr)
            rc = 2
    return rc


if __name__ == '__main__':
    sys.exit(main())
