// Narrow standalone tool adapter for an already mounted DeepSeek Native root.
// Never call a definition's raw execute callback: use the upstream pipeline.
import { projectToolSchema } from '@deepseek-ai/dsh-tools';

const LIMIT = 8192;

export function guardedTools(ctx, names) {
  const allowed = new Set(names);
  if (!allowed.size || [...allowed].some(n => !/^[a-zA-Z0-9_-]{1,64}$/.test(n) || n === 'run_code')) {
    throw new Error('invalid standalone tool allowlist');
  }
  function discover() {
    return ctx.tools.getAll().filter(tool => allowed.has(tool.name))
      .map(tool => projectToolSchema(tool, true));
  }
  async function invoke(id, name, args, signal) {
    if (!allowed.has(name) || !ctx.tools.get(name)) throw new Error('tool not allowed or unavailable');
    if (typeof id !== 'string' || !id || id.length > 200 || !signal) throw new Error('invalid call identity or signal');
    if (!args || typeof args !== 'object' || Array.isArray(args)) throw new Error('arguments must be an object');
    const raw = JSON.stringify(args);
    if (Buffer.byteLength(raw) > LIMIT) throw new Error('arguments exceed limit');
    signal.throwIfAborted();
    const batch = await ctx.tools.execute({
      calls: [{ type: 'tool-call', id, name, arguments: raw }],
      signal,
      maxParallelToolCalls: 1,
    });
    if (batch.results.length !== 1 || batch.results[0].callId !== id) throw new Error('unexpected tool result identity');
    const result = batch.results[0].result;
    if (result.isError !== false) throw new Error('DeepSeek tool execution rejected or failed');
    // Consume only the final model-facing projection, not the canonical
    // value, which may intentionally retain content removed by policy.
    if (!Array.isArray(result.content) || result.content.some(block => block.type !== 'text')) {
      throw new Error('only text tool results are supported');
    }
    const text = result.content.map(block => block.text).join('\n');
    if (Buffer.byteLength(text) > LIMIT) throw new Error('tool result exceeds limit');
    return text;
  }
  return { discover, invoke };
}
