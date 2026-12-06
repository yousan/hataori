"""PROPOSED control only. Never run locally; hosted authority must precede use."""
import datetime
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys

H = '6be4c49d1cb06b2ec50d350feb4c21cd2a1b157e'
B = '7ff26a4cec6086743b0431967a50cfbf463af595'
TREE = 'c34e1889ca06b1b48fd2bee1ac4df3a06c5365f8'
PACKAGE_TREE = '184ad715e92456f7186f6db92a0209005eb60e40'
SOURCE = 'cmd/hataori/e2e_supervisor_converse_test.go'
SOURCE_HASH = '072a44de0153e14cceae64b8a6025c249d8fbda24473412d49921b2f5fc4cf38'
PATCH_HASH = '12f48fa0e8d9e27169bc7f407cd74eccc9848609db479b9b3a988fb21f5ce461'
CI_HASH = '26a5f35d05e11d55d544fc0f186d13dac41901eeb315a59e762d8ad6318db001'
TARGET = 'TestConversationIsConfinedWithATokenOfItsOwn'
PACKAGE = 'github.com/yousan/hataori/cmd/hataori'
ROOT = Path(os.environ['GITHUB_WORKSPACE'])
CANDIDATE = ROOT / 'candidate'
CONTROL = ROOT / 'control'
OUT = Path(os.environ['RUNNER_TEMP']) / 'token-1677-proof'

def require(ok, message):
    if not ok:
        raise RuntimeError(message)

def sha(data):
    return hashlib.sha256(data).hexdigest()

def save(name, data):
    (OUT / name).write_text(json.dumps(data, indent=2) + '\n')

def git(*args):
    return subprocess.check_output(['git', '-C', str(CANDIDATE), *args], text=True).strip()

def check():
    require(os.environ.get('GITHUB_ACTIONS') == 'true', 'hosted Actions only')
    require(os.environ.get('RUNNER_ENVIRONMENT') == 'github-hosted', 'no self-hosted runner')
    require(os.environ.get('GITHUB_REPOSITORY') == 'yousan/hataori', 'wrong repository')
    require(os.environ.get('GITHUB_EVENT_NAME') == 'workflow_dispatch', 'manual dispatch only')
    require(os.environ.get('GITHUB_RUN_ATTEMPT') == '1', 'no reruns authorized')
    require(os.environ.get('RUNNER_OS') in ('Linux', 'macOS'), 'wrong OS')
    c = os.environ['CONTROL_COMMIT']
    require(re.fullmatch('[0-9a-f]{40}', c), 'control Git SHA not frozen')
    require(c == os.environ['WORKFLOW_COMMIT'], 'workflow/control SHA mismatch')
    actual = subprocess.check_output(['git', '-C', str(CONTROL), 'rev-parse', 'HEAD'], text=True).strip()
    require(actual == c, 'control checkout mismatch')
    require(os.environ.get('APPROVAL_RECEIPT', '').strip(), 'missing external authority receipt')
    # A nonempty receipt is NOT authorization verification: dispatcher405 must
    # verify its issuer, scope, one-run allowance and hashes before dispatch.
    manifest = (CONTROL / '.github/ci/supervisor-token-measurement-manifest.json').read_bytes()
    require(sha(manifest) == os.environ['CONTROL_DIGEST'], 'control manifest mismatch')
    spec = json.loads(manifest)
    expected = {'.github/workflows/supervisor-token-measurement.yml',
                '.github/ci/supervisor-token-measurement.py'}
    require(set(spec['files']) == expected, 'unexpected control files')
    for path, digest in spec['files'].items():
        require(sha((CONTROL / path).read_bytes()) == digest, 'control file mismatch: ' + path)
    require(git('rev-parse', 'HEAD') == H, 'candidate checkout mismatch')
    require(git('status', '--porcelain') == '', 'candidate checkout changed')
    require(git('rev-parse', 'HEAD^{tree}') == TREE, 'candidate tree mismatch')
    require(git('rev-parse', 'HEAD:cmd/hataori') == PACKAGE_TREE, 'package tree mismatch')
    subprocess.run(['git', '-C', str(CANDIDATE), 'merge-base', '--is-ancestor', B, H], check=True)
    require(sha((CANDIDATE / SOURCE).read_bytes()) == SOURCE_HASH, 'original bytes changed')
    require(sha((CANDIDATE / '.github/workflows/ci.yml').read_bytes()) == CI_HASH, 'setup reference changed')
    # Prevent injected test filters/overlays or concurrency overrides. Match
    # candidate CI defaults; record rather than silently sanitize a mismatch.
    for key in ('GOFLAGS', 'GOMAXPROCS', 'HATAORI_TEST_REAL'):
        require(not os.environ.get(key), 'unexpected execution override: ' + key)

def prepare():
    check()
    raw = (CANDIDATE / SOURCE).read_bytes()
    needle = ('func ' + TARGET + '(t *testing.T) {\n').encode()
    require(raw.count(needle) == 1, 'ambiguous declaration')
    patched = raw.replace(needle, needle + b'\tt.Parallel()\n')
    require(sha(patched) == PATCH_HASH, 'replacement mismatch')
    (OUT / 'replacement.go').write_bytes(patched)
    save('overlay.json', {'Replace': {str(CANDIDATE / SOURCE): str(OUT / 'replacement.go')}})
    save('identity.json', {
        'candidate': H, 'base': B, 'tree': TREE, 'package_tree': PACKAGE_TREE,
        'source_sha256': SOURCE_HASH, 'replacement_sha256': PATCH_HASH,
        'overlay_json_sha256': sha((OUT / 'overlay.json').read_bytes()),
        'environment': {k: os.environ.get(k) for k in (
            'GITHUB_RUN_ID', 'GITHUB_RUN_ATTEMPT', 'GITHUB_SHA', 'WORKFLOW_COMMIT',
            'CONTROL_COMMIT', 'CONTROL_DIGEST', 'APPROVAL_RECEIPT', 'RUNNER_OS',
            'RUNNER_ARCH', 'RUNNER_ENVIRONMENT', 'ImageOS', 'ImageVersion',
            'GOFLAGS', 'GOMAXPROCS')}, 'cpu_count': os.cpu_count(),
        'delta': 'only first-statement t.Parallel() in ' + TARGET})

def stamp(value):
    return datetime.datetime.fromisoformat(value.replace('Z', '+00:00'))

def validate(log):
    events = []
    with log.open() as stream:
        for line in stream:
            if line.strip():
                events.append(json.loads(line))
    require(not any(e['Action'] == 'fail' for e in events), 'test/package failure')
    packages = [e for e in events if e.get('Package') == PACKAGE and not e.get('Test') and e['Action'] == 'pass']
    require(len(packages) == 1, 'missing/nonunique package PASS')
    states = {}
    intervals = {}
    for e in events:
        name = e.get('Test', '')
        if e.get('Package') != PACKAGE or not name or '/' in name:
            continue
        if e['Action'] in ('run', 'pause', 'cont', 'pass', 'fail', 'skip'):
            states.setdefault(name, []).append(e)
    for name, seq in states.items():
        if [e['Action'] for e in seq] == ['run', 'pause', 'cont', 'pass']:
            intervals[name] = (stamp(seq[2]['Time']), stamp(seq[3]['Time']))
    require(TARGET in intervals, 'target not actually parallel and passed')
    begin, end = intervals[TARGET]
    require(begin < end, 'nonpositive target duration')
    peers = []
    for name, (a, b) in intervals.items():
        duration = (min(end, b) - max(begin, a)).total_seconds()
        if name != TARGET and duration > 0:
            peers.append({'test': name, 'cont': a.isoformat(), 'pass': b.isoformat(), 'overlap_seconds': duration})
    require(peers, 'no passing top-level parallel peer with positive overlap')
    return {'target_cont': begin.isoformat(), 'target_pass': end.isoformat(), 'peers': peers,
            'skips': [e for e in events if e['Action'] == 'skip']}

def measure():
    check()
    require(sha((OUT / 'replacement.go').read_bytes()) == PATCH_HASH, 'replacement changed')
    identity = json.loads((OUT / 'identity.json').read_text())
    require(sha((OUT / 'overlay.json').read_bytes()) == identity['overlay_json_sha256'], 'overlay map changed')
    (OUT / 'go-version.txt').write_bytes(subprocess.check_output(['go', 'version']))
    overlay = str(OUT / 'overlay.json')
    cmd = ['go', 'test', '-json', '-count=1', '-timeout', '45m', '-overlay', overlay, './cmd/hataori']
    if os.environ['RUNNER_OS'] == 'Linux':
        cmd[2:2] = ['-p', '1', '-parallel', '8']
        cmd = ['sudo', '--preserve-env=HOME,CI', 'unshare', '--pid', '--fork', '--mount-proc',
               'setpriv', '--reuid=' + str(os.getuid()), '--regid=' + str(os.getgid()), '--init-groups',
               'env', 'PATH=' + os.environ['PATH'], 'LD_LIBRARY_PATH=' + os.environ.get('LD_LIBRARY_PATH', ''),
               'tini', '--'] + cmd
    save('command.json', {'argv': cmd, 'cwd': str(CANDIDATE), 'round_limit': 5})
    ledger = {'os': os.environ['RUNNER_OS'], 'consecutive': 0, 'rounds': []}
    save('ledger.json', ledger)
    for number in range(1, 6):
        record = {'round': number, 'status': 'incomplete', 'exit_code': None}
        ledger['rounds'].append(record)
        save('ledger.json', ledger)
        log, err = OUT / f'round-{number}.jsonl', OUT / f'round-{number}.stderr'
        try:
            check()
            require(sha((OUT / 'replacement.go').read_bytes()) == PATCH_HASH, 'replacement changed')
            require(sha((OUT / 'overlay.json').read_bytes()) == identity['overlay_json_sha256'], 'overlay changed')
            with log.open('wb') as stdout, err.open('wb') as stderr:
                result = subprocess.run(cmd, cwd=CANDIDATE, stdout=stdout, stderr=stderr)
            record['exit_code'] = result.returncode
            require(result.returncode == 0, 'nonzero measured command exit')
            record['intervals'] = validate(log)
            record['status'] = 'valid'
            ledger['consecutive'] += 1
        except Exception as failure:
            record['status'] = 'invalid'
            record['reason'] = str(failure)
            ledger['consecutive'] = 0
            raise
        finally:
            record['sha256'] = {p.name: sha(p.read_bytes()) for p in (log, err) if p.exists()}
            save('ledger.json', ledger)

if __name__ == '__main__':
    OUT.mkdir(parents=True, exist_ok=True)
    try:
        require(len(sys.argv) == 2 and sys.argv[1] in ('prepare', 'measure'), 'wrong command')
        {'prepare': prepare, 'measure': measure}[sys.argv[1]]()
    except Exception as failure:
        save('control-error.json', {'phase': sys.argv[1:], 'error': str(failure), 'acceptance': False})
        raise
