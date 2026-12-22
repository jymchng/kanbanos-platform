#!/bin/bash
# End-to-end smoke test for KanbanOS (build -> run -> exercise API + MCP).
set -u
cd /home/z/my-project/kanbanos


export DATABASE_URL="postgres://kanbanos:kanbanos@127.0.0.1:5432/kanbanos?sslmode=disable"
export AUTH_SECRET="dev-secret-change-me"
export HTTP_ADDR=":8095"
export MCP_HTTP_ENABLED=true
export MCP_HTTP_ADDR=":8096"

pkill -f "bin/server" 2>/dev/null
sleep 0.5

echo "### building"
rm -rf bin
go build -o bin/ ./cmd/... || exit 1

./bin/server > /tmp/server_smoke.log 2>&1 &
SP=$!
sleep 2

ALICE=$(cat /tmp/alice.token)
ATLAS=$(cat /tmp/atlas.token)
BASE="http://127.0.0.1:8095/api/v1"
MCP="http://127.0.0.1:8096/mcp"

py() { python3 -c "$1"; }

echo "### 1. board snapshot"
curl -s "$BASE/boards/e0000000-0000-4000-8000-000000000001/snapshot" -H "Authorization: Bearer $ALICE" | py "
import sys,json
d=json.load(sys.stdin)['data']
print('columns:', [(c['column']['label'], len(c['cards'])) for c in d['columns']])
print('total:', d['total'])"

echo "### 2. create task"
RESP=$(curl -s -X POST "$BASE/tasks" -H "Authorization: Bearer $ALICE" -H "Content-Type: application/json" \
  -d '{"workspace_id":"b0000000-0000-4000-8000-000000000001","type_key":"task","title":"Smoke test task","priority":"high","attributes":{"acceptance_criteria":"works"}}')
echo "$RESP" | py "
import sys,json
d=json.load(sys.stdin)['data']
if 'error' in d: print('ERROR:', d['error']); sys.exit(1)
print('created task #'+str(d['number']), '| state:', d['state_key'], '| version:', d['version'])
open('/tmp/tid','w').write(d['id'])" || exit 1
TID=$(cat /tmp/tid)

echo "### 3. transition backlog -> ready -> implementation"
curl -s -X POST "$BASE/tasks/$TID/transitions" -H "Authorization: Bearer $ALICE" -H "Content-Type: application/json" \
  -d '{"transition_key":"ready_it"}' | py "import sys,json;print('state:', json.load(sys.stdin)['data']['state_key'])"
curl -s -X POST "$BASE/tasks/$TID/transitions" -H "Authorization: Bearer $ALICE" -H "Content-Type: application/json" \
  -d '{"transition_key":"start_impl"}' | py "import sys,json;print('state:', json.load(sys.stdin)['data']['state_key'])"

echo "### 4. guard blocks submit_review without pr_url"
curl -s -X POST "$BASE/tasks/$TID/transitions" -H "Authorization: Bearer $ALICE" -H "Content-Type: application/json" \
  -d '{"transition_key":"submit_review"}' | py "
import sys,json
e=json.load(sys.stdin)['data']['error']
print('error:', e['code'], '|', e['message'][:110])"

echo "### 5. set pr_url, guard passes"
VER=$(curl -s "$BASE/tasks/$TID" -H "Authorization: Bearer $ALICE" | py "import sys,json;print(json.load(sys.stdin)['data']['version'])")
curl -s -X PUT "$BASE/tasks/$TID" -H "Authorization: Bearer $ALICE" -H "Content-Type: application/json" \
  -d "{\"expected_version\":$VER,\"attributes\":{\"pr_url\":\"https://git.example/pr/1\",\"acceptance_criteria\":\"works\"}}" > /dev/null
curl -s -X POST "$BASE/tasks/$TID/transitions" -H "Authorization: Bearer $ALICE" -H "Content-Type: application/json" \
  -d '{"transition_key":"submit_review"}' | py "import sys,json;print('state:', json.load(sys.stdin)['data']['state_key'])"

echo "### 6. comment + optimistic concurrency conflict"
curl -s -X POST "$BASE/tasks/$TID/comments" -H "Authorization: Bearer $ALICE" -H "Content-Type: application/json" \
  -d '{"body":"Looking good"}' | py "import sys,json;print('comment by:', json.load(sys.stdin)['data']['author_id'][:8])"
curl -s -X PUT "$BASE/tasks/$TID" -H "Authorization: Bearer $ALICE" -H "Content-Type: application/json" \
  -d '{"expected_version":1,"title":"stale update"}' | py "
import sys,json
e=json.load(sys.stdin)['data']['error']
print('stale update error:', e['code'])"

echo "### 7. agent discover + claim + execution lifecycle"
# The demo seed no longer ships placeholder cards, so create the card this
# section drives and put it in the ready pool.
AGENT_TASK=$(curl -s -X POST "$BASE/tasks" -H "Authorization: Bearer $ALICE" -H "Content-Type: application/json" \
  -d '{"workspace_id":"b0000000-0000-4000-8000-000000000001","type_key":"task","title":"Smoke agent task","priority":"high","attributes":{"acceptance_criteria":"works"}}' \
  | py "import sys,json;print(json.load(sys.stdin)['data']['id'])")
curl -s -X POST "$BASE/tasks/$AGENT_TASK/transitions" -H "Authorization: Bearer $ALICE" -H "Content-Type: application/json" \
  -d '{"transition_key":"ready_it"}' > /dev/null
AGENT_VERSION=$(curl -s "$BASE/tasks/$AGENT_TASK" -H "Authorization: Bearer $ALICE" | py "import sys,json;print(json.load(sys.stdin)['data']['version'])")
curl -s "$BASE/agent/tasks?workspace_id=b0000000-0000-4000-8000-000000000001" -H "Authorization: Bearer $ATLAS" | py "
import sys,json
d=json.load(sys.stdin)['data']
print('atlas discoverable:', [(t['number'], t['title']) for t in d])"
CLAIM=$(curl -s -X POST "$BASE/agent/tasks/$AGENT_TASK/claim" -H "Authorization: Bearer $ATLAS" -H "Content-Type: application/json" -d "{\"expected_version\":$AGENT_VERSION}")
echo "$CLAIM" | py "
import sys,json
d=json.load(sys.stdin)['data']
if 'error' in d: print('ERROR:', d['error']); sys.exit(1)
print('claimed:', d['task']['state_key'], '| assignee:', d['task']['assignee_ids'])
print('execution:', d['execution']['status'])
open('/tmp/exec','w').write(d['execution']['id'])"
EXEC=$(cat /tmp/exec)
curl -s -X POST "$BASE/agent/executions/$EXEC/progress" -H "Authorization: Bearer $ATLAS" -H "Content-Type: application/json" \
  -d '{"log":"working on the smoke task"}' | py "import sys,json;print('progress logs:', len(json.load(sys.stdin)['data']['logs']))"
curl -s -X POST "$BASE/tasks/$AGENT_TASK/transitions" -H "Authorization: Bearer $ATLAS" -H "Content-Type: application/json" \
  -d '{"transition_key":"start_impl"}' | py "import sys,json;print('task moved to:', json.load(sys.stdin)['data']['state_key'])"
curl -s -X POST "$BASE/agent/executions/$EXEC/complete" -H "Authorization: Bearer $ATLAS" -H "Content-Type: application/json" \
  -d '{"output_refs":["diff://smoke"],"token_usage":{"input":1200,"output":800}}' | py "import sys,json;print('execution:', json.load(sys.stdin)['data']['status'])"

echo "### 8. delegation check"
curl -s -X POST "$BASE/agent/tasks/$AGENT_TASK/delegate" -H "Authorization: Bearer $ATLAS" -H "Content-Type: application/json" \
  -d '{"delegate_agent_id":"a2000000-0000-4000-8000-000000000002","note":"check feasibility"}' | py "
import sys,json
d=json.load(sys.stdin)['data']
if 'error' in d: print('delegation rejected:', d['error']['message'][:100])
else: print('delegated:', d['status'])"

echo "### 9. MCP over Streamable HTTP"
curl -s -X POST "$MCP" -H "Authorization: Bearer $ATLAS" -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"smoke","version":"1"}}}' \
  | py "import sys,json;print('initialize:', json.load(sys.stdin)['result']['serverInfo'])"
curl -s -X POST "$MCP" -H "Authorization: Bearer $ATLAS" -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' | py "
import sys,json
tools=[t['name'] for t in json.load(sys.stdin)['result']['tools']]
print('tools:', len(tools), '| sample:', tools[:6])"
curl -s -X POST "$MCP" -H "Authorization: Bearer $ATLAS" -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_my_identity","arguments":{}}}' \
  | py "import sys,json;print('get_my_identity:', json.load(sys.stdin)['result']['structuredContent'])"
curl -s -X POST "$MCP" -H "Authorization: Bearer $ATLAS" -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"search_everything","arguments":{"q":"Smoke"}}}' \
  | py "import sys,json;print('search hits:', [t['title'] for t in json.load(sys.stdin)['result']['structuredContent']['tasks']])"
curl -s -X POST "$MCP" -H "Authorization: Bearer $ATLAS" -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":5,"method":"prompts/get","params":{"name":"execute_task","arguments":{"task_id":"x"}}}' \
  | py "import sys,json;print('prompt execute_task msgs:', len(json.load(sys.stdin)['result']['messages']))"
curl -s -X POST "$MCP" -H "Authorization: Bearer $ATLAS" -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":6,"method":"resources/read","params":{"uri":"platform://identity/me"}}' \
  | py "import sys,json;print('resource identity/me ok:', 'identity' in json.load(sys.stdin)['result']['contents'][0]['text'])"
echo "### 10. MCP unauthenticated (expect 401)"
curl -s -o /dev/null -w "status: %{http_code}\n" -X POST "$MCP" -H "Content-Type: application/json" -d '{"jsonrpc":"2.0","id":1,"method":"initialize"}'

echo "### 11. MCP stdio transport"
printf '%s\n%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}' \
  '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' \
  | AUTH_SECRET="dev-secret-change-me" DATABASE_URL="$DATABASE_URL" ./bin/mcp-stdio -database "$DATABASE_URL" -auth-secret "dev-secret-change-me" -token "$ATLAS" 2>/dev/null | py "
import sys,json
lines=[json.loads(l) for l in sys.stdin if l.strip()]
print('stdio initialize ok:', lines[0]['result']['serverInfo']['name'])
print('stdio tools count:', len(lines[1]['result']['tools']))"

echo "### 12. audit trail + activity"
curl -s "$BASE/activity?resource_type=task&limit=3" -H "Authorization: Bearer $ALICE" | py "
import sys,json
d=json.load(sys.stdin)['data']
print('recent audit:', [(e['action'], e['resource_type']) for e in d])"

kill $SP 2>/dev/null
pkill -f "bin/server" 2>/dev/null
echo "### SMOKE TEST COMPLETE"
