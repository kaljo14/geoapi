import json
import os
from pathlib import Path
import subprocess
import tempfile

MODELS = ('opencode/hy4-flash-free', 'opencode/deepseek-v4.1-flash-free')
PROMPT = """Triage anonymized Sofia rental data checks. Suggest what a human reviewer
should verify. Identical terms or nearby approximate pins alone cannot prove identity.
Do not infer fraud. Return only a JSON array in input order. For each item return
{"priority":"high" or "medium" or "low","note":"one short actionable English sentence"}.
Inputs: """


class FreeLimit(Exception):
    pass


def parse(output, count):
    parts = []
    for line in output.splitlines():
        event = json.loads(line)
        if event['type'] == 'error':
            error = event['error']
            if error.get('status') == 429 or error.get('type') == 'provider.free-limit':
                raise FreeLimit
            raise ValueError('model error')
        if event['type'] == 'text':
            parts.append(event['part']['text'])
    items = json.loads(''.join(parts))
    if not isinstance(items, list) or len(items) != count:
        raise ValueError('wrong batch size')
    for item in items:
        if (not isinstance(item, dict) or item.get('priority') not in ('low', 'medium', 'high')
                or not isinstance(item.get('note'), str) or not 1 <= len(item['note'].strip()) <= 300):
            raise ValueError('invalid suggestion')
    return items


def investigate(facts):
    for model in MODELS:
        try:
            with tempfile.TemporaryDirectory() as home:
                Path(home, 'opencode.json').write_text(json.dumps({
                    'permission': 'deny', 'autoupdate': False, 'model': model, 'small_model': model
                }))
                # No host credentials, MCP servers, source files or inherited provider keys.
                result = subprocess.run(
                    ['opencode', 'run', '--standalone', '--archived', '--format', 'json',
                     '-m', model, PROMPT + json.dumps(facts)],
                    cwd=home, env={'HOME': home, 'PATH': os.defpath + ':/usr/local/bin:/opt/homebrew/bin'},
                    stdin=subprocess.DEVNULL, capture_output=True, timeout=90, text=True)
                items = parse(result.stdout, len(facts))
                if result.returncode == 0:
                    return model, items
        except (ValueError, KeyError, TypeError, OSError, subprocess.TimeoutExpired):
            continue
    raise RuntimeError('No valid free response')
