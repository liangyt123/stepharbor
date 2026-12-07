// Exercise the real published SDK and CLI. Only the provider's Messages
// response is a deterministic local fixture; no credentials or real inference.
import assert from 'node:assert/strict';
import { once } from 'node:events';
import { createServer } from 'node:http';
import { mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { DeepSeekHarness } from '@deepseek-ai/dsh-sdk-client';

const root = await mkdtemp(join(tmpdir(), 'stepharbor-agent-'));
const home = join(root, 'home');
const cwd = join(root, 'workspace');
await mkdir(home, { mode: 0o700 });
await mkdir(cwd, { mode: 0o700 });
const patch = join(root, 'no-tools.yml');
// The minimal upstream profile is normally full-access. Disable its local
// tool surfaces for this protocol test. The test is not a production sandbox.
await writeFile(patch, [
  '- {id: persistent-bash, disabled: true}',
  '- {id: persistent-pwsh, disabled: true}',
  '- {id: tool-fs, disabled: true}',
].join('\n') + '\n');
const calls = [];
const responses = ['fixture-first-answer', 'fixture-restored-answer'];
const server = createServer(async (req, res) => {
  try {
    assert.equal(req.method, 'POST');
    assert.equal(req.url, '/anthropic/v1/messages');
    assert.equal(req.headers['x-api-key'], 'local-fixture-only');
    let raw = '';
    for await (const chunk of req) {
      raw += chunk;
      assert(raw.length < 1024 * 1024);
    }
    const body = JSON.parse(raw);
    assert.equal(body.model, 'deepseek-flash');
    assert.equal(body.stream, true);
    assert(Array.isArray(body.messages));
    const n = calls.push(body);
    assert(n <= responses.length, 'unexpected extra inference');
    const events = [
      {type:'message_start', message:{id:'msg_'+n, model:body.model, usage:{input_tokens:12, output_tokens:1}}},
      {type:'content_block_start', index:0, content_block:{type:'text', text:''}},
      {type:'content_block_delta', index:0, delta:{type:'text_delta', text:responses[n-1]}},
      {type:'content_block_stop', index:0},
      {type:'message_delta', delta:{stop_reason:'end_turn'}, usage:{output_tokens:5}},
      {type:'message_stop'},
    ];
    res.writeHead(200, {'Content-Type':'text/event-stream'});
    res.end(events.map(e => 'event: '+e.type+'\ndata: '+JSON.stringify(e)+'\n\n').join(''));
  } catch (err) {
    console.error('fixture rejected request:', err.message);
    res.writeHead(400);
    res.end('unexpected fixture request');
  }
});
server.listen(0, '127.0.0.1');
await once(server, 'listening');
const sessionId = 'stepharbor-agent-fixture';
const create = () => new DeepSeekHarness({
  profile:'sdk-minimal', dshHome:home, processCwd:cwd, cwd,
  provider:'deepseek-official', model:'deepseek-flash', reasoningEffort:'off',
  maxTokens:256, patches:[patch],
  initializeTimeoutMs:30000, requestTimeoutMs:30000,
  env:{
    PATH:process.env.PATH,
    HOME:home, DSH_HOME:home, TZ:'UTC',
    DEEPSEEK_API_KEY:'local-fixture-only',
    DEEPSEEK_BASE_URL:'http://127.0.0.1:'+server.address().port+'/anthropic',
  },
});
const check = (result, expected) => {
  assert.equal(result.sessionId, sessionId);
  assert.equal(result.finishReason, 'completed');
  assert.equal(result.finalResponse, expected);
  assert(result.events.some(e => e.type === 'turn/end' && e.data.reason.kind === 'completed'));
};
try {
  {
    await using harness = create();
    check(await harness.run('First fixture question', {sessionId}), responses[0]);
  }
  assert.equal(calls.length, 1);
  {
    await using harness = create();
    const session = await harness.resumeSession(sessionId);
    assert.equal(calls.length, 1, 'resume must not replay input');
    check(await session.run('Second fixture question'), responses[1]);
  }
  assert.equal(calls.length, 2);
  const history = JSON.stringify(calls[1].messages);
  assert(history.includes('First fixture question'), 'lost first user message');
  assert(history.includes(responses[0]), 'lost first assistant message');
  assert(history.includes('Second fixture question'));
  {
    await using harness = create();
    await assert.rejects(harness.resumeSession('missing-stepharbor-session'));
  }
  assert.equal(calls.length, 2, 'missing session must not create or invoke a model');
  console.log('DEEPSEEK_AGENT_SDK passed: real agent, persisted session, resume without replay, missing session rejected');
} finally {
  server.closeAllConnections();
  await new Promise(resolve => server.close(resolve));
  await rm(root, {recursive:true, force:true});
}
