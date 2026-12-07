// Real upstream Cordis and MCP client, no model or fake tool runtime.
// Requires the existing disposable StepHarbor installer/service smoke fixture.
import assert from 'node:assert/strict';
import { Context } from '@deepseek-ai/cordis';
import PersistedSessionDataService from '@deepseek-ai/dsh-session-data-persisted';
import SessionProjectionRegistry from '@deepseek-ai/dsh-session-projection';
import SystemPrompt from '@deepseek-ai/dsh-system-prompt';
import ToolRuntime from '@deepseek-ai/dsh-tools';
import * as NativeToolRegistry from '@deepseek-ai/dsh-tool-registry-native';
import * as McpClient from '@deepseek-ai/dsh-mcp-client';
import { guardedTools } from './guarded.mjs';

const binary = process.env.STEPHARBOR_E2E_MCP;
const url = process.env.STEPHARBOR_URL;
assert(binary && url === 'http://127.0.0.1:18787', 'requires disposable ai-smoke fixture');
const ctx = new Context();
const signal = AbortSignal.timeout(45_000);
const name = 'mcp__stepharbor__list_workflows';
try {
  await ctx.plugin(PersistedSessionDataService);
  await ctx.plugin(SessionProjectionRegistry);
  await ctx.plugin(SystemPrompt);
  await ctx.plugin(ToolRuntime);
  await ctx.plugin(NativeToolRegistry);
  await ctx.plugin(McpClient, {
    serverName: 'stepharbor',
    transport: 'stdio',
    command: binary,
    args: [],
    env: { STEPHARBOR_URL: url },
    startupTimeoutMs: 15_000,
    toolCallTimeoutMs: 10_000,
    failOnStartupError: true,
    reconnect: { enabled: false },
  });
  const adapter = guardedTools(ctx, [name]);
  const schemas = adapter.discover();
  assert.equal(schemas.length, 1);
  assert.equal(schemas[0].name, name);
  assert.equal(schemas[0].parameters.type, 'object');
  // Only read-only discovery is exposed. The real MCP bridge supplies the data.
  const result = await adapter.invoke('discovery', name, {}, signal);
  const reply = JSON.parse(result);
  assert.deepEqual(reply.data.map(capability => capability.name).sort(), ['double', 'sum']);
  await assert.rejects(adapter.invoke('not-allowed', 'mcp__stepharbor__submit_run', {}, signal), /not allowed/);
  await assert.rejects(adapter.invoke('aborted', name, {}, AbortSignal.abort()), /abort/i);
  // The upstream monotonic guard must be reached, not bypassed via a raw callback.
  const dispose = ctx.tools.guard(exec => exec.name === name ? { reason: 'compatibility test denial' } : undefined);
  try {
    await assert.rejects(adapter.invoke('guard-denied', name, {}, signal), /rejected or failed/);
  } finally {
    dispose();
  }
  assert.deepEqual(JSON.parse(await adapter.invoke('after-guard', name, {}, signal)), reply);
  console.log('DEEPSEEK_MCP_SMOKE passed: discovery, execution, allowlist, cancellation, upstream guard');
} finally {
  await ctx.fiber.dispose();
}
