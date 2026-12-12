import gzip
import json
import os
import re
import shlex
import shutil
import stat
import statistics
import subprocess as sp
import sys
import tarfile
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path

COMMAND = "/bin/bash /fixture/workload.sh"
WORKLOAD = """set -eu
start=$EPOCHREALTIME
printf '\\nStaging evaluation marker.\\n' >> AGENTS.md
python3 - <<'PY'
from pathlib import Path
original = Path('README.md')
replacement = Path('.staging-eval-readme')
replacement.write_bytes(original.read_bytes() + b'\\nStaging evaluation marker.\\n')
replacement.replace(original)
Path('.env.staging-eval').unlink()
PY
git grep -l -i substrate -- '*.md' >/tmp/staging-eval-grep
GIT_OPTIONAL_LOCKS=0 git -c core.trustctime=false -c core.checkStat=minimal diff --name-status
printf 'WORKLOAD %s %s\\n' "$start" "$EPOCHREALTIME"
"""


def run(*args, **kwargs):
    return sp.run(args, check=True, text=True, **kwargs)


class Provider(BaseHTTPRequestHandler):
    def log_message(self, *_args):
        pass

    def do_POST(self):
        body = self.rfile.read(int(self.headers['Content-Length']))
        if self.headers.get('Content-Encoding') == 'gzip':
            body = gzip.decompress(body)
        request = json.loads(body)
        if self.path.partition('?')[0] == '/v1/messages/count_tokens':
            response = b'{"input_tokens":100}'
            self.send_response(200)
            self.send_header('Content-Type', 'application/json')
            self.send_header('Content-Length', str(len(response)))
            self.end_headers()
            self.wfile.write(response)
            return
        if self.path.partition('?')[0] != '/v1/messages':
            self.send_error(404)
            return
        results = [block for message in request['messages']
                   if isinstance(message['content'], list) for block in message['content']
                   if block.get('type') == 'tool_result']
        tool = next((tool['name'] for tool in request.get('tools', [])
                     if tool.get('name', '').lower().lstrip('_') == 'bash'), None)
        if not results and not tool:
            self.send_error(400, f'No Bash tool: {[item.get("name") for item in request.get("tools", [])]}')
            return
        self.send_response(200)
        self.send_header('Content-Type', 'text/event-stream')
        self.send_header('Connection', 'close')
        self.end_headers()

        def event(kind, **data):
            self.wfile.write(f'event: {kind}\ndata: {json.dumps(dict(type=kind, **data))}\n\n'.encode())

        event('message_start', message=dict(id='msg_staging', type='message', role='assistant',
                                           model=request['model'], content=[], stop_reason=None,
                                           usage=dict(input_tokens=100, output_tokens=1)))
        if results:
            self.server.result = json.dumps(results)
            event('content_block_start', index=0, content_block=dict(type='text', text=''))
            event('content_block_delta', index=0, delta=dict(type='text_delta', text='Evaluation done.'))
        else:
            event('content_block_start', index=0, content_block=dict(type='tool_use', id='toolu_staging',
                                                                     name=tool, input={}))
            event('content_block_delta', index=0, delta=dict(type='input_json_delta',
                  partial_json=json.dumps(dict(command=COMMAND, description='Measure scratch writes'))))
        event('content_block_stop', index=0)
        event('message_delta', delta=dict(stop_reason='end_turn' if results else 'tool_use'),
              usage=dict(output_tokens=20))
        event('message_stop')


def snapshot(path):
    return tuple((path / name).read_bytes() if (path / name).exists() else None
                 for name in ('AGENTS.md', 'README.md', '.env.staging-eval'))


def omp_layout(omp):
    if len(omp.parents) >= 4:
        modules = omp.parents[3]
        entry = omp.relative_to(modules).as_posix()
        if entry in ('@oh-my-pi/pi-coding-agent/dist/cli.js', '@oh-my-pi/pi-coding-agent/scripts/omp'):
            cli = [f'/harness/node_modules/{entry}']
            if omp.name == 'cli.js':
                cli.insert(0, '/harness/bun')
            return modules, cli
    raise SystemExit('This experiment requires the Bun/npm layout for omp')


def exercise(source, revision, claude, omp, bun, repeats):
    omp_modules, omp_cli = omp_layout(Path(omp))
    run('ip', 'link', 'set', 'dev', 'lo', 'up')
    with tempfile.TemporaryDirectory(prefix='substrate-staging-', dir='/tmp') as scratch, \
            HTTPServer(('127.0.0.1', 0), Provider) as server:
        root = Path(scratch)
        fixture, lower = root / 'fixture', root / 'lower'
        fixture.mkdir()
        lower.mkdir()
        env = dict(PATH='/usr/bin:/bin', HOME=scratch, GIT_CONFIG_NOSYSTEM='1')
        commit = run('git', '-C', source, 'rev-parse', '--verify', f'{revision}^{{commit}}',
                     env=env, capture_output=True).stdout.strip()
        archive = root / 'tree.tar'
        with archive.open('wb') as out:
            run('git', '-C', source, 'archive', commit, env=env, stdout=out)
        with tarfile.open(archive) as tree:
            tree.extractall(lower, filter='data')
        (lower / 'AGENTS.md').write_text('Scratch evaluation fixture.\n')
        (lower / '.env.staging-eval').write_text('EVAL=fixture\n')
        run('git', 'init', '-q', lower, env=env)
        run('git', '-C', lower, 'add', '-f', '--', 'README.md', 'AGENTS.md', '.env.staging-eval', env=env)
        run('git', '-C', lower, 'add', '-A', env=env)
        count = len(run('git', '-C', source, 'ls-tree', '-rz', '--name-only', commit,
                        env=env, capture_output=True).stdout.strip('\0').split('\0'))
        print(f'Source: {commit} ({count} tracked paths); {repeats} measured pairs plus one warmup', flush=True)
        before = snapshot(lower)
        marker = b'\nStaging evaluation marker.\n'
        after = (before[0] + marker, before[1] + marker, None)
        (fixture / 'workload.sh').write_text(WORKLOAD)
        (fixture / 'claude.json').write_text(json.dumps({'hooks': {
            event: [{'matcher': 'Bash', 'hooks': [{'type': 'command', 'command':
                     f'cat > /home/eval/{event}.json'}]}] for event in ('PreToolUse', 'PostToolUse')
        }}))
        (fixture / 'observe.ts').write_text('''export default function (pi) {
    for (const event of ["tool_call", "tool_result"])
        pi.on(event, async (data) => { await Bun.write(`/home/eval/${event}.json`, JSON.stringify(data)); });
}
''')
        common = ['bwrap', '--unshare-pid', '--unshare-ipc', '--die-with-parent', '--cap-drop', 'ALL',
                  '--ro-bind', '/usr', '/usr', '--symlink', 'usr/bin', '/bin', '--symlink', 'usr/lib', '/lib',
                  '--symlink', 'usr/lib64', '/lib64', '--dev', '/dev', '--proc', '/proc', '--tmpfs', '/tmp',
                  '--dir', '/run', '--ro-bind', str(fixture), '/fixture', '--clearenv',
                  '--setenv', 'HOME', '/home/eval', '--setenv', 'PATH', '/usr/bin:/bin:/harness',
                  '--setenv', 'SHELL', '/bin/bash', '--setenv', 'LC_ALL', 'C.UTF-8']
        url = f'http://127.0.0.1:{server.server_port}'
        harnesses = {
            'claude': (['--ro-bind', claude, '/harness/claude', '--setenv', 'ANTHROPIC_BASE_URL', url,
                        '--setenv', 'ANTHROPIC_API_KEY', 'local-placeholder',
                        '--setenv', 'CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC', '1'],
                       ['/harness/claude', '--print', '--model', 'claude-sonnet-4-6', '--strict-mcp-config',
                        '--tools', 'Bash', '--allowedTools', f'Bash({COMMAND})', '--setting-sources', '',
                        '--settings', '/fixture/claude.json'], ('PreToolUse', 'PostToolUse')),
            'omp': (['--ro-bind', omp_modules, '/harness/node_modules', '--ro-bind', bun, '/harness/bun'],
                    [*omp_cli,
                     '--print', '--no-session', '--no-extensions', '--extension=/fixture/observe.ts',
                     '--offline', '--tools=bash', '--model=staging/claude-sonnet-4-6'], ('tool_call', 'tool_result')),
        }
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            for name, (options, cli, hooks) in harnesses.items():
                samples = {'direct': [], 'staged': []}
                for pair in range(repeats + 1):
                    for staged in (False, True) if pair % 2 == 0 else (True, False):
                        with tempfile.TemporaryDirectory(dir=root) as trial:
                            dirs = Path(trial)
                            home, disk, upper, work = (dirs / name for name in ('home', 'disk', 'upper', 'work'))
                            home.mkdir()
                            agent = home / '.omp' / 'agent'
                            agent.mkdir(parents=True)
                            (agent / 'models.yml').write_text(f'''providers:
  staging:
    api: anthropic-messages
    baseUrl: {url}
    apiKey: local-placeholder
    models:
      - id: claude-sonnet-4-6
        name: Fixed staging fixture
''')
                            if staged:
                                for path in (disk, upper, work):
                                    path.mkdir()
                                start = time.monotonic()
                                run('mount', '-in', '-t', 'overlay', 'overlay', '-o',
                                    f'userxattr,lowerdir={lower},upperdir={upper},workdir={work}', disk)
                                mount_ms = (time.monotonic() - start) * 1000
                            else:
                                shutil.copytree(lower, disk, symlinks=True)
                                run('git', '-C', disk, 'update-index', '--really-refresh', env=env,
                                    stdout=sp.DEVNULL)
                                mount_ms = 0
                            try:
                                server.result = ''
                                argv = [*common, *options, '--bind', str(home), '/home/eval',
                                        '--bind', str(disk), '/repo', '--chdir', '/repo', '--', *cli,
                                        'Run the fixed shell workload once.']
                                start = time.monotonic()
                                result = sp.run(argv, text=True, capture_output=True, timeout=30)
                                wall_ms = (time.monotonic() - start) * 1000
                                timing = re.findall(r'WORKLOAD (\d+\.\d+) (\d+\.\d+)', server.result)
                                if result.returncode or len(timing) != 1 or 'README.md' not in server.result:
                                    raise RuntimeError(f'{name} failed: {result.stdout}\n{result.stderr}\n{server.result}')
                                if not all((home / f'{hook}.json').is_file() for hook in hooks):
                                    raise RuntimeError(f'{name} did not fire both hooks ({hooks})')
                                if snapshot(disk) != after or snapshot(lower) != before:
                                    raise RuntimeError('Unexpected view or modified lower tree')
                                if staged:
                                    edited = tuple((upper / file).read_bytes() for file in ('AGENTS.md', 'README.md'))
                                    if edited != after[:2]:
                                        raise RuntimeError('Upper does not contain both edited files')
                                    deleted = upper / '.env.staging-eval'
                                    info = deleted.lstat()
                                    if stat.S_ISCHR(info.st_mode) and info.st_rdev == 0:
                                        whiteout = 'char 0:0'
                                    elif 'user.overlay.whiteout' in os.listxattr(deleted):
                                        whiteout = 'user.overlay.whiteout'
                                    else:
                                        raise RuntimeError('Expected an overlay deletion marker')
                                kind = 'staged' if staged else 'direct'
                                tool_ms = (float(timing[0][1]) - float(timing[0][0])) * 1000
                                if pair == 0:
                                    print(f'{name}: {shlex.join(cli)}; {kind} files and hooks verified', flush=True)
                                    if staged:
                                        print(f'{name}: deletion staged as {whiteout}', flush=True)
                                else:
                                    samples[kind].append((mount_ms, wall_ms, tool_ms))
                                    print(f'{name:6} {kind:6} {pair}: mount={mount_ms:.2f} cli={wall_ms:.2f} '
                                          f'workload={tool_ms:.2f} ms', flush=True)
                            finally:
                                if staged:
                                    run('umount', '-n', disk)
                            if staged and (any(disk.iterdir()) or snapshot(lower) != before):
                                raise RuntimeError('Discard check failed')
                run('git', '-C', lower, 'diff', '--exit-code', env=env)
                for kind, rows in samples.items():
                    values = ' '.join(f'{statistics.median(s):.2f} [{min(s):.2f}–{max(s):.2f}]' for s in zip(*rows, strict=True))
                    print(f'{name} {kind}: mount / CLI / workload median [range] ms: {values}', flush=True)
        finally:
            server.shutdown()


if __name__ == '__main__':
    if not 1 <= len(sys.argv) <= 3:
        raise SystemExit('Usage: python3 test/filesystem-staging-eval.py [revision [measured-pairs]]')
    revision = sys.argv[1] if len(sys.argv) >= 2 else 'HEAD'
    repeats = int(sys.argv[2]) if len(sys.argv) >= 3 else 5
    if repeats < 1:
        raise SystemExit('measured-pairs must be positive')
    dependencies = {name: shutil.which(name) for name in ('claude', 'omp', 'bun', 'bwrap', 'ip', 'mount', 'unshare')}
    if missing := [name for name, path in dependencies.items() if not path]:
        raise SystemExit(f'Missing executables: {", ".join(missing)}')
    claude, omp, bun = (Path(dependencies[name]).resolve() for name in ('claude', 'omp', 'bun'))
    code = ('import runpy, sys; runpy.run_path(sys.argv[1])["exercise"]('
            '*sys.argv[2:7], int(sys.argv[7]))')
    os.execv(dependencies['unshare'], ['unshare', '--map-root-user', '--mount', '--net', '--propagation', 'private',
             sys.executable, '-c', code, str(Path(__file__).resolve()), os.getcwd(), revision,
             str(claude), str(omp), str(bun), str(repeats)])
