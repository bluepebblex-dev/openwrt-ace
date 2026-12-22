/* 流量卡片纯函数单测（纯 node，无依赖）。
 * 从 overview.htm 抠出 aceFmtSize / aceBucketFmt / aceLevel 源码执行，
 * 保证测的就是生产代码。用法: node tests/traffic-chart.test.js
 */
'use strict';
const fs = require('fs');
const path = require('path');
const assert = require('assert');
const vm = require('vm');

const HTM = path.join(__dirname, '..', 'files', 'usr', 'lib', 'lua', 'luci', 'view', 'ace', 'overview.htm');
const src = fs.readFileSync(HTM, 'utf8');

function extractFunction(text, name) {
  const sig = 'function ' + name + '(';
  const start = text.indexOf(sig);
  assert.ok(start >= 0, 'overview.htm 里找不到 ' + name);
  let i = text.indexOf('{', start);
  assert.ok(i > start, name + ' 找不到函数体起始 {');
  let depth = 0, inStr = null, esc = false;
  for (; i < text.length; i++) {
    const c = text[i];
    if (inStr) {
      if (esc) { esc = false; continue; }
      if (c === '\\') { esc = true; continue; }
      if (c === inStr) inStr = null;
      continue;
    }
    if (c === '"' || c === "'" || c === '`') { inStr = c; continue; }
    if (c === '{') depth++;
    else if (c === '}') { depth--; if (depth === 0) return text.slice(start, i + 1); }
  }
  assert.fail(name + ' 函数体没闭合');
}

const code = ['aceFmtSize', 'aceBucketFmt', 'aceLevel'].map(n => extractFunction(src, n)).join('\n');
const ctx = {};
vm.createContext(ctx);
vm.runInContext(code, ctx);

assert.strictEqual(ctx.aceFmtSize(0), '0 B');
assert.strictEqual(ctx.aceFmtSize(1536), '1.5 KB');
assert.strictEqual(ctx.aceFmtSize(5 * 1048576), '5.0 MB');
assert.strictEqual(ctx.aceFmtSize(2 * 1073741824), '2.00 GB');
console.log('ok 1/3 顶部数字格式化');

assert.strictEqual(ctx.aceBucketFmt(0), '0 KB');
assert.strictEqual(ctx.aceBucketFmt(1536), '2 KB');
assert.strictEqual(ctx.aceBucketFmt(5 * 1048576), '5.0 MB');
console.log('ok 2/3 格子数字格式化');

assert.strictEqual(ctx.aceLevel(0, 100), 0);
assert.strictEqual(ctx.aceLevel(10, 100), 1);
assert.strictEqual(ctx.aceLevel(30, 100), 2);
assert.strictEqual(ctx.aceLevel(50, 100), 3);
assert.strictEqual(ctx.aceLevel(70, 100), 4);
assert.strictEqual(ctx.aceLevel(100, 100), 5);
assert.strictEqual(ctx.aceLevel(5, 0), 0);
console.log('ok 3/3 色阶分级');

console.log('ALL PASS');
