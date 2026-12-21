import json
import os
import sqlite3
import threading
import time
from contextlib import closing
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.request import urlopen

from agent import investigate, FreeLimit
from rules import inspect

STATE = os.getenv('STATE', 'reviews.sqlite')
RENTALS = os.getenv('RENTALS', 'http://127.0.0.1:18080/api/local/rental-offers')
AI = os.getenv('AI_ENABLED', '1') == '1'
status = {'scan': 'Starting', 'ai': 'Waiting' if AI else 'Disabled'}


def connect():
    db = sqlite3.connect(STATE, timeout=10)
    db.row_factory = sqlite3.Row
    return db


def init(db):
    db.executescript("""
        PRAGMA journal_mode=WAL;
        CREATE TABLE IF NOT EXISTS flags (
          id TEXT PRIMARY KEY, listings TEXT, facts TEXT, active INTEGER DEFAULT 1,
          decision TEXT DEFAULT 'open', model TEXT, priority TEXT, note TEXT,
          attempts INTEGER DEFAULT 0
        );
        CREATE TABLE IF NOT EXISTS reviews (
          id TEXT REFERENCES flags, decision TEXT, at TEXT DEFAULT CURRENT_TIMESTAMP
        );
        CREATE TABLE IF NOT EXISTS runs (
          at TEXT DEFAULT CURRENT_TIMESTAMP, offers INTEGER, findings INTEGER
        );
    """)


def refresh(db, offers, archive=()):
    flags = list(inspect(offers, archive))
    with db:
        db.execute('UPDATE flags SET active=0 WHERE active=1')
        db.executemany("""INSERT INTO flags(id,listings,facts) VALUES (?,?,?)
                        ON CONFLICT(id) DO UPDATE SET active=1,listings=excluded.listings,
                        model=CASE WHEN facts=excluded.facts THEN model END,
                        priority=CASE WHEN facts=excluded.facts THEN priority END,
                        note=CASE WHEN facts=excluded.facts THEN note END,
                        facts=excluded.facts""", flags)
        db.execute('INSERT INTO runs(offers,findings) VALUES (?,?)', (len(offers), len(flags)))
    return len(flags)


def review(db, key, old, decision):
    if decision not in ('open', 'confirmed', 'dismissed'):
        return False
    with db:
        changed = db.execute('UPDATE flags SET decision=? WHERE id=? AND active AND decision=?',
                             (decision, key, old)).rowcount
        if changed:
            db.execute('INSERT INTO reviews(id,decision) VALUES (?,?)', (key, decision))
    return bool(changed)


def enrich(db):
    batch = db.execute("""SELECT facts FROM flags WHERE active AND decision='open'
                          AND note IS NULL GROUP BY facts ORDER BY min(attempts), min(rowid) LIMIT 8""").fetchall()
    if not batch:
        return 'Up to date'
    with db:
        db.executemany("UPDATE flags SET attempts=attempts+1 WHERE active AND facts=? AND note IS NULL",
                       [(r['facts'],) for r in batch])
    model, items = investigate([json.loads(r['facts']) for r in batch])
    with db:
        for row, item in zip(batch, items, strict=True):
            db.execute("""UPDATE flags SET model=?,priority=?,note=?
                          WHERE facts=? AND active AND decision='open' AND note IS NULL""",
                       (model, item['priority'], item['note'], row['facts']))
    return model


def worker():
    with closing(connect()) as db:
        while True:
            try:
                with urlopen(RENTALS, timeout=60) as response:
                    data = json.load(response)
                    offers = data['offers']
                if not isinstance(offers, list):
                    raise ValueError('Invalid data')
                count = refresh(db, offers, data.get('archive', []))
                status['scan'] = 'Current'
                print(f'Inspected {len(offers)} rentals, {count} findings')
            except Exception as exc:
                status['scan'] = 'Refresh failed · showing last successful scan'
                print('Scan failed:', type(exc).__name__)
                time.sleep(60)
                continue
            if AI:
                try:
                    status['ai'] = 'Reviewing'
                    for _ in range(4):
                        status['ai'] = enrich(db)
                        if status['ai'] == 'Up to date':
                            break
                except FreeLimit:
                    status['ai'] = 'Free limit reached · queued for next scan'
                except Exception as exc:
                    status['ai'] = 'Free models unavailable · queued for next scan'
                    print('AI failed:', type(exc).__name__)
                print(status['ai'])
            time.sleep(1800)


class Handler(BaseHTTPRequestHandler):
    def send(self, data, mime='application/json', code=200):
        body = data if isinstance(data, bytes) else json.dumps(data).encode()
        self.send_response(code)
        self.send_header('Content-Type', mime)
        self.send_header('Content-Length', str(len(body)))
        self.send_header('Cache-Control', 'no-store')
        self.send_header('X-Frame-Options', 'DENY')
        self.end_headers()
        self.wfile.write(body)

    def valid(self):
        return self.headers.get('Host') in ('127.0.0.1:8891', 'localhost:8891')

    def do_GET(self):
        if not self.valid():
            return self.send_error(403)
        if self.path == '/':
            return self.send(Path(__file__).with_name('index.html').read_bytes(), 'text/html; charset=utf-8')
        if self.path != '/flags':
            return self.send_error(404)
        with closing(connect()) as db:
            run = db.execute('SELECT * FROM runs ORDER BY rowid DESC LIMIT 1').fetchone()
            rows = db.execute("""SELECT * FROM flags WHERE active ORDER BY
                                 CASE priority WHEN 'high' THEN 0 WHEN 'medium' THEN 1
                                 WHEN 'low' THEN 3 ELSE 2 END,rowid""")
            self.send(dict(**status, run=dict(run) if run else None, flags=[
                dict(dict(r), listings=json.loads(r['listings']), facts=json.loads(r['facts'])) for r in rows]))

    def do_POST(self):
        if (not self.valid() or self.path != '/review' or self.headers.get('X-Inspector') != '1'
                or self.headers.get('Origin') != 'http://' + self.headers['Host']):
            return self.send_error(403)
        try:
            length = int(self.headers['Content-Length'])
            if not 0 < length <= 512:
                raise ValueError
            body = json.loads(self.rfile.read(length))
            with closing(connect()) as db:
                ok = review(db, body['id'], body['decision'], body['action'])
        except (KeyError, ValueError, TypeError, sqlite3.ProgrammingError):
            return self.send_error(400)
        self.send({'ok': ok}, code=200 if ok else 409)


if __name__ == '__main__':
    with closing(connect()) as db:
        init(db)
    threading.Thread(target=worker, daemon=True).start()
    ThreadingHTTPServer(('0.0.0.0' if os.getenv('RENTALS') else '127.0.0.1', 8891), Handler).serve_forever()
