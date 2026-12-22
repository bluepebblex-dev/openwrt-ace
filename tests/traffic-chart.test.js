/* 流量卡片历史档的单测（纯 node，无依赖）。
 * 从 overview.htm 里抠出 aceBucketStats / aceFlowSeries 的源码执行，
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

const code = extractFunction(src, 'aceBucketStats') + '\n' + extractFunction(src, 'aceFlowSeries');

function context(range, hist, sparkUp, sparkDown) {
  const ctx = {
    ACE_FLOW_RANGE: range,
    aceHist: hist,
    aceSparkUp: sparkUp || [],
    aceSparkDown: sparkDown || []
  };
  vm.createContext(ctx);
  vm.runInContext(code, ctx);
  return ctx;
}

// 1) 空桶：max 至少 1，总量 0（曲线不会除零）
{
  const s = context('day', { range: 'day', buckets: [] }).aceBucketStats([]);
  assert.strictEqual(s.max, 1); assert.strictEqual(s.up, 0); assert.strictEqual(s.down, 0);
  console.log('ok 1/4 空桶安全');
}

// 2) 正常桶：最大值与区间总量
{
  const buckets = [
    { ts: 1, up: 10, down: 100 },
    { ts: 2, up: 30, down: 20 },
    { ts: 3, up: 5, down: 90 }
  ];
  const s = context('day', { range: 'day', buckets }).aceBucketStats(buckets);
  assert.strictEqual(s.max, 100); assert.strictEqual(s.up, 45); assert.strictEqual(s.down, 210);
  console.log('ok 2/4 最大值与总量');
}

// 3) 实时档返回内存 spark，不读历史
{
  const ctx = context('live', { range: 'day', buckets: [{ ts: 1, up: 999, down: 999 }] }, [7, 8], [1, 2]);
  const series = ctx.aceFlowSeries();
  assert.strictEqual(series.hist, false);
  assert.strictEqual(series.up.join(','), '7,8');
  assert.strictEqual(series.down.join(','), '1,2');
  console.log('ok 3/4 实时档取 spark');
}

// 4) 历史档取 buckets，且迟到/错档回包不会被采纳
{
  const buckets = [{ ts: 1, up: 4, down: 5 }, { ts: 2, up: 6, down: 7 }];
  const good = context('week', { range: 'week', buckets }, [100], [200]).aceFlowSeries();
  assert.strictEqual(good.hist, true);
  assert.strictEqual(good.up.join(','), '4,6');
  assert.strictEqual(good.down.join(','), '5,7');

  const stale = context('week', { range: 'day', buckets }, [100], [200]).aceFlowSeries();
  assert.strictEqual(stale.hist, false, '档位不匹配时不能画历史数据');
  console.log('ok 4/4 历史档取桶且拒错档');
}

console.log('ALL PASS');
