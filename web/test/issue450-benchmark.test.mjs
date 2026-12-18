import assert from 'node:assert/strict';
import { test } from 'node:test';
import { benchmarkSummary } from '../src/screens/chat-benchmark.js';

test('#450 unverified and gaps count in the denominator, matching gaps are not delivery', () => {
  const result = {expected:['met','gap','gap'],actual:['met','gap','unverified'],matched:2,met:1,model:'fixture',rulesHash:'0123456789abcdef'};
  const summary = benchmarkSummary(result);
  assert.match(summary,/2\/3 \(67%\)/);
  assert.match(summary,/1\/3 \(33%\)/);
  assert.equal(benchmarkSummary({...result,actual:[]}), '');
  assert.equal(benchmarkSummary({...result,expected:['met']}), '');
});
