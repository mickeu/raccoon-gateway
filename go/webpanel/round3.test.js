'use strict';
const fs = require('fs'), vm = require('vm'), assert = require('assert');
const src = fs.readFileSync(__dirname + '/app.js', 'utf8');
const fixtures = JSON.parse(fs.readFileSync(process.argv[2], 'utf8'));
const els = {};
const el = s => els[s] ||= {textContent:'',innerHTML:'',outerHTML:'',closest(){return {appendChild(){}}}};
const ctx = {document:{querySelector:el, createElement(){return {}}}, drawTrend(){}};
vm.createContext(ctx);
vm.runInContext(src.slice(0, src.indexOf('function toast(')) + src.slice(src.indexOf('function renderStats('), src.indexOf('/* ══════════ 账号')), ctx);
function render(rows) {
  ctx.rows = rows;
  vm.runInContext('renderRecent(rows);renderTrend(rows)', ctx);
  return [el('#recentTable tbody').innerHTML, el('#trendSub').textContent];
}
for (const [name, fixture] of Object.entries(fixtures)) {
  assert.equal(fixture.days.length, 3);
  assert(fixture.days.slice(0,-1).every(d => d.cost_points === null && d.credit_known === false));
  const today = fixture.days.at(-1), [table, trend] = render([today]);
  if (name === 'unknown' || name === 'old-date') {
    assert.equal(today.credit_known, false);
    assert.match(table, />未知<\/td>/);
    assert.equal(trend, '1 天 · 积分未知');
  } else {
    assert.equal(today.credit_known, true);
    const n = name === 'zero' ? 0 : 17;
    assert.match(table, new RegExp('>' + (n ? '-' + n : '0') + '<\\/td>'));
    assert.equal(trend, `1 天 · 共 ${n} 积分`);
    const [, partial] = render(fixture.days);
    assert.equal(partial, `3 天 · 已知小计 ${n} 积分（2 天未知，非完整总计）`);
  }
  console.log('PASS actual daily → production recent/trend: ' + name);
}
const today = fixtures.positive.days.at(-1);
for (const changed of [
  {...today,cost_points:null},
  {...today,credit_known:false},
  {...today,credit_fields:{expense:{known:true,date:'2000-01-01',value:17}}},
]) {
  const [table, trend] = render([changed]);
  assert.match(table, />未知<\/td>/); assert.equal(trend, '1 天 · 积分未知');
}
// Same independent expense remains known on the cards and daily table even if
// balance/income failed; successful zero is not discarded by truthiness.
ctx.ov = {today:{day:today.day},flow:{known:false,date:today.day,fields:today.credit_fields}};
vm.runInContext('renderStats(ov)',ctx);
assert.match(el('#stats').innerHTML, /17/);
const [, empty] = render([]); assert.equal(empty, '0 天 · 积分未知');
console.log('PASS null/false/date boundary, independent fields, partial total, empty data');
