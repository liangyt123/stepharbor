// One-shot native tool host. Only the configured read-only payload query is exposed.
import { Context } from '@deepseek-ai/cordis';
import PersistedSessionDataService from '@deepseek-ai/dsh-session-data-persisted';
import SessionProjectionRegistry from '@deepseek-ai/dsh-session-projection';
import SystemPrompt from '@deepseek-ai/dsh-system-prompt';
import ToolRuntime from '@deepseek-ai/dsh-tools';
import * as NativeToolRegistry from '@deepseek-ai/dsh-tool-registry-native';
import * as WorkspaceDependencies from '@deepseek-ai/dsh-tool-workspace-dependencies';
import { isAbsolute } from 'node:path';
import { guardedTools } from './guarded.mjs';

const name = 'load_workspace_dependencies';
const source = process.argv[2];
if (process.argv.length !== 3 || !source || !isAbsolute(source)) throw new Error('configured absolute payload required');
// stdout is reserved for the correlated protocol response.
console.log = console.info = (...args) => console.error(...args);
const chunks = [];
let size = 0;
for await (const chunk of process.stdin) {
  size += chunk.length;
  if (size > 4096) throw new Error('request exceeds limit');
  chunks.push(chunk);
}
const request = JSON.parse(Buffer.concat(chunks).toString('utf8'));
if (!request || typeof request.id !== 'string' || !request.id || request.id.length > 200
    || !['describe', 'invoke'].includes(request.operation)
    || Object.keys(request).sort().join(',') !== 'id,operation') {
  throw new Error('invalid request');
}
const ctx = new Context();
let response;
try {
  await ctx.plugin(PersistedSessionDataService);
  await ctx.plugin(SessionProjectionRegistry);
  await ctx.plugin(SystemPrompt);
  await ctx.plugin(ToolRuntime);
  await ctx.plugin(NativeToolRegistry);
  // No root: upstream validates in place, never copies or installs the payload.
  await ctx.plugin(WorkspaceDependencies, { source });
  const adapter = guardedTools(ctx, [name]);
  const schemas = adapter.discover();
  if (schemas.length !== 1 || schemas[0].name !== name) throw new Error('expected workspace tool unavailable');
  response = request.operation === 'describe'
    ? { id: request.id, name, schema: schemas[0] }
    : { id: request.id, name, text: await adapter.invoke(request.id, name, {}, AbortSignal.timeout(10_000)) };
} finally {
  await ctx.fiber.dispose();
}
process.stdout.write(JSON.stringify(response) + '\n');
