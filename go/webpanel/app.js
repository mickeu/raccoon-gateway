'use strict';

/* ══════════ 基础 ══════════ */
const $ = (s, r = document) => r.querySelector(s);
const $$ = (s, r = document) => [...r.querySelectorAll(s)];
const fmt = n => (n === null || n === undefined || n === '') ? '—'
  : Number(n).toLocaleString('zh-CN');
const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const pad = n => String(n).padStart(2, '0');
const md = s => (s || '').slice(5).replace('-', '/');
const hm = ts => { if (!ts) return ''; const d = new Date(ts); return isNaN(d) ? '' : `${pad(d.getMonth() + 1)}/${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`; };

function toast(msg, ms = 1800) {
  const t = $('#toast');
  t.textContent = msg;
  t.classList.add('show');
  clearTimeout(t._h);
  t._h = setTimeout(() => t.classList.remove('show'), ms);
}

async function api(name, opt = {}) {
  const url = '/panel/api/v2/' + name;
  let r;
  try {
    r = await fetch(url, { credentials: 'same-origin', ...opt });
  } catch (e) {
    throw new Error('网络不可达');
  }
  if (r.status === 401 || r.status === 403) { throw new Error('未授权（检查 api_key）'); }
  if (r.status === 302) { throw new Error('未授权（检查 api_key）'); }
  if (!r.ok) throw new Error('HTTP ' + r.status);
  const cg = document.getElementById('chipGateway');
  if (cg && cg.textContent !== '在线') {
    cg.className = 'chip ok';
    cg.textContent = '在线';
    if (typeof renderDrawerFoot === 'function') renderDrawerFoot();
  }
  const d = await r.json();
  if (d && d.error) throw new Error(typeof d.error === "string" ? d.error : "请求失败");
  return d;
}

/* ══════════ 路由 ══════════ */
const VIEWS = ['overview', 'accounts', 'usage', 'models', 'bills', 'logs'];
const loaded = {};

function go(view, force) {
  if (!VIEWS.includes(view)) view = 'overview';
  $$('.ditem').forEach(t => t.classList.toggle('active', t.dataset.view === view));
  const ttl = document.querySelector('.ditem[data-view="' + view + '"] .dt');
  if (ttl) $('#pageTitle').textContent = ttl.textContent;
  $$('.view').forEach(v => v.classList.toggle('active', v.id === 'view-' + view));
  if (location.hash.slice(1) !== view) history.replaceState(null, '', '#' + view);
  if (!loaded[view] || force) {
    loaded[view] = true;
    ({ overview: loadOverview, accounts: loadAccounts, usage: loadUsage, models: loadModels, bills: initBills, logs: loadLogs })[view]();
  }
  window.scrollTo({ top: 0 });
  if (typeof renderDrawerFoot === 'function') renderDrawerFoot();
}

/* ══════════ 概览 ══════════ */
let OV = null;

async function loadOverview() {
  try {
    const [ov, daily] = await Promise.all([api('overview'), api('usage/daily?days=14')]);
    OV = ov;
    renderStats(ov);
    renderTrend(daily.days || []);
    renderRecent((daily.days || []).slice(-7).reverse());
    renderDrawerFoot();
    $('#chipGateway').className = 'chip ok';
    $('#chipGateway').textContent = '在线';
    const ck = ov.checkin || {};
    const miss = (ck.missing || []).length;
    const need = ck.manual || 0;
    $('#chipSigned').className = 'chip ' + (ck.done ? 'ok' : 'bad');
    $('#chipSigned').textContent = ck.done
      ? (ck.signed >= (ck.total || 0) ? '今日已领取 ' + ck.signed + '/' + ck.total
        : ck.settled ? '今日无待领额度' : '今日已处理 ' + ck.signed + '/' + ck.total)
      : need ? '待手动领取 ' + need + (ck.total ? ' /' + ck.total : '')
      : (miss ? '未领取 ' + miss : '未领取');
    return true;
  } catch (e) {
    if (e.message !== 'unauth') {
      $('#chipGateway').className = 'chip bad';
      $('#chipGateway').textContent = '离线';
      toast('加载失败：' + e.message);
    }
    return false;
  }
}

function renderStats(ov) {
  const t = ov.today || {};
  const tk = (t.prompt_tokens || 0) + (t.completion_tokens || 0);
  const f = ov.flow || {};
  const valid = f.known !== false && (!f.date || f.date === t.day);
  const field = (name, old) => f.fields ? (f.fields[name]?.known && f.fields[name]?.date === t.day ? f.fields[name].value : null) : (valid ? old : null);
  const balance = field('balance', ov.total_points), spent = field('expense', f.spent), earned = field('income', f.earned);
  const net = spent != null && earned != null ? earned - spent : null;
  const cells = [
    ['总积分', fmt(balance), ''],
    ['今日消耗', fmt(spent), '积分'],
    ['今日获得', fmt(earned), '积分'],
    ['净变化', net === null ? '—' : (net >= 0 ? '+' : '') + fmt(net), net === null ? '' : net >= 0 ? '↑' : '↓'],
    ['今日请求', fmt(t.calls), ''],
    ['今日 Tokens', fmt(tk), ''],
  ];
  $('#stats').innerHTML = cells.map(([k, v, u]) =>
    `<div class="stat"><div class="k">${k}</div><div class="v">${v}<span class="u">${u}</span></div></div>`).join('') + ((f.stale || (f.errors || []).length || !valid) ? `<div class="empty err">积分数据${valid ? '保留上次成功值' : '未知或非今日'} · ${esc(f.updated || '')} ${esc((f.errors || []).join('；'))}${f.legacy ? ' · 含历史聚合快照，无法推导逐账号余额' : ''}</div>` : '');
}

function dailyCost(d) {
  const f = d.credit_fields?.expense;
  if (d.credit_known === false || (f && (!f.known || f.date !== d.day))) return null;
  return typeof d.cost_points === 'number' && Number.isFinite(d.cost_points) ? d.cost_points : null;
}

function renderTrend(days) {
  const costs = days.map(dailyCost).filter(v => v !== null);
  const total = costs.reduce((a, v) => a + v, 0);
  const summary = costs.length === 0 ? '积分未知'
    : costs.length === days.length ? `共 ${fmt(total)} 积分`
    : `已知小计 ${fmt(total)} 积分（${days.length - costs.length} 天未知，非完整总计）`;
  $('#trendSub').textContent = `${days.length} 天 · ${summary}`;
  if (!days.some(d => (d.prompt_tokens || 0) + (d.completion_tokens || 0) > 0)) {
    const card = $('#trendCanvas');
    if (card) card.outerHTML = '<div id="trend" class="empty">暂无用量记录（网关开始统计后才有数据）</div>';
    return;
  }
  let cv = $('#trendCanvas');
  if (!cv) {
    cv = document.createElement('canvas');
    cv.id = 'trendCanvas'; cv.height = 150;
    $('#trendSub').closest('.card').appendChild(cv);
  }
  const series = days.map(d => ({
    ts: Date.parse(d.day + 'T00:00:00'),
    prompt: d.prompt_tokens || 0,
    completion: d.completion_tokens || 0,
    calls: d.calls || 0,
    failed: 0,
  }));
  drawTrend(cv, series);
}

function renderRecent(rows) {
  const tb = $('#recentTable tbody');
  if (!rows.length) { tb.innerHTML = '<tr><td colspan="4" class="empty">无数据</td></tr>'; return; }
  tb.innerHTML = rows.map(d => {
    const tk = (d.prompt_tokens || 0) + (d.completion_tokens || 0);
    const cost = dailyCost(d);
    return `<tr><td>${md(d.day)}</td><td class="num">${fmt(d.calls)}</td>
      <td class="num ${cost > 0 ? 'neg' : ''}">${cost === null ? '未知' : cost > 0 ? '-' + fmt(cost) : fmt(cost)}</td>
      <td class="num">${fmt(tk)}</td></tr>`;
  }).join('');
}

/* ══════════ 账号 ══════════ */
let ACCTS = [];
let ACCTS_DATA = null;

async function loadAccounts() {
  const box = $('#acctList');
  box.className = 'empty';
  box.textContent = '加载中…';
  try {
    const d = await api('accounts?days=1');
    ACCTS = d.accounts || [];
    ACCTS_DATA = d;
    renderDrawerFoot();
    const sel = $('#billAcct');
    sel.innerHTML = '<option value="">选择账号</option>' +
      ACCTS.map(a => `<option value="${esc(a.id)}">${esc(a.phone)}</option>`).join('');
    renderAccounts();
    return true;
  } catch (e) {
    if (e.message !== 'unauth') {
      box.className = 'empty err';
      box.textContent = '加载失败：' + e.message;
    }
    return false;
  }
}

function renderAccounts() {
  const box = $('#acctList');
  const kw = ($('#acctSearch').value || '').trim().replace(/\s/g, '');
  const sort = $('#acctSort').value;
  let list = ACCTS.filter(a => !kw || String(a.phone).includes(kw) || String(a.i) === kw);
  const cmp = {
    idx: (a, b) => a.i - b.i,
    points_desc: (a, b) => (b.points ?? -1) - (a.points ?? -1),
    points_asc: (a, b) => (a.points ?? 1e18) - (b.points ?? 1e18),
    usage_desc: (a, b) => (b.points_delta || 0) - (a.points_delta || 0),
    calls_desc: (a, b) => (b.calls || 0) - (a.calls || 0),
  }[sort];
  list = list.sort(cmp);
  if (!list.length) {
    box.className = 'empty';
    box.textContent = ACCTS.length ? '没有匹配的账号' : '网关未加载账号';
    return;
  }
  const T0 = (ACCTS_DATA && ACCTS_DATA.totals) || {};
  const T = { pts: T0.points ?? null, spent: T0.spent ?? null, earned: T0.earned ?? null, calls: T0.calls || 0 };
  const net = T.earned != null && T.spent != null ? T.earned - T.spent : null;
  const sum = `
    <div class="summary">
      <div class="s-item"><div class="k">全站剩余</div><div class="v">${fmt(T.pts)}</div></div>
      <div class="s-item"><div class="k">实时消耗合计</div><div class="v hot">-${fmt(T.spent)}</div></div>
      <div class="s-item"><div class="k">收获合计</div><div class="v good">+${fmt(T.earned)}</div></div>
      <div class="s-item"><div class="k">净变化</div><div class="v ${net >= 0 ? 'good' : 'hot'}">${net != null && net >= 0 ? '+' : ''}${fmt(net)}</div></div>
      <div class="s-item wide"><div class="k">今日请求合计 · ${ACCTS.length} 个账号轮询${T0.unattributed_calls ? '（另有 ' + fmt(T0.unattributed_calls) + ' 次旧记录或已移除账号用量，未分配到当前账号）' : ''}</div><div class="v">${fmt(T.calls + (T0.unattributed_calls || 0))} 次</div></div>
    </div>`;
  box.className = '';
  const cr = (ACCTS_DATA && ACCTS_DATA.credit) || {};
  const creditNotice = cr.stale || cr.known === false || (cr.errors || []).length ? `<div class="empty err">积分数据未完整刷新，显示上次成功值或未知 · ${esc(cr.updated || '')} ${esc((cr.errors || []).join('；'))}</div>` : '';
  box.innerHTML = creditNotice + sum + list.map(a => `
    <div class="acct">
      <div class="acct-top">
        <span class="dot ${a.tokenized ? 'ok' : 'bad'}"></span>
        <span class="acct-phone">${esc(a.phone)}</span>
        <span class="acct-idx">#${a.i}</span>
        <span style="flex:1"></span>
        <span class="chip ${a.points !== null ? 'ok' : 'mute'}">${a.points !== null ? fmt(a.points) + ' 分' : '余额未知'}</span>
      </div>
      <div class="acct-metrics">
        <div class="metric"><div class="k">剩余积分</div><div class="v">${fmt(a.points)}</div></div>
        <div class="metric"><div class="k">今日签到</div><div class="v ${a.earned_today > 0 ? 'good' : 'dim'}">${a.earned_today == null ? '未知' : a.earned_today > 0 ? '+' + fmt(a.earned_today) : (a.needs_manual ? '待手动领取' : (a.signed ? '已领取' : '未领取'))}</div></div>
        <div class="metric"><div class="k">今日请求</div><div class="v">${fmt(a.calls)}</div></div>
      </div>
      <div class="wins">
        <div class="win"><div class="k">今日消耗</div><div class="v ${a.spent_today ? 'hot' : 'dim'}">${a.spent_today == null ? '未知' : a.spent_today ? '-' + fmt(a.spent_today) : '0'}</div></div>
        <div class="win"><div class="k">3 天请求</div><div class="v ${a.calls_3d ? '' : 'dim'}">${fmt(a.calls_3d || 0)}</div></div>
        <div class="win"><div class="k">7 天请求</div><div class="v ${a.calls_7d ? '' : 'dim'}">${fmt(a.calls_7d || 0)}</div></div>
        <div class="win"><div class="k">30 天请求</div><div class="v ${a.calls_30d ? '' : 'dim'}">${fmt(a.calls_30d || 0)}</div></div>
      </div>
      <div class="acct-actions">
        <button class="btn mini" data-act="bills" data-id="${esc(a.id)}">流水</button>
        <button class="btn mini" data-act="probe" data-id="${esc(a.id)}">测活</button>
        <button class="btn mini" data-act="checkin" data-id="${esc(a.id)}">签到</button>
      </div>
    </div>`).join('');
}

async function acctAction(act, id, btn) {
  const a = ACCTS.find(x => x.id === id) || {};
  if (!id) { toast('账号身份缺失，请刷新列表'); return; }
  btn.disabled = true;
  const old = btn.textContent;
  btn.textContent = '…';
  try {
    if (act === 'bills') {
      const d = await api(`account/${encodeURIComponent(id)}/bills?limit=60`);
      openSheet(`${a.phone} · 流水`, billHTML(d.items || [], d.error));
    } else if (act === 'probe') {
      const d = await api(`account/${encodeURIComponent(id)}/probe`, {method:'POST'});
      toast(d.ok ? `测活成功 ${d.status} · ${d.ms}ms` : `测活失败：${d.error || '?'}`, 2600);
    } else if (act === 'checkin') {
      const d = await api(`account/${encodeURIComponent(id)}/checkin`, {method:'POST'});
      toast(d.ok ? '签到请求已提交' : `签到失败：${d.error || '?'}`, 2600);
      loaded.accounts = false;
      setTimeout(loadAccounts, 900);
    }
  } catch (e) {
    if (e.message !== 'unauth') toast('失败：' + e.message);
  } finally {
    btn.disabled = false;
    btn.textContent = old;
  }
}

/* ══════════ 用量 ══════════ */
async function loadUsage() {
  const rg = $('#usageRange').value;
  try {
    const d = await api('usage/overview?range=' + rg);
    renderUsage(d);
  } catch (e) {
    if (e.message !== 'unauth') toast('用量加载失败：' + e.message);
  }
}

function _fmtTs(ts) {
  const d = new Date(ts * 1000 + 8 * 3600 * 1000);
  const p = n => String(n).padStart(2, '0');
  return `${d.getUTCFullYear()}-${p(d.getUTCMonth()+1)}-${p(d.getUTCDate())} ${p(d.getUTCHours())}:${p(d.getUTCMinutes())}`;
}

function renderUsage(d) {
  const t = d.totals || {};
  const tok = (t.prompt || 0) + (t.completion || 0);
  $('#uReq').textContent = fmt(t.requests || 0);
  $('#uOk').textContent = fmt((t.requests || 0) - (t.failed || 0));
  $('#uFail').textContent = fmt(t.failed || 0);
  $('#uTok').textContent = fmt(tok) + (t.usage_unknown ? `（${fmt(t.usage_unknown)} 次用量未知）` : '');
  $('#uLat').textContent = (t.latency_ms ? fmt(t.latency_ms) + ' ms' : '—') + (t.tps ? ' · ' + t.tps + ' tok/s' : '');
  $('#trendSub2').textContent = d.label + ' · ' + d.buckets + ' 个时段 · 峰值 ' + fmt(d.peak) + ' tokens';
  $('#bucketSub').textContent = d.label + ' · 每 ' + _bucketName(d.bucket_sec) + ' 一桶';
  $('#uFirst').textContent = d.first_ts ? _fmtTs(d.first_ts) : '—';
  $('#uRows').textContent = fmt(d.total_rows || 0);
  $('#uDb').textContent = d.db_kb || 0;
  if (t.usage_partial) $('#uTok').textContent += `（${fmt(t.usage_partial)} 次仅有部分累计，未计入最终 Token）`;
  const ps = d.persistence || {};
  if (ps.pending || ps.error || ps.rejected) $('#uRows').textContent += ` · 待持久化 ${fmt(ps.pending || 0)} 条${ps.error ? ' · 写盘失败：' + ps.error : ''}${ps.rejected ? ' · 拒收 ' + fmt(ps.rejected) + ' 条' : ''}`;

  // 趋势 canvas
  const cv = $('#trendCanvas2');
  drawTrend(cv, d.series || []);

  // 模型分布
  $('#modelTbl tbody').innerHTML = (d.models || []).map(m =>
    `<tr><td>${esc(m.model)}</td><td class="num">${fmt(m.calls)}</td>
     <td class="num">${fmt(m.prompt)}</td><td class="num">${fmt(m.completion)}</td>
     <td class="num ${m.failed ? 'bad' : ''}">${fmt(m.failed)}</td></tr>`).join('') || '<tr><td colspan="5" class="empty">无数据</td></tr>';

  // 账号分布
  const phones = (ACCTS || []).reduce((o, a) => (o[a.id] = a.phone, o), {});
  $('#acctTbl tbody').innerHTML = (d.accounts || []).map(a =>
    `<tr><td>${esc(phones[a.id] || ('已移除账号 ' + a.id))}</td><td class="num">${fmt(a.calls)}</td>
     <td class="num">${fmt(a.prompt + a.completion)}</td><td class="num">${fmt(a.cost)}</td></tr>`).join('') || '<tr><td colspan="4" class="empty">无数据</td></tr>';

  // 时间段明细
  $('#bucketTbl tbody').innerHTML = (d.series || []).slice().reverse().map(b =>
    `<tr><td>${_fmtTs(b.ts)}</td><td class="num">${fmt(b.calls)}</td>
     <td class="num">${fmt(b.prompt)}</td><td class="num">${fmt(b.completion)}</td>
     <td class="num ${b.failed ? 'bad' : ''}">${fmt(b.failed)}</td></tr>`).join('') || '<tr><td colspan="5" class="empty">无数据</td></tr>';
}

function _bucketName(sec) {
  if (!sec) return '—';
  if (sec % 86400 === 0) return (sec / 86400) + ' 天';
  if (sec % 3600 === 0) return (sec / 3600) + ' 小时';
  if (sec % 60 === 0) return (sec / 60) + ' 分钟';
  return sec + ' 秒';
}

function drawTrend(cv, series) {
  const wrap = cv.parentElement;
  const w = wrap.clientWidth || 320;
  const h = 150;
  cv.width = w * (window.devicePixelRatio || 1);
  cv.height = h * (window.devicePixelRatio || 1);
  cv.style.width = w + 'px';
  cv.style.height = h + 'px';
  const ctx = cv.getContext('2d');
  ctx.scale(window.devicePixelRatio || 1, window.devicePixelRatio || 1);
  ctx.clearRect(0, 0, w, h);
  const n = series.length || 1;
  const max = Math.max(1, ...series.map(s => Math.max(s.prompt + s.completion, 1)));
  const bw = w / n;
  const pad = 6;
  const css = getComputedStyle(document.body);
  const axis = css.getPropertyValue('--line').trim() || '#e6e8ee';
  const fg = css.getPropertyValue('--muted').trim() || '#6b7280';
  series.forEach((s, i) => {
    const tot = s.prompt + s.completion;
    const bh = Math.max(1, Math.round(tot / max * (h - 36)));
    const x = i * bw + bw * 0.18;
    const bwi = bw * 0.64;
    const y = h - 16 - bh;
    ctx.fillStyle = s.failed ? 'rgba(220,38,38,.85)' : (css.getPropertyValue('--accent').trim() || '#5b5ef0');
    ctx.fillRect(x, y, bwi, bh);
    if (s.calls) {
      ctx.fillStyle = fg;
      ctx.font = '8px sans-serif';
      ctx.textAlign = 'center';
      const lab = s.calls > 9999 ? (s.calls / 1000).toFixed(0) + 'k' : String(s.calls);
      ctx.fillText(lab, x + bwi / 2, Math.max(8, y - 3));
    }
  });
  ctx.strokeStyle = axis;
  ctx.beginPath(); ctx.moveTo(0, h - 16); ctx.lineTo(w, h - 16); ctx.stroke();
}

/* ══════════ 模型 ══════════ */
let MCAT = [];

async function loadModels() {
  const days = 30;
  try {
    const [cat, use] = await Promise.all([api('models'), api('usage/model?days=' + days)]);
    const um = {};
    (use.models || []).forEach(m => um[m.model] = m);
    // 用量记录的 key 是模型 id（sn-deepseek-v4-1-flash-1017），catalog 的展示名是
    // name；之前拿 name 去匹配会永远落空，于是同一个模型被补成两行。这里按 id 对齐。
    const usedKeys = new Set();
    MCAT = (cat.models || []).map(m => {
      const key = m.id || m.model || m.name;
      const u = um[key] || {};
      usedKeys.add(key);
      return {
        name: m.name || key || '?',
        rate: m.effective_multiplier ?? m.multiplier ?? null,
        calls: u.calls || 0, tokens: (u.prompt_tokens || 0) + (u.completion_tokens || 0),
        points: u.cost_points || 0,
      };
    });
    // catalog 里没有的用量模型才补行，且跳过合成条目
    Object.keys(um).forEach(k => {
      if (usedKeys.has(k) || k === '(历史汇总)') return;
      const u = um[k];
      MCAT.push({ name: k, rate: null, calls: u.calls, tokens: (u.prompt_tokens || 0) + (u.completion_tokens || 0), points: u.cost_points });
    });
    renderModels();
  } catch (e) {
    if (e.message !== 'unauth') $('#modelTable tbody').innerHTML = `<tr><td colspan="5" class="empty err">加载失败：${esc(e.message)}</td></tr>`;
  }
}

function renderModels() {
  const kw = ($('#modelSearch').value || '').trim().toLowerCase();
  const sort = $('#modelSort').value;
  let list = MCAT.filter(m => !kw || m.name.toLowerCase().includes(kw));
  const cmp = {
    rate_asc: (a, b) => (a.rate ?? 9e9) - (b.rate ?? 9e9),
    rate_desc: (a, b) => (b.rate ?? -1) - (a.rate ?? -1),
    usage_desc: (a, b) => b.points - a.points,
    name: (a, b) => a.name.localeCompare(b.name),
  }[sort];
  list = list.sort(cmp);
  $('#modelSub').textContent = `${list.length} 个 · 近 30 天`;
  const tb = $('#modelTable tbody');
  if (!list.length) { tb.innerHTML = '<tr><td colspan="5" class="empty">无匹配模型</td></tr>'; return; }
  tb.innerHTML = list.map(m => `<tr>
    <td style="font-family:ui-monospace,monospace;font-size:12px">${esc(m.name)}</td>
    <td class="num">${m.rate === null ? '—' : Number(m.rate).toFixed(2)}</td>
    <td class="num">${fmt(m.calls)}</td><td class="num">${fmt(m.tokens)}</td>
    <td class="num ${m.points ? 'neg' : ''}">${m.points ? '-' + fmt(m.points) : '0'}</td></tr>`).join('');
}

/* ══════════ 流水 ══════════ */
function billHTML(items, err) {
  if (err) return `<div class="empty err">${esc(err)}</div>`;
  if (!items.length) return '<div class="empty">无流水</div>';
  return `<div class="scroll-x"><table class="tbl">
    <thead><tr><th>时间</th><th>事件</th><th class="num">积分</th></tr></thead>
    <tbody>${items.map(b => {
      const p = Number(b.points || 0);
      return `<tr><td style="white-space:nowrap">${esc(hm(b.created_at))}</td>
        <td>${esc(b.event_name || '?')}</td>
        <td class="num ${p > 0 ? 'pos' : p < 0 ? 'neg' : ''}">${p > 0 ? '+' : ''}${fmt(p)}</td></tr>`;
    }).join('')}</tbody></table></div>`;
}

function initBills() {
  if (!ACCTS.length) loadAccounts().then(() => { });
}

async function loadBills() {
  const id = $('#billAcct').value;
  const tb = $('#billTable tbody');
  if (id === '') { tb.innerHTML = '<tr><td colspan="3" class="empty">选择账号后拉取</td></tr>'; return; }
  tb.innerHTML = '<tr><td colspan="3" class="empty">拉取中…</td></tr>';
  try {
    const d = await api(`account/${encodeURIComponent(id)}/bills?limit=60`);
    $('#billSub').textContent = `${d.items?.length || 0} 条`;
    tb.innerHTML = (d.items || []).map(b => {
      const p = Number(b.points || 0);
      return `<tr><td style="white-space:nowrap">${esc(hm(b.created_at))}</td>
        <td>${esc(b.event_name || '?')}</td>
        <td class="num ${p > 0 ? 'pos' : p < 0 ? 'neg' : ''}">${p > 0 ? '+' : ''}${fmt(p)}</td></tr>`;
    }).join('') || '<tr><td colspan="3" class="empty">无流水</td></tr>';
  } catch (e) {
    if (e.message !== 'unauth') tb.innerHTML = `<tr><td colspan="3" class="empty err">${esc(e.message)}</td></tr>`;
  }
}

/* ══════════ 日志 ══════════ */
async function loadLogs() {
  try {
    const d = await api('log?lines=250');
    const txt = typeof d === 'string' ? d : (d.log || d.text || JSON.stringify(d, null, 1));
    $('#logbox').textContent = txt || '（空）';
    $('#logSub').textContent = txt ? txt.split('\n').length + ' 行' : '';
  } catch (e) {
    if (e.message !== 'unauth') $('#logbox').textContent = '加载失败：' + e.message;
  }
}

/* ══════════ 弹层 ══════════ */
function openSheet(title, html) {
  $('#sheetTitle').textContent = title;
  $('#sheetContent').innerHTML = html;
  $('#sheet').classList.add('show');
}
const closeSheet = () => $('#sheet').classList.remove('show');

/* ══════════ 事件 ══════════ */
/* 抽屉 */
const openDrawer = () => { $('#drawer').classList.add('show'); $('#drawerMask').classList.add('show'); };
const closeDrawer = () => { $('#drawer').classList.remove('show'); $('#drawerMask').classList.remove('show'); };
$('#btnMenu').addEventListener('click', openDrawer);
$('#drawerMask').addEventListener('click', closeDrawer);
$('#drawerNav').addEventListener('click', e => {
  const t = e.target.closest('.ditem');
  if (!t) return;
  go(t.dataset.view);
  closeDrawer();
});
document.addEventListener('keydown', e => { if (e.key === 'Escape') { closeDrawer(); closeSheet(); } });

/* 抽屉页脚：网关状态 */
function renderDrawerFoot() {
  const el = $('#drawerFoot');
  if (!el) return;
  const n = (ACCTS || []).length || (OV && OV.accounts) || 0;
  const gw = ($('#chipGateway') || {}).textContent || '—';
  const ts = new Date().toLocaleTimeString('zh-CN', { hour12: false });
  el.innerHTML = '网关 <b>' + gw + '</b> · 账号 ' + n + '<br>刷新 ' + ts;
  if ($('#drawerSub') && n) $('#drawerSub').textContent = n + ' 个账号 · 轮询';
}

$('#btnRefresh').addEventListener('click', async e => {
  const b = e.currentTarget;
  b.classList.add('spin');
  const cur = location.hash.slice(1) || 'overview';
  go(cur, true);
  setTimeout(() => b.classList.remove('spin'), 700);
});

$('#acctSearch').addEventListener('input', renderAccounts);
$('#acctSort').addEventListener('change', renderAccounts);

$('#acctList').addEventListener('click', e => {
  const b = e.target.closest('button[data-act]');
  if (b) acctAction(b.dataset.act, b.dataset.id, b);
});

$('#btnCheckinAll').addEventListener('click', async e => {
  const b = e.currentTarget;
  b.disabled = true;
  b.textContent = '签到中…';
  try {
    const d = await api('checkin', { method: 'POST' });
    toast(d.ok ? '签到完成' : `签到结束，仍有 ${(d.missing || []).length} 个待处理`, 2200);
    setTimeout(() => { loaded.accounts = false; loadAccounts(); }, 1500);
  } catch (err) {
    if (err.message !== 'unauth') toast('失败：' + err.message);
  } finally {
    b.disabled = false;
    b.textContent = '全部签到';
  }
});

$('#usageRange').addEventListener('change', loadUsage);
$('#btnUsageReload').addEventListener('click', loadUsage);
$('#modelSearch').addEventListener('input', renderModels);
$('#modelSort').addEventListener('change', renderModels);
$('#billAcct').addEventListener('change', loadBills);
$('#btnBillReload').addEventListener('click', loadBills);
$('#btnLogReload').addEventListener('click', loadLogs);
$('#sheetClose').addEventListener('click', closeSheet);
$('#sheet').addEventListener('click', e => { if (e.target.id === 'sheet') closeSheet(); });
window.addEventListener('hashchange', () => go(location.hash.slice(1) || 'overview'));

/* 实时刷新：当前视图每 20 秒重载一次 */
let liveTimer = null;
function setLive(ok) {
  const c = $('#chipLive');
  if (!c) return;
  c.classList.toggle('stale', !ok);
  const t = new Date();
  c.textContent = ok ? '实时 ' + String(t.getHours()).padStart(2,'0') + ':' + String(t.getMinutes()).padStart(2,'0') : '离线';
}
function liveTick() {
  const v = (location.hash.slice(1) || 'overview');
  if (document.hidden) return;
  if (v === 'overview') loadOverview().then(ok => setLive(ok === true)).catch(() => setLive(false));
  else if (v === 'accounts') loadAccounts().then(ok => setLive(ok === true)).catch(() => setLive(false));
}
function startLive() {
  if (liveTimer) clearInterval(liveTimer);
  liveTimer = setInterval(liveTick, 20000);
  document.addEventListener('visibilitychange', () => { if (!document.hidden) liveTick(); });
}

/* 启动 */
go(location.hash.slice(1) || 'overview');
startLive();
setLive(true);

/* ══════════ 数字自适应 ══════════
   卡片里的长数字（196,606,883）不换行、不撑破：按可用宽度逐步缩字号。
   MutationObserver 覆盖所有页面，不用在每个 render 函数里各写一遍。 */
function fitNums() {
  document.querySelectorAll('.stat .v,.stat2 .v,.metric .v,.summary .s-item .v,td.num').forEach(el => {
    if (!el.isConnected) return;
    el.style.fontSize = '';
    const avail = el.clientWidth || el.parentElement && el.parentElement.clientWidth || 0;
    if (!avail) return;
    let fs = parseFloat(getComputedStyle(el).fontSize) || 16;
    let guard = 0;
    while (el.scrollWidth > el.clientWidth + 1 && fs > 9 && guard++ < 24) {
      fs -= 1;
      el.style.fontSize = fs + 'px';
    }
  });
}
function scheduleFit() { clearTimeout(window.__fitT); window.__fitT = setTimeout(fitNums, 40); }
if (document.body) {
  new MutationObserver(scheduleFit).observe(document.body, { childList: true, subtree: true });
}
window.addEventListener('resize', scheduleFit);
window.addEventListener('orientationchange', scheduleFit);
setTimeout(fitNums, 300);
