"""macOS smoke harness for the existing locked CLI. No host config or API access."""
import http.server
import json
from pathlib import Path
import socketserver
import subprocess
import sys
import tempfile
import threading


BINARY = Path('.bin/out/plane-cli-darwin-arm64').resolve(strict=True)
PROFILE = '''(version 1)
(deny default)
(import "dyld-support.sb")
(allow process-exec (literal (param "BIN")))
(allow file-read* file-map-executable (literal (param "BIN")))
(allow sysctl-read)
(deny network*)'''
PROJECT = '11111111-1111-4111-8111-111111111111'
ITEM = '22222222-2222-4222-8222-222222222222'
PROJECTS = '/api/v1/workspaces/demo/projects/'
ITEMS = PROJECTS + PROJECT + '/work-items/'


def launch(args, mock_port=None):
    profile = PROFILE
    with tempfile.TemporaryDirectory(dir=BINARY.parent.parent) as home:
        env = {'HOME': home, 'TMPDIR': home, 'PLANE_CLI_CONFIG_DIR': home}
        if mock_port is not None:
            # No user-supplied address: the fixture is already listening here.
            profile += f'\n(allow network-outbound (remote ip "localhost:{mock_port}"))'
            env.update(PLANE_CLI_TEST_LAUNCHER='1',
                       PLANE_CLI_LOCAL_BASE_URL=f'http://127.0.0.1:{mock_port}',
                       PLANE_CLI_LOCAL_WORKSPACE='demo', PLANE_CLI_LOCAL_PROJECT=PROJECT,
                       PLANE_CLI_API_KEY='synthetic-not-a-credential')
        return subprocess.run(['/usr/bin/sandbox-exec', '-D', f'BIN={BINARY}', '-p', profile,
                               str(BINARY), *args], cwd=home, env=env, stdin=subprocess.DEVNULL,
                              capture_output=True, timeout=15)


class Fixture(http.server.BaseHTTPRequestHandler):
    timeout = 3

    def log_message(self, *args):
        pass

    def do_GET(self):
        self.server.calls.append(self.path)
        if self.path not in (PROJECTS, ITEMS):
            self.send_error(404)
            return
        row = {'id': PROJECT, 'name': '演示项目'} if self.path == PROJECTS else {
            'id': ITEM, 'name': '合成工作项', 'project': PROJECT, 'sequence_id': 23}
        body = json.dumps({'results': [row], 'next_page_results': False, 'next_cursor': '1:1:0'}).encode()
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def smoke():
    for args in (['version'], ['commands'], ['work-item', 'list', '--help'], ['skill', 'show']):
        result = launch(args)
        assert result.returncode == 0 and not result.stderr, result.stderr
        if args == ['version']:
            data = json.loads(result.stdout)['data']
            assert (data['os'], data['arch']) == ('darwin', 'arm64')
            assert data.get('mode') == 'local-v1-readonly' and data.get('origin') == 'yuemingist/plane-cli'
        elif args == ['commands']:
            data = json.loads(result.stdout)['data']
            assert all(d['versions'] == ['v1'] and d['side_effect'] in ('read', 'none') for d in data)
            assert len(data) == len({tuple(d['path']) for d in data})
            assert len([d for d in data if d['side_effect'] == 'read']) == 106
            assert len([d for d in data if d['side_effect'] == 'none']) == 12
        elif args == ['skill', 'show']:
            data = json.loads(result.stdout)['data']
            assert data['metadata']['mode'] == 'local-v1-readonly'
            assert '@COMMIT@' not in data['content'] and 'v2' not in data['content'].lower()
        else:
            assert b'API v1 only' in result.stdout and b'v2' not in result.stdout
        print('PASS offline:', *args, flush=True)
    # TCPServer avoids HTTPServer's reverse-DNS lookup on the listening address.
    with socketserver.ThreadingTCPServer(('127.0.0.1', 0), Fixture) as server:
        server.calls = []
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            for args, name in [(['project', 'list'], '演示项目'),
                               (['work-item', 'list', '--scope', 'project'], '合成工作项')]:
                result = launch([*args, '--request-timeout', '3s'], server.server_address[1])
                assert result.returncode == 0 and not result.stderr, result.stderr
                data = json.loads(result.stdout)
                assert data['meta']['status'] == 'completed' and data['data']['results'][0]['name'] == name
                print('PASS mock GET:', *args, flush=True)
            assert server.calls == [PROJECTS, ITEMS]
        finally:
            server.shutdown()
            thread.join()


if __name__ == '__main__':
    if sys.argv[1:] == ['native-test']:
        smoke()
    elif sys.argv[1] == 'native' and sys.argv[2:] in (['version'], ['commands'], ['--help'],
                                                      ['work-item', 'list', '--help']):
        proc = launch(sys.argv[2:])
        sys.stdout.buffer.write(proc.stdout)
        sys.stderr.buffer.write(proc.stderr)
        sys.exit(proc.returncode if proc.returncode >= 0 else 128 - proc.returncode)
    else:
        sys.exit('Use native version | commands | --help | work-item list --help, or native-test')
