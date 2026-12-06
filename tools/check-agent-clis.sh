#!/usr/bin/env bash
# Checks the installed agent CLIs against the versions and formats Loom's
# agent engine was verified with
# (internal/loom/agentengine/compatibility.json). Reads only: no prompt is
# sent and no account is used. Exit status 1 when something needs attention.
set -u
export PATH="$HOME/.local/bin:$HOME/.npm-global/bin:$HOME/.bun/bin:$HOME/.cargo/bin:/usr/local/bin:$PATH"
here="$(cd "$(dirname "$0")/.." && pwd)"
baseline="$here/internal/loom/agentengine/compatibility.json"
status=0
say() { printf '%-12s %-9s %s\n' "$1" "$2" "$3"; }
fail() { say "$1" "FAIL" "$2"; status=1; }
ok() { say "$1" "ok" "$2"; }
verified() { python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["verified"][sys.argv[2]]["version"])' "$baseline" "$1"; }
version() { "$1" --version 2>/dev/null | grep -oE '[0-9]+\.[0-9]+\.[0-9]+' | head -1; }
help_has() { local bin=$1; shift; local h; h="$("$bin" --help 2>&1)"; for f in "$@"; do grep -q -- "$f" <<<"$h" || return 1; done; }

check() {
  local id=$1 bin=$2; shift 2
  if ! command -v "$bin" >/dev/null 2>&1; then say "$id" "missing" "$bin not on PATH"; return; fi
  local v want; v="$(version "$bin")"; want="$(verified "$id")"
  if [ "$v" = "$want" ]; then ok "$id" "$v (verified)"; else say "$id" "changed" "installed $v, verified $want: run the engine tests and update compatibility.json"; status=1; fi
  if help_has "$bin" "$@"; then ok "$id" "launch flags: $*"; else fail "$id" "a launch flag the profile uses is gone: $*"; fi
}

check claude claude --settings --session-id --resume --model --effort --dangerously-skip-permissions --permission-mode
check codex codex --model --config --dangerously-bypass-approvals-and-sandbox
check antigravity agy --conversation --model --effort --dangerously-skip-permissions
check opencode opencode --session --continue
check pi pi --session --continue --model --thinking

# Transcript formats on disk, from the newest conversation of each CLI.
python3 -I - <<'PY' || status=1
import glob, json, os, sqlite3, sys
bad = 0
def newest(pattern):
    files = glob.glob(os.path.expanduser(pattern), recursive=True)
    return max(files, key=os.path.getmtime) if files else None
def report(cli, okay, text):
    global bad
    print(f"{cli:<12} {'ok' if okay else 'FAIL':<9} {text}")
    bad |= not okay
f = newest('~/.claude/projects/*/*.jsonl')
if f:
    types = set()
    for line in open(f, errors='replace'):
        try: types.add(json.loads(line).get('type'))
        except Exception: pass
    report('claude', {'user', 'assistant'} <= types, 'JSONL rows user/assistant in newest transcript')
f = newest('~/.codex/sessions/**/rollout-*.jsonl')
if f:
    kinds = set()
    for line in open(f, errors='replace'):
        try:
            e = json.loads(line); p = e.get('payload') or {}
            kinds.add((e.get('type'), p.get('type'), (p.get('item') or {}).get('type')))
        except Exception: pass
    meta = any(k[0] == 'session_meta' for k in kinds)
    msgs = any(k[1] == 'item_completed' and k[2] in ('UserMessage', 'AgentMessage') for k in kinds) or any(k[1] in ('user_message', 'agent_message') for k in kinds)
    report('codex', meta and msgs, 'rollout session_meta and messages in newest rollout')
f = newest('~/.gemini/antigravity-cli/conversations/*.db')
if f:
    try:
        c = sqlite3.connect('file:' + f + '?mode=ro', uri=True)
        cols = [r[1] for r in c.execute('pragma table_info(steps)')]
        types = {r[0] for r in c.execute('select distinct step_type from steps')}
        known = {14, 15, 17, 23, 101, 132}
        report('antigravity', cols[:2] == ['idx', 'step_type'] and 'step_payload' in cols, 'steps table layout')
        unknown = sorted(types - known)
        if unknown: print(f"{'antigravity':<12} {'note':<9} step types not read yet: {unknown}")
    except Exception as e:
        report('antigravity', False, f'conversation database unreadable: {e}')
f = os.path.expanduser('~/.local/share/opencode/opencode.db')
if os.path.isfile(f):
    try:
        c = sqlite3.connect('file:' + f + '?mode=ro', uri=True)
        tables = {r[0] for r in c.execute("select name from sqlite_master where type='table'")}
        ok_v2 = {'session_v2', 'session_message', 'session_part'} <= tables
        ok_v1 = {'session', 'message', 'part'} <= tables
        report('opencode', ok_v2 or ok_v1, 'opencode.db session/message/part tables')
    except Exception as e:
        report('opencode', False, f'opencode.db unreadable: {e}')
f = newest('~/.pi/agent/sessions/**/*.jsonl')
if f:
    types = set()
    for line in open(f, errors='replace'):
        try: types.add(json.loads(line).get('type'))
        except Exception: pass
    report('pi', 'session' in types and 'message' in types, 'JSONL rows session/message in newest transcript')
sys.exit(1 if bad else 0)
PY
exit $status
