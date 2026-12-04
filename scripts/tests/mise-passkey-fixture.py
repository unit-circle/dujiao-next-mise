"""Run the real Passkey browser suite against a new local synthetic database."""
from contextlib import closing
from pathlib import Path
import argparse
import hashlib
import json
import os
import secrets
import shutil
import socket
import sqlite3
import subprocess
import sys
import tempfile
import time
import urllib.request


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', required=True, type=Path, help='Locally built fullstack executable')
    parser.add_argument('--browser', required=True, type=Path, help='Local Chromium/Chrome executable')
    parser.add_argument('--playwright', required=True, type=Path, help='Installed playwright-core module directory')
    parser.add_argument('--node', default='node')
    parser.add_argument('--output', type=Path, help='Parent directory for a new private fixture directory')
    args = parser.parse_args()
    try:
        import bcrypt
    except ImportError:
        parser.error('Install the pinned development dependency from scripts/tests/requirements-browser.txt')
    source = Path(__file__).resolve().parents[2]
    binary, browser, playwright = [path.resolve(strict=True) for path in (args.binary, args.browser, args.playwright)]
    assert binary.is_file() and browser.is_file() and playwright.is_dir()
    node = shutil.which(args.node)
    if not node:
        parser.error('Node.js executable not found')
    with socket.socket() as probe:
        probe.bind(('127.0.0.1', 15175))
    if args.output:
        args.output.mkdir(parents=True, exist_ok=True)
    fixture_root = args.output.resolve() if args.output else Path(tempfile.gettempdir()).resolve()
    runtime = fixture_root / ('passkey-local-' + secrets.token_hex(16))
    runtime.mkdir(mode=0o700)
    database = runtime / 'fixture.sqlite'
    password, secret = secrets.token_urlsafe(32), secrets.token_hex(32)
    (runtime / 'config.yml').write_text(
        'passkey:\n  enabled: true\n  rp_id: localhost\n  origin: http://localhost:15175\n'
        'security:\n  login_rate_limit:\n    window_seconds: 60\n    max_attempts: 100\n    block_seconds: 5\n',
        encoding='utf-8')
    env = {**os.environ, 'APP_SECRET_KEY': secrets.token_hex(32), 'JWT_SECRET': secrets.token_hex(32),
           'USER_JWT_SECRET': secret, 'BOOTSTRAP_DEFAULT_ADMIN_USERNAME': 'qa-admin',
           'BOOTSTRAP_DEFAULT_ADMIN_PASSWORD': secrets.token_urlsafe(32), 'SERVER_HOST': '127.0.0.1',
           'SERVER_PORT': '15175', 'SERVER_MODE': 'release', 'DATABASE_DRIVER': 'sqlite', 'DATABASE_DSN': str(database),
           'QUEUE_ENABLED': 'false', 'REDIS_ENABLED': 'false', 'EMAIL_ENABLED': 'false', 'GOMAXPROCS': '2'}
    with (runtime / 'startup-private.log').open('w', encoding='utf-8') as log:
        process = subprocess.Popen([str(binary), '-mode', 'api'], cwd=runtime, env=env,
                                   stdin=subprocess.DEVNULL, stdout=log, stderr=subprocess.STDOUT,
                                   creationflags=subprocess.CREATE_NO_WINDOW if os.name == 'nt' else 0)
        try:
            opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
            for _ in range(100):
                if process.poll() is not None:
                    raise RuntimeError('Isolated backend exited; inspect its private fixture log')
                try:
                    with opener.open('http://localhost:15175/health', timeout=1) as response:
                        if response.status == 200:
                            break
                except OSError:
                    time.sleep(.5)
            else:
                raise RuntimeError('Isolated backend did not become ready')
            with closing(sqlite3.connect(database)) as db, db:
                assert db.execute('select count(*) from users').fetchone()[0] == 0
                for number in (1, 2):
                    db.execute('''insert into users (email,password_hash,display_name,status,email_verified_at,created_at,updated_at)
                                  values (?,?,'Synthetic test user','active',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)''',
                               (f'passkey{number}@example.test', bcrypt.hashpw(password.encode(), bcrypt.gensalt()).decode()))
            qaenv = {**os.environ, 'MISE_QA_PASSWORD': password, 'MISE_QA_JWT_SECRET': secret,
                     'MISE_PREVIEW': 'http://localhost:15175', 'MISE_QA_OUTPUT': str(runtime / 'browser'),
                     'MISE_QA_DATABASE': str(database), 'MISE_QA_PYTHON': sys.executable,
                     'MISE_PLAYWRIGHT': str(playwright), 'MISE_BROWSER': str(browser)}
            subprocess.run([node, str(source / 'scripts/tests/mise-passkey.cjs')], cwd=source, env=qaenv,
                           check=True, timeout=300)
            report = json.loads((runtime / 'browser/results.json').read_text(encoding='utf-8'))
            report.update(binary_sha256=hashlib.sha256(binary.read_bytes()).hexdigest(),
                          production_modified=False, live_supplier_calls=0)
            (runtime / 'results.json').write_text(json.dumps(report, indent=2), encoding='utf-8')
            print(json.dumps({'passed': report['passed'], 'checks': len(report['checks']), 'report': str(runtime / 'results.json')}))
        finally:
            process.terminate()
            try:
                process.wait(timeout=15)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait()


if __name__ == '__main__':
    main()
