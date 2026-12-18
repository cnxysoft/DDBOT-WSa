/* 推送记录页（依赖 app.js 的 $/esc/apiJSON/createAuthStream/PLATFORM_META） */
window.PushPage = (() => {
  let sseConnected = false;
  let inited = false;
  let buffer = []; // 前端缓冲（SSE 回放 + 实时），上限 500
  const seen = new Set();
  let renderScheduled = false;

  function isActive() {
    return !!$('#page-pushes')?.classList.contains('active');
  }

  function canRender() {
    return isActive() && !document.hidden;
  }

  // SSE 推送事件可能连续到达；合并到下一帧，且隐藏页完全不更新 DOM。
  function scheduleRender() {
    if (renderScheduled) return;
    renderScheduled = true;
    requestAnimationFrame(() => {
      renderScheduled = false;
      if (canRender()) render();
    });
  }

  const STATUS_META = {
    sent: { text: '已发送', cls: 'ok' },
    failed: { text: '发送失败', cls: 'bad' },
    skipped: { text: '已跳过', cls: 'warn' },
  };

  // 时间格式：跨天记录带日期（30 天窗口内区分）
  function fmtRowTime(iso) {
    const t = new Date(iso);
    const hh = [t.getHours(), t.getMinutes(), t.getSeconds()]
      .map((n) => String(n).padStart(2, '0')).join(':');
    const now = new Date();
    if (t.toDateString() === now.toDateString()) return hh;
    return (t.getMonth() + 1) + '-' + String(t.getDate()).padStart(2, '0') + ' ' + hh;
  }

  // 平台筛选静态预置全部支持的平台（无数据时也可按平台筛）
  function presetSiteOptions() {
    const sel = $('#push-site-filter');
    const seen = new Set(Array.from(sel.options).map((o) => o.value));
    for (const [site, meta] of Object.entries(PLATFORM_META)) {
      if (!seen.has(site)) {
        seen.add(site);
        const o = document.createElement('option');
        o.value = site;
        o.textContent = meta.name || site;
        sel.appendChild(o);
      }
    }
  }

  function row(e) {
    const meta = STATUS_META[e.status] || { text: e.status, cls: 'warn' };
    return '<tr>'
      + '<td class="mono dim">' + fmtRowTime(e.time) + '</td>'
      + '<td><span class="site-badge">' + esc((PLATFORM_META[e.site] || {}).name || e.site) + '</span></td>'
      + '<td class="dim">' + esc(window.SUB_TYPE_NAMES?.[e.type] || e.type || '') + '</td>'
      + '<td class="mono">' + esc(e.groupCode) + '</td>'
      + '<td class="mono">' + esc(e.target || '') + '</td>'
      + '<td class="push-summary">' + esc(e.summary || '') + '</td>'
      + '<td><span class="badge ' + meta.cls + '">' + meta.text + '</span></td>'
      + '</tr>';
  }

  function fillSiteOptions() {
    presetSiteOptions(); // 静态预置；历史数据可能含额外平台，下面继续补录
    const sel = $('#push-site-filter');
    const seen = new Set(Array.from(sel.options).map((o) => o.value));
    for (const e of buffer) {
      if (e.site && !seen.has(e.site)) {
        seen.add(e.site);
        const o = document.createElement('option');
        o.value = e.site;
        o.textContent = (PLATFORM_META[e.site] || {}).name || e.site;
        sel.appendChild(o);
      }
    }
  }

  function render() {
    const tbody = $('#push-tbody');
    if (!tbody) return;
    normalizeBuffer();
    fillSiteOptions();
    const siteF = $('#push-site-filter').value;
    const statusF = $('#push-status-filter').value;
    const rows = buffer.filter((e) => (!siteF || e.site === siteF) && (!statusF || e.status === statusF));
    tbody.innerHTML = rows.length
      ? rows.map(row).join('')
      : '<tr><td colspan="7" class="empty">暂无推送记录</td></tr>';
  }

  // 唯一键包含时间：SSE 每次（重）连接都会回放环形缓冲，同一记录会重复到达；
  // 不同时间但内容相同的推送则是真实的多条记录，不能误合并。
  function entryKey(e) {
    return [e.time || '', e.site || '', e.type || '', e.groupCode ?? '', e.target || '', e.summary || '', e.status || ''].join('|');
  }

  function normalizeBuffer() {
    buffer.sort((a, b) => new Date(a.time) - new Date(b.time));
    while (buffer.length > 500) {
      seen.delete(entryKey(buffer.shift()));
    }
  }

  function rememberEntry(e) {
    if (!e || typeof e !== 'object') return false;
    const key = entryKey(e);
    if (seen.has(key)) return false;
    seen.add(key);
    buffer.push(e);
    return true;
  }

  function append(e) {
    if (!rememberEntry(e)) return;
    if (buffer.length > 500) normalizeBuffer();
    if (canRender()) scheduleRender();
  }

  function setSSE(on) {
    sseConnected = on;
    const b = $('#push-conn');
    if (b) { b.className = 'badge ' + (on ? 'on' : 'off'); b.textContent = on ? '实时' : '重连中'; }
  }

  function init() {
    if (inited) return;
    inited = true;
    $('#push-site-filter').addEventListener('change', render);
    $('#push-status-filter').addEventListener('change', render);
  }

  const stream = createAuthStream('/api/v1/pushes/stream', setSSE, append,
    () => isActive() && !document.hidden);

  async function loadHistory() {
    const session = authSession();
    try {
      const data = await apiJSON('/api/v1/pushes?limit=500');
      if (!isCurrentAuth(session)) return;
      for (const e of data.pushes || []) rememberEntry(e);
      normalizeBuffer();
      if (canRender()) render();
    } catch (e) { /* 静默：SSE 仍工作 */ }
  }

  function enter() {
    init();
    loadHistory();
    if (!sseConnected) stream.connect();
  }

  function leave() {
    stream.stop();
  }

  function sync() {
    if (!isActive()) return;
    render();
    if (!sseConnected) stream.connect();
  }

  return { enter, stop: stream.stop, leave, sync };
})();
