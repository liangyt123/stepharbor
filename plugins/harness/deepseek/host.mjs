// One-shot host for operator-reviewed, repeatable read-only tool profiles.
import { Context } from '@deepseek-ai/cordis';
import PersistedSessionDataService from '@deepseek-ai/dsh-session-data-persisted';
import SessionProjectionRegistry from '@deepseek-ai/dsh-session-projection';
import SystemPrompt from '@deepseek-ai/dsh-system-prompt';
import ToolRuntime from '@deepseek-ai/dsh-tools';
import * as NativeToolRegistry from '@deepseek-ai/dsh-tool-registry-native';
import { readFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { guardedTools } from './guarded.mjs';

const require = createRequire(import.meta.url);
const manifest = JSON.parse(await readFile(new URL('./package.json', import.meta.url), 'utf8'));
const object = x => x !== null && typeof x === 'object' && !Array.isArray(x);
const validName = name => typeof name === 'string' && /^[a-zA-Z0-9_-]{1,64}$/.test(name) && !['answer', 'run_code'].includes(name);
// stdout is reserved for the correlated protocol response.
console.log = console.info = (...args) => console.error(...args);
if (process.argv.length !== 2) throw new Error('unexpected host arguments');
const chunks = [];
let size = 0;
for await (const chunk of process.stdin) {
  size += chunk.length;
  if (size > 65536) throw new Error('request exceeds limit');
  chunks.push(chunk);
}
const request = JSON.parse(Buffer.concat(chunks).toString('utf8'));
if (!object(request) || typeof request.id !== 'string' || !request.id || request.id.length > 200
    || !['describe', 'invoke'].includes(request.operation) || !object(request.profile)
    || (request.operation === 'describe' && Object.keys(request).sort().join(',') !== 'id,operation,profile')
    || (request.operation === 'invoke' && (Object.keys(request).sort().join(',') !== 'args,id,name,operation,profile'
      || !validName(request.name) || !object(request.args)))) {
  throw new Error('invalid request');
}
const { plugins, tools } = request.profile;
if (Object.keys(request.profile).sort().join(',') !== 'plugins,tools'
    || !Array.isArray(plugins) || !plugins.length || plugins.length > 8
    || !Array.isArray(tools) || !tools.length || tools.length > 32 || !tools.every(validName)
    || new Set(tools).size !== tools.length || (request.operation === 'invoke' && !tools.includes(request.name))) {
  throw new Error('invalid profile');
}
const packages = new Set();
for (const entry of plugins) {
  if (!object(entry) || Object.keys(entry).sort().join(',') !== 'config,package'
      || typeof entry.package !== 'string' || !/^@deepseek-ai\/dsh-[a-z0-9-]+$/.test(entry.package)
      || packages.has(entry.package) || !object(entry.config)) throw new Error('invalid plugin reference');
  const version = manifest.dependencies?.[entry.package];
  if (typeof version !== 'string' || !/^\d+\.\d+\.\d+(?:-[a-zA-Z0-9.-]+)?$/.test(version)
      || require(`${entry.package}/package.json`).version !== version) throw new Error('plugin must be explicitly installed at its exact pinned version');
  packages.add(entry.package);
}
const ctx = new Context();
let response;
try {
  await ctx.plugin(PersistedSessionDataService);
  await ctx.plugin(SessionProjectionRegistry);
  await ctx.plugin(SystemPrompt);
  await ctx.plugin(ToolRuntime);
  await ctx.plugin(NativeToolRegistry);
  // Only the operator-provided snapshot selects packages and configuration.
  for (const entry of plugins) {
    const plugin = await import(entry.package);
    await ctx.plugin(plugin.default ?? plugin, entry.config);
  }
  const adapter = guardedTools(ctx, tools);
  const schemas = adapter.discover();
  if (schemas.length !== tools.length || new Set(schemas.map(s => s.name)).size !== tools.length) throw new Error('configured tool unavailable');
  response = request.operation === 'describe'
    ? { id: request.id, schemas }
    : { id: request.id, name: request.name, text: await adapter.invoke(request.id, request.name, request.args, AbortSignal.timeout(10_000)) };
} finally {
  await ctx.fiber.dispose();
}
process.stdout.write(JSON.stringify(response) + '\n');
