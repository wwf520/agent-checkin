(() => {
  'use strict';

  const $ = (sel, root = document) => root.querySelector(sel);
  const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

  const SERVICES = ['qoder', 'workbuddy'];
  const SERVICE_LABEL = { qoder: 'Qoder 签到', workbuddy: 'WorkBuddy 签到' };

  const VIEW_META = {
    'qoder-overview': ['总览', 'Qoder 账号运行状态与最近签到记录'],
    'qoder-accounts': ['账号管理', '管理 Qoder 登录凭证、设备指纹与启用状态'],
    'qoder-settings': ['定时与通知', '设置 Qoder 每日签到时间、推送渠道与登录密码'],
    'qoder-records': ['运行记录', 'Qoder 最近运行结果与服务器日志'],
    'workbuddy-overview': ['总览', 'WorkBuddy 每日积分领取状态与最近记录'],
    'workbuddy-accounts': ['账号管理', '管理 WorkBuddy accessToken 与用户标识'],
    'workbuddy-settings': ['定时', '设置 WorkBuddy 每日自动领取时间'],
    'workbuddy-records': ['运行记录', 'WorkBuddy 最近领取结果与服务器日志'],
  };

  const STATUS_TEXT = {
    claimed: { label: '已领取', cls: 'tone-success' },
    already: { label: '已签到', cls: 'tone-info-pill' },
    no_campaign: { label: '无活动', cls: 'tone-muted-pill' },
    disabled: { label: '已停用', cls: 'tone-muted-pill' },
    error: { label: '失败', cls: 'tone-danger-pill' },
    unauthorized: { label: '凭证失效', cls: 'tone-danger-pill' },
    dry_run: { label: '试运行', cls: 'tone-warn-pill' },
  };

  const NOTIFY_TYPES = [
    ['serverchan', 'Server酱'],
    ['wecom', '企业微信'],
    ['telegram', 'Telegram'],
    ['generic', '通用 Webhook'],
  ];
  const NOTIFY_FIELDS = {
    serverchan: ['sendKey'],
    wecom: ['webhook'],
    telegram: ['botToken', 'chatId'],
    generic: ['webhook'],
  };
  const FIELD_LABELS = {
    sendKey: 'SendKey',
    webhook: 'Webhook 地址',
    botToken: 'Bot Token',
    chatId: 'Chat ID',
  };
  const FIELD_PLACEHOLDER = {
    sendKey: 'Server酱 SendKey',
    webhook: 'https://example.com/webhook',
    botToken: 'Telegram Bot Token',
    chatId: 'Telegram Chat ID',
  };
  const SOURCE_LABELS = {
    local: '本机导入',
    login: '浏览器登录',
    manual: '手动添加',
  };
  const THEME_KEY = 'qoder-console-theme';

  const state = {
    authenticated: false,
    overviews: { qoder: null, workbuddy: null },
    view: 'qoder-overview',
    pollTimer: null,
    device: null,
    deviceName: '',
    modalService: 'qoder',
    settingsNotifyType: 'serverchan',
    settingsDirty: false,
    logsOpen: false,
    passwordOpen: false,
    balancesAt: { qoder: 0, workbuddy: 0 },
    balanceLoading: { qoder: false, workbuddy: false },
  };

  function viewService(view = state.view) {
    return String(view).split('-')[0] || 'qoder';
  }

  function viewPage(view = state.view) {
    return String(view).split('-')[1] || 'overview';
  }

  function currentOverview() {
    return state.overviews[viewService()];
  }

  function apiBase(service) {
    return service === 'workbuddy' ? '/api/workbuddy' : '/api';
  }

  function serviceName(service) {
    return service === 'workbuddy' ? 'WorkBuddy' : 'Qoder';
  }

  function esc(value) {
    const map = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };
    return String(value == null ? '' : value).replace(/[&<>"']/g, (ch) => map[ch]);
  }

  function fmtTime(value, full = false) {
    const s = String(value || '');
    const m = s.match(/^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2}))?/);
    if (!m) return s || '—';
    if (full) return `${m[1]}-${m[2]}-${m[3]} ${m[4]}:${m[5]}:${m[6] || '00'}`;
    return `${m[2]}-${m[3]} ${m[4]}:${m[5]}`;
  }

  function statusInfo(status) {
    return STATUS_TEXT[status] || { label: '待运行', cls: 'tone-muted-pill' };
  }

  function statusPill(status) {
    const info = statusInfo(status);
    return `<span class="status-pill ${info.cls}"><i aria-hidden="true"></i>${info.label}</span>`;
  }

  function initials(name, service) {
    const s = String(name || '').trim();
    return s ? s.slice(0, 2) : (service === 'workbuddy' ? 'W' : 'Q');
  }

  function sourceLabel(source) {
    return SOURCE_LABELS[source] || source || '本地配置';
  }

  function emptyStateHTML(title, desc) {
    return `<div class="empty-state"><p>${esc(title)}${desc ? '。' + esc(desc) : ''}</p></div>`;
  }

  function toast(message, tone = 'info') {
    const root = $('#toast-root');
    if (!root) return;
    const el = document.createElement('div');
    el.className = `toast ${tone}`;
    el.setAttribute('role', 'status');
    const dot = document.createElement('i');
    dot.setAttribute('aria-hidden', 'true');
    const span = document.createElement('span');
    span.textContent = message;
    el.append(dot, span);
    root.appendChild(el);
    setTimeout(() => el.remove(), 4200);
  }

  async function api(path, options = {}) {
    const opts = {
      method: options.method || 'GET',
      headers: { Accept: 'application/json', 'X-Requested-With': 'qoder-web' },
    };
    if (options.body !== undefined) {
      opts.headers['Content-Type'] = 'application/json';
      opts.body = JSON.stringify(options.body);
    }
    const res = await fetch(path, opts);
    const text = await res.text();
    let data = null;
    if (text) {
      try { data = JSON.parse(text); } catch (_err) { data = null; }
    }
    if (res.status === 401 && !options.noRedirect) {
      showLogin();
      throw new Error((data && data.error) || '会话已过期，请重新登录');
    }
    if (!res.ok) {
      const err = new Error((data && data.error) || `请求失败（${res.status}）`);
      err.status = res.status;
      throw err;
    }
    return data || {};
  }

  /* ---------------- theme ---------------- */

  function currentTheme() {
    const explicit = document.documentElement.getAttribute('data-theme');
    if (explicit === 'light' || explicit === 'dark') return explicit;
    return window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
  }

  function applyTheme(theme) {
    if (theme === 'light' || theme === 'dark') {
      document.documentElement.setAttribute('data-theme', theme);
    } else {
      document.documentElement.removeAttribute('data-theme');
    }
    updateThemeButton();
  }

  function updateThemeButton() {
    const btn = $('#theme-btn');
    if (btn) {
      btn.setAttribute('aria-label', currentTheme() === 'dark' ? '切换到浅色主题' : '切换到深色主题');
      btn.setAttribute('title', currentTheme() === 'dark' ? '切换到浅色主题' : '切换到深色主题');
    }
  }

  function initTheme() {
    let stored = null;
    try { stored = localStorage.getItem(THEME_KEY); } catch (_err) { stored = null; }
    applyTheme(stored);
  }

  /* ---------------- view switching ---------------- */

  function updateHeader() {
    const service = viewService();
    const ov = state.overviews[service];
    if (!ov) return;
    const label = $('#server-state-label');
    if (label) label.textContent = ov.server && ov.server.timezone ? `服务运行中 · ${ov.server.timezone}` : '服务运行中';
  }

  function updateCheckinButton() {
    const btn = $('#checkin-btn');
    const label = $('#checkin-label');
    if (!btn || !label) return;
    const service = viewService();
    const ov = state.overviews[service];
    const running = !!(ov && ov.checkin && ov.checkin.running);
    btn.classList.toggle('is-loading', running);
    btn.disabled = running;
    btn.setAttribute('aria-busy', running ? 'true' : 'false');
    const isWb = service === 'workbuddy';
    label.textContent = running ? (isWb ? '领取中…' : '签到中…') : (isWb ? '领取积分' : '一键签到');
  }

  function applyView() {
    $$('.nav-item').forEach((btn) => btn.classList.toggle('is-active', btn.dataset.view === state.view));
    Object.keys(VIEW_META).forEach((key) => {
      const el = $(`#view-${key}`);
      if (el) el.hidden = key !== state.view;
    });
    const meta = VIEW_META[state.view] || VIEW_META['qoder-overview'];
    const service = viewService();
    const title = $('#page-title');
    const subtitle = $('#page-subtitle');
    if (title) title.textContent = meta[0];
    if (subtitle) subtitle.textContent = meta[1];
    document.title = `${SERVICE_LABEL[service]} · ${meta[0]}`;
    try { history.replaceState(null, '', `#${state.view}`); } catch (_err) { /* ignore */ }
    updateHeader();
    updateCheckinButton();
    const ov = state.overviews[service];
    if (!ov) return;
    const page = viewPage();
    if (page === 'settings') {
      state.settingsDirty = false;
      renderSettings(ov, service);
    } else if (page === 'records') {
      renderRecords(ov, service);
      loadLogs(service);
    } else {
      renderView(service, page);
      if (page === 'overview' || page === 'accounts') refreshBalances(service);
    }
  }

  function updateBalanceButton(service) {
    const root = $(`#view-${service}-overview`);
    if (!root) return;
    const btn = $('.summary-refresh', root);
    if (!btn) return;
    const loading = !!state.balanceLoading[service];
    btn.disabled = loading;
    btn.textContent = loading ? '刷新中…' : '刷新余额';
  }

  async function refreshBalances(service, force = false) {
    if (state.balanceLoading[service]) return;
    const last = state.balancesAt[service] || 0;
    if (!force && Date.now() - last < 60000) return;
    state.balanceLoading[service] = true;
    updateBalanceButton(service);
    try {
      await api(`${apiBase(service)}/credits/refresh`, { method: 'POST', body: {} });
      state.balancesAt[service] = Date.now();
      await loadOverview(true);
    } catch (err) {
      if (force) toast(err.message || '刷新余额失败', 'error');
    } finally {
      state.balanceLoading[service] = false;
      updateBalanceButton(service);
    }
  }

  function switchView(view) {
    if (!VIEW_META[view] || state.view === view) return;
    state.view = view;
    applyView();
  }

  /* ---------------- data loading ---------------- */

  function schedulePoll(ms = 20000) {
    clearTimeout(state.pollTimer);
    state.pollTimer = setTimeout(async () => {
      if (!state.authenticated) return;
      if (document.hidden) { schedulePoll(10000); return; }
      await loadOverview(true);
    }, ms);
  }

  async function loadOverview(silent = false) {
    if (!state.authenticated) return;
    const wasRunning = {};
    SERVICES.forEach((svc) => {
      const ov = state.overviews[svc];
      wasRunning[svc] = !!(ov && ov.checkin && ov.checkin.running);
    });
    let qoderOv;
    let wbOv;
    try {
      [qoderOv, wbOv] = await Promise.all([api('/api/overview'), api('/api/workbuddy/overview')]);
    } catch (err) {
      if (err.status === 401) return;
      if (!silent) toast(err.message || '加载失败', 'error');
      schedulePoll(15000);
      return;
    }
    state.overviews.qoder = qoderOv;
    state.overviews.workbuddy = wbOv;
    updateHeader();
    updateCheckinButton();
    const service = viewService();
    const page = viewPage();
    if (page === 'settings') {
      if (!state.settingsDirty) renderSettings(state.overviews[service], service);
    } else {
      renderView(service, page);
      if (page === 'records') loadLogs(service);
    }
    let anyRunning = false;
    SERVICES.forEach((svc) => {
      const ov = state.overviews[svc];
      const nowRunning = !!(ov && ov.checkin && ov.checkin.running);
      if (nowRunning) anyRunning = true;
      if (wasRunning[svc] && !nowRunning) {
        const prefix = svc === 'workbuddy' ? 'WorkBuddy ' : '';
        if (ov.checkin && ov.checkin.lastError) {
          toast(`${prefix}签到失败：${ov.checkin.lastError}`, 'error');
        } else if (ov.lastRun) {
          toast(`${prefix}签到完成：${ov.lastRun.claimed} 成功 / ${ov.lastRun.already} 跳过 / ${ov.lastRun.failed} 失败`, ov.lastRun.failed ? 'error' : 'success');
        }
        refreshBalances(svc, true);
      }
    });
    schedulePoll(anyRunning ? 1500 : 20000);
  }

  function renderView(service, page) {
    const ov = state.overviews[service];
    if (!ov) return;
    if (page === 'overview') renderOverview(ov, service);
    else if (page === 'accounts') renderAccounts(ov, service);
    else if (page === 'records') renderRecords(ov, service);
  }

  /* ---------------- render: shared pieces ---------------- */

  function accountCardHTML(acc, detailed, service) {
    const isWb = service === 'workbuddy';
    const effectiveStatus = acc.latestStatus || (acc.enabled ? '' : 'disabled');
    const balance = typeof acc.creditsNow === 'number' ? acc.creditsNow
      : (typeof acc.creditsAfter === 'number' ? acc.creditsAfter : null);
    const creditsText = balance === null ? '—' : Number(balance).toFixed(2);
    const message = acc.latestMessage ? esc(acc.latestMessage) : esc(acc.enabled ? '暂无运行记录' : '账号已停用');
    const metaParts = [];
    if (acc.latestTime) metaParts.push(esc(fmtTime(acc.latestTime)));
    metaParts.push(`${isWb ? '剩余积分' : '剩余 Credits'} ${creditsText}`);
    const meta = `<span class="account-meta">${metaParts.join(' · ')}</span>`;
    return `<article class="card account-card">
      <div class="account-top">
        <span class="avatar" aria-hidden="true">${esc(initials(acc.name, service))}</span>
        <div class="account-title">
          <div class="account-name" title="${esc(acc.name)}">${esc(acc.name)}</div>
          <div class="account-sub mono">${esc(acc.tokenMasked || '未设置 Token')}</div>
        </div>
        ${statusPill(effectiveStatus)}
      </div>
      <div class="account-msg">${message}</div>
      <div class="account-footer">
        <span class="switch-wrap">
          <button class="switch" type="button" role="switch" aria-checked="${acc.enabled ? 'true' : 'false'}" aria-label="启用账号 ${esc(acc.name)}" data-action="toggle-account" data-index="${acc.index}" data-enabled="${acc.enabled ? 'true' : 'false'}"></button>
          <span>${acc.enabled ? '已启用' : '已停用'}</span>
        </span>
        <div class="account-footer-right">
          ${meta}
          ${detailed ? `<div class="card-actions">
            <button class="btn btn-outline btn-sm" type="button" data-action="edit-account" data-index="${acc.index}">编辑</button>
            <button class="btn btn-danger btn-sm" type="button" data-action="delete-account" data-index="${acc.index}">删除</button>
          </div>` : ''}
        </div>
      </div>
    </article>`;
  }

  function runItemHTML(run, service) {
    const results = (run.results || []).map((res) => {
      const info = statusInfo(res.status);
      const creditLabel = service === 'workbuddy' ? '积分' : '余额';
      const credits = typeof res.creditsAfter === 'number' ? `<span class="result-credit">${creditLabel} ${res.creditsAfter.toFixed(2)}</span>` : '';
      return `<div class="result-row">
        <span class="status-pill ${info.cls}"><i aria-hidden="true"></i>${info.label}</span>
        <span class="result-name">${esc(res.name)}</span>
        <span class="result-msg">${esc(res.message || '')}</span>
        ${credits}
      </div>`;
    }).join('');
    return `<div class="run-item">
      <div class="run-head">
        <span class="run-time">${esc(fmtTime(run.time, true))}</span>
        ${run.dryRun ? '<span class="pill warn">试运行</span>' : ''}
        <span class="run-counts"><b class="ok">${run.claimed || 0}</b> 成功 · <b class="info">${run.already || 0}</b> 跳过 · <b class="bad">${run.failed || 0}</b> 失败</span>
      </div>
      ${results}
    </div>`;
  }

  /* ---------------- render: views ---------------- */

  function renderOverview(ov, service) {
    const isWb = service === 'workbuddy';
    const accounts = ov.accounts || [];
    const enabled = accounts.filter((a) => a.enabled).length;
    const last = ov.lastRun || null;
    const scheduleTime = (ov.schedule && ov.schedule.time) || (isWb ? '09:05' : '10:08');
    const el = $(`#view-${service}-overview`);
    if (!el) return;
    const emptyCard = isWb
      ? `<div class="card empty-state"><p>还没有配置账号。</p><button class="btn btn-ink btn-sm" type="button" data-action="goto-accounts">去添加账号</button></div>`
      : `<div class="card empty-state"><p>还没有配置账号。</p><button class="btn btn-ink btn-sm" type="button" data-action="goto-accounts">去添加账号</button></div>`;
    const lastValue = last
      ? `<span class="${last.failed ? 'tone-danger' : 'tone-mint'}">${last.claimed} 成功</span> · ${last.already} 跳过 · ${last.failed} 失败`
      : '尚未运行';
    el.innerHTML = `
      <section class="card summary-bar">
        <div class="summary-item">
          <span class="summary-k">已启用账号</span>
          <b>${enabled} / ${accounts.length}</b>
        </div>
        <div class="summary-item">
          <span class="summary-k">上次${isWb ? '领取' : '签到'}${last ? ' · ' + esc(fmtTime(last.time)) : ''}</span>
          <b>${lastValue}</b>
        </div>
        <div class="summary-item">
          <span class="summary-k">下次自动${isWb ? '领取' : '签到'}</span>
          <b>${esc(scheduleTime)}</b>
        </div>
        <button class="btn btn-ghost btn-sm summary-refresh" type="button" data-action="refresh-balances" ${state.balanceLoading[service] ? 'disabled' : ''}>${state.balanceLoading[service] ? '刷新中…' : '刷新余额'}</button>
      </section>
      <section class="account-grid">
        ${accounts.length ? accounts.map((a) => accountCardHTML(a, false, service)).join('') : emptyCard}
      </section>`;
  }

  function renderAccounts(ov, service) {
    const isWb = service === 'workbuddy';
    const accounts = ov.accounts || [];
    const el = $(`#view-${service}-accounts`);
    if (!el) return;
    const actions = `<button class="btn btn-ink btn-sm" type="button" data-action="device-login">浏览器登录新账号</button>
      <button class="btn btn-outline btn-sm" type="button" data-action="add-account">手动添加</button>`;
    const emptyActions = `<div class="toolbar-actions"><button class="btn btn-ink btn-sm" type="button" data-action="device-login">浏览器登录新账号</button><button class="btn btn-outline btn-sm" type="button" data-action="add-account">手动添加</button></div>`;
    el.innerHTML = `
      <section class="view-toolbar">
        <div><h2>${isWb ? 'WorkBuddy 账号' : 'Qoder 账号'}</h2><p>支持浏览器登录或手动添加。</p></div>
        <div class="toolbar-actions">${actions}</div>
      </section>
      ${accounts.length ? `<section class="account-grid">${accounts.map((a) => accountCardHTML(a, true, service)).join('')}</section>` : `<div class="card empty-state"><p>还没有 ${esc(serviceName(service))} 账号。</p>${emptyActions}</div>`}`;
  }

  function updateNotifyVisibility(service) {
    const root = $(`#view-${service}-settings`);
    if (!root) return;
    const active = NOTIFY_FIELDS[state.settingsNotifyType] || ['sendKey'];
    $$('.notify-field', root).forEach((el) => { el.hidden = !active.includes(el.dataset.field); });
    $$('.chip[data-action="notify-type"]', root).forEach((btn) => {
      const on = btn.dataset.type === state.settingsNotifyType;
      btn.classList.toggle('is-active', on);
      btn.setAttribute('aria-pressed', on ? 'true' : 'false');
    });
  }

  function renderSettings(ov, service) {
    const el = $(`#view-${service}-settings`);
    if (!el) return;
    const isWb = service === 'workbuddy';
    const time = (ov.schedule && ov.schedule.time) || (isWb ? '09:05' : '10:08');
    const nextRun = (ov.schedule && ov.schedule.nextRun) || '';
    const tz = (ov.server && ov.server.timezone) || 'CST';
    const timeCard = `
      <div class="card">
        <h2>每日定时</h2>
        <p class="muted">每天按此时间自动${isWb ? '领取' : '签到'}（服务器时区 ${esc(tz)}）。</p>
        <div class="field">
          <label for="${service}-setting-time">自动${isWb ? '领取' : '签到'}时间（HH:MM）</label>
          <input id="${service}-setting-time" class="setting-time" name="scheduleTime" type="text" inputmode="numeric" maxlength="5" value="${esc(time)}" placeholder="${isWb ? '09:05' : '10:08'}">
        </div>
        <div class="preset-row">
          <span class="label">常用</span>
          ${isWb
            ? `<button class="chip" type="button" data-action="preset-time" data-time="09:00">09:00</button>
               <button class="chip" type="button" data-action="preset-time" data-time="09:05">09:05</button>
               <button class="chip" type="button" data-action="preset-time" data-time="10:00">10:00</button>`
            : `<button class="chip" type="button" data-action="preset-time" data-time="10:05">10:05</button>
               <button class="chip" type="button" data-action="preset-time" data-time="10:08">10:08</button>
               <button class="chip" type="button" data-action="preset-time" data-time="10:30">10:30</button>`}
        </div>
        <div class="note-box">${nextRun ? `下次自动${isWb ? '领取' : '签到'}：${esc(fmtTime(nextRun))}。` : ''}修改保存后立即生效，无需重启服务。</div>
      </div>`;
    let body;
    if (isWb) {
      body = `<section class="settings-grid">${timeCard}</section>`;
    } else {
      const notify = ov.notify || { enabled: false, type: 'serverchan', fields: {} };
      const notifyType = NOTIFY_FIELDS[notify.type] ? notify.type : 'serverchan';
      state.settingsNotifyType = notifyType;
      const fields = notify.fields || {};
      const notifyFields = ['sendKey', 'webhook', 'botToken', 'chatId'].map((key) => {
        const meta = fields[key] || { set: false };
        const placeholder = meta.set ? '已配置，留空保持不变' : (FIELD_PLACEHOLDER[key] || '');
        const type = key === 'chatId' ? 'text' : 'password';
        return `<div class="field notify-field" data-field="${key}">
          <label for="${service}-notify-${key}">${FIELD_LABELS[key]}</label>
          <input id="${service}-notify-${key}" class="notify-input" data-field="${key}" name="${key}" type="${type}" autocomplete="off" placeholder="${esc(placeholder)}">
        </div>`;
      }).join('');
      const typeButtons = NOTIFY_TYPES.map(([key, label]) =>
        `<button class="chip ${state.settingsNotifyType === key ? 'is-active' : ''}" type="button" data-action="notify-type" data-type="${key}" aria-pressed="${state.settingsNotifyType === key}">${label}</button>`
      ).join('');
      body = `<section class="settings-grid">
        ${timeCard}
        <div class="card">
          <div class="setting-row">
            <h2>通知推送</h2>
            <span class="switch-wrap">
              <button class="switch notify-enabled" type="button" role="switch" aria-checked="${notify.enabled ? 'true' : 'false'}" aria-label="启用通知推送"></button>
              <span>启用</span>
            </span>
          </div>
          <p class="muted">签到完成后推送到所选渠道，失败不影响签到。</p>
          <p class="subcard-title">推送渠道</p>
          <div class="chip-row">${typeButtons}</div>
          <div class="form-stack notify-fields">${notifyFields}</div>
        </div>
        <details class="card span-2 collapsible-card" id="${service}-password-details" ${state.passwordOpen ? 'open' : ''}>
          <summary><h2>管理员密码</h2></summary>
          <p class="muted">修改后所有已登录会话会立即失效，需要新密码重新登录。</p>
          <form class="inline-form password-form" novalidate>
            <div class="field"><label for="${service}-pw-current">当前密码</label><input id="${service}-pw-current" class="pw-current" type="password" autocomplete="current-password" required></div>
            <div class="field"><label for="${service}-pw-new">新密码</label><input id="${service}-pw-new" class="pw-new" type="password" autocomplete="new-password" placeholder="至少 8 位" required></div>
            <div class="field"><label for="${service}-pw-confirm">确认新密码</label><input id="${service}-pw-confirm" class="pw-confirm" type="password" autocomplete="new-password" required></div>
            <button class="btn btn-outline" type="submit">修改密码</button>
          </form>
        </details>
      </section>`;
    }
    el.innerHTML = `${body}
      <div class="save-bar">
        <span class="save-hint settings-hint">修改后点击保存写入 config.json</span>
        <button class="btn btn-ink" type="button" data-action="save-settings">保存设置</button>
      </div>`;
    state.settingsDirty = false;
    if (!isWb) updateNotifyVisibility(service);
  }

  function renderRecords(ov, service) {
    const isWb = service === 'workbuddy';
    const el = $(`#view-${service}-records`);
    if (!el) return;
    const runs = ov.runs || [];
    el.innerHTML = `
      <section class="card">
        <div class="section-head">
          <h2>最近运行</h2>
          <button class="btn btn-soft btn-sm" type="button" data-action="refresh-records">刷新</button>
        </div>
        ${runs.length ? `<div class="run-list">${runs.map((r) => runItemHTML(r, service)).join('')}</div>` : emptyStateHTML('还没有运行记录', `点击右上角「${isWb ? '领取积分' : '一键签到'}」开始第一次${isWb ? '领取' : '签到'}`)}
      </section>
      <details class="card logs-card" id="${service}-logs-details" ${state.logsOpen ? 'open' : ''}>
        <summary><span>服务器日志</span><span class="section-hint mono logs-file"></span></summary>
        <div class="logs-toolbar"><button class="btn btn-ghost btn-sm" type="button" data-action="refresh-logs">刷新日志</button></div>
        <pre class="logs-pre">加载中…</pre>
      </details>`;
  }

  async function loadLogs(service) {
    const root = $(`#view-${service}-records`);
    if (!root) return;
    const pre = $('.logs-pre', root);
    const fileEl = $('.logs-file', root);
    if (!pre) return;
    try {
      const data = await api('/api/logs');
      if (fileEl) fileEl.textContent = data.file || '';
      pre.textContent = data.lines && data.lines.length ? data.lines.join('\n') : '暂无日志内容';
      pre.scrollTop = pre.scrollHeight;
    } catch (err) {
      pre.textContent = `日志加载失败：${err.message || '未知错误'}`;
    }
  }

  function setSettingsHint(service, text, tone) {
    const root = $(`#view-${service}-settings`);
    if (!root) return;
    const el = $('.settings-hint', root);
    if (!el) return;
    el.textContent = text;
    el.className = 'save-hint settings-hint' + (tone ? ` is-${tone}` : '');
  }

  /* ---------------- modal ---------------- */

  function openModal(html) {
    const root = $('#modal-root');
    if (!root) return;
    root.innerHTML = html;
    root.hidden = false;
    const focusEl = root.querySelector('input:not([type="hidden"]), button, select, textarea');
    if (focusEl) setTimeout(() => focusEl.focus(), 30);
  }

  function closeModal() {
    stopDeviceFlow();
    const root = $('#modal-root');
    if (!root) return;
    root.hidden = true;
    root.innerHTML = '';
  }

  function accountFormHTML(mode, acc, service) {
    const isEdit = mode === 'edit';
    const isWb = service === 'workbuddy';
    const data = acc || {
      index: '',
      name: '',
      enabled: true,
      tokenMasked: '',
      machineId: '',
      machineCode: '',
      machineType: '',
      hasMachineToken: false,
      uid: '',
      domain: '',
      hasRefreshToken: false,
    };
    const wbFields = `
      <div class="field">
        <label for="f-wb-token">Access Token</label>
        <input id="f-wb-token" name="accessToken" type="password" autocomplete="new-password" placeholder="${isEdit ? esc('留空保持不变（当前 ' + (data.tokenMasked || '未设置') + '）') : 'eyJ...'}" ${isEdit ? '' : 'required'}>
      </div>
      <div class="field">
        <label for="f-wb-refresh">Refresh Token（可选）</label>
        <input id="f-wb-refresh" name="refreshToken" type="password" autocomplete="new-password" placeholder="${isEdit && data.hasRefreshToken ? '已配置，留空保持不变' : '用于 accessToken 过期时自动续期'}">
      </div>
      <div class="grid-2">
        <div class="field"><label for="f-wb-uid">UID（可选）</label><input id="f-wb-uid" name="uid" type="text" class="mono" value="${esc(data.uid || '')}"></div>
        <div class="field"><label for="f-wb-domain">Domain（可选）</label><input id="f-wb-domain" name="domain" type="text" class="mono" value="${esc(data.domain || '')}"></div>
      </div>`;
    const qoderFields = `
      <div class="field">
        <label for="f-token">Token</label>
        <input id="f-token" name="token" type="password" autocomplete="new-password" placeholder="${isEdit ? esc('留空保持不变（当前 ' + (data.tokenMasked || '未设置') + '）') : 'dt-...'}" ${isEdit ? '' : 'required'}>
      </div>
      <p class="field-hint">${isEdit ? '仅在需要更换凭证时填写新的 Token。' : 'Token 以 dt- 开头，可由 Qoder 客户端或浏览器登录获取。'}</p>
      <p class="subcard-title">设备指纹（可选）</p>
      <div class="grid-2">
        <div class="field"><label for="f-machineId">machineId</label><input id="f-machineId" name="machineId" type="text" class="mono" value="${esc(data.machineId || '')}"></div>
        <div class="field"><label for="f-machineCode">machineCode</label><input id="f-machineCode" name="machineCode" type="text" class="mono" value="${esc(data.machineCode || '')}"></div>
        <div class="field"><label for="f-machineToken">machineToken</label><input id="f-machineToken" name="machineToken" type="password" autocomplete="new-password" placeholder="${data.hasMachineToken ? '已配置，留空保持不变' : '可选'}"></div>
        <div class="field"><label for="f-machineType">machineType</label><input id="f-machineType" name="machineType" type="text" class="mono" value="${esc(data.machineType || '')}"></div>
      </div>`;
    const title = isWb
      ? (isEdit ? '编辑 WorkBuddy 账号' : '添加 WorkBuddy 账号')
      : (isEdit ? '编辑账号' : '手动添加账号');
    return `<div class="modal-card" role="dialog" aria-modal="true" aria-labelledby="modal-title">
      <div class="modal-head">
        <h2 id="modal-title">${title}</h2>
        <button class="icon-btn" type="button" data-action="close-modal" aria-label="关闭"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M6 6l12 12M18 6L6 18"/></svg></button>
      </div>
      <div class="modal-body">
        <form id="account-form" class="form-stack" data-mode="${isEdit ? 'edit' : 'add'}" data-index="${isEdit ? esc(data.index) : ''}" data-service="${service}" novalidate>
          <div class="field">
            <label for="f-name">备注名</label>
            <input id="f-name" name="name" type="text" value="${esc(data.name)}" placeholder="${isWb ? '例如：WB账号A' : '例如：账号A'}" required>
          </div>
          ${isWb ? wbFields : qoderFields}
          <label class="check-row"><input type="checkbox" id="f-enabled" ${data.enabled ? 'checked' : ''}> 启用此账号</label>
          <div class="modal-actions">
            <button class="btn btn-ghost" type="button" data-action="close-modal">取消</button>
            <button class="btn btn-ink" type="submit">${isEdit ? '保存修改' : '添加账号'}</button>
          </div>
        </form>
      </div>
    </div>`;
  }

  function openAccountModal(mode, index) {
    const service = viewService();
    let acc = null;
    if (mode === 'edit') {
      const ov = state.overviews[service];
      acc = ((ov && ov.accounts) || []).find((a) => a.index === index);
      if (!acc) return;
    }
    state.modalService = service;
    openModal(accountFormHTML(mode, acc, service));
  }

  async function submitAccountForm(form) {
    const mode = form.dataset.mode;
    const index = form.dataset.index;
    const service = form.dataset.service || state.modalService || 'qoder';
    const isWb = service === 'workbuddy';
    const name = $('#f-name', form).value.trim();
    const enabled = $('#f-enabled', form).checked;
    if (!name) { toast('请填写备注名', 'error'); $('#f-name', form).focus(); return; }
    let body;
    if (isWb) {
      const accessToken = $('#f-wb-token', form).value.trim();
      if (mode === 'add' && !accessToken) { toast('请填写 Access Token', 'error'); $('#f-wb-token', form).focus(); return; }
      body = {
        name,
        enabled,
        accessToken,
        refreshToken: $('#f-wb-refresh', form).value.trim(),
        uid: $('#f-wb-uid', form).value.trim(),
        domain: $('#f-wb-domain', form).value.trim(),
      };
    } else {
      const token = $('#f-token', form).value.trim();
      if (mode === 'add' && !token) { toast('请填写 Token', 'error'); $('#f-token', form).focus(); return; }
      body = {
        name,
        enabled,
        token,
        machineId: $('#f-machineId', form).value.trim(),
        machineCode: $('#f-machineCode', form).value.trim(),
        machineToken: $('#f-machineToken', form).value.trim(),
        machineType: $('#f-machineType', form).value.trim(),
      };
    }
    const btn = form.querySelector('button[type="submit"]');
    if (btn) btn.disabled = true;
    const base = apiBase(service);
    try {
      if (mode === 'add') await api(`${base}/accounts`, { method: 'POST', body });
      else await api(`${base}/accounts/${encodeURIComponent(index)}`, { method: 'PUT', body });
      closeModal();
      toast(mode === 'add' ? '账号已添加' : '账号已更新', 'success');
      await loadOverview();
      refreshBalances(service, true);
    } catch (err) {
      toast(err.message || '保存失败', 'error');
      if (btn) btn.disabled = false;
    }
  }

  /* ---------------- device login flow ---------------- */

  function stopDeviceFlow() {
    if (state.device) {
      clearTimeout(state.device.timer);
      state.device = null;
    }
    state.deviceName = '';
  }

  function openDeviceModal(service) {
    stopDeviceFlow();
    const targetService = service || viewService();
    const isWb = targetService === 'workbuddy';
    state.modalService = targetService;
    const title = isWb ? '浏览器登录 WorkBuddy 账号' : '浏览器登录新账号';
    const placeholder = isWb ? '留空则使用 WorkBuddy 账号名' : '留空则使用 Qoder 账号名';
    const muted = isWb
      ? '生成登录链接后，在打开的页面完成 WorkBuddy 登录，控制台会自动保存账号凭证。'
      : '生成登录链接后，在打开的页面完成短信、扫码或账号登录，控制台会自动保存账号凭证。';
    const hint = isWb
      ? '链接约 30 分钟内有效。登录确认后账号会自动写入配置。'
      : '链接约 5 分钟内有效。登录确认后账号会自动写入配置。';
    openModal(`<div class="modal-card" role="dialog" aria-modal="true" aria-labelledby="modal-title">
      <div class="modal-head">
        <h2 id="modal-title">${title}</h2>
        <button class="icon-btn" type="button" data-action="close-modal" aria-label="关闭"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M6 6l12 12M18 6L6 18"/></svg></button>
      </div>
      <div class="modal-body">
        <form id="device-form" class="form-stack" data-service="${targetService}" novalidate>
          <div class="field">
            <label for="device-name">账号备注名（可选）</label>
            <input id="device-name" name="name" type="text" placeholder="${placeholder}">
          </div>
          <p class="muted">${muted}</p>
          <div class="modal-actions">
            <button class="btn btn-ghost" type="button" data-action="close-modal">取消</button>
            <button class="btn btn-ink" type="submit">生成登录链接</button>
          </div>
        </form>
        <div id="device-result" hidden>
          <div class="field">
            <label for="device-url">登录链接</label>
            <div class="link-row">
              <input id="device-url" type="text" readonly>
              <button class="btn btn-soft btn-sm" type="button" data-action="copy-device-url">复制链接</button>
              <button class="btn btn-outline btn-sm" type="button" data-action="open-device-url">打开页面</button>
            </div>
          </div>
          <div id="device-status" class="status-box" role="status" aria-live="polite"></div>
          <p class="field-hint">${hint}</p>
          <div class="modal-actions">
            <button class="btn btn-ghost" type="button" data-action="close-modal">稍后完成</button>
            <button class="btn btn-outline" type="button" data-action="retry-device" id="device-retry" hidden>重新生成链接</button>
          </div>
        </div>
      </div>
    </div>`);
  }

  function setDeviceStatus(text, kind) {
    const box = $('#device-status');
    if (!box) return;
    box.classList.remove('is-error', 'is-success');
    if (kind === 'error') box.classList.add('is-error');
    if (kind === 'success') box.classList.add('is-success');
    box.textContent = '';
    const icon = document.createElement('span');
    icon.setAttribute('aria-hidden', 'true');
    icon.className = kind === 'pending' ? 'mini-spinner' : 'mini-dot';
    const label = document.createElement('span');
    label.textContent = text;
    box.append(icon, label);
  }

  function showDeviceRetry(message) {
    if (state.device) clearTimeout(state.device.timer);
    setDeviceStatus(message, 'error');
    const retry = $('#device-retry');
    if (retry) retry.hidden = false;
    const urlInput = $('#device-url');
    if (urlInput) urlInput.value = '';
  }

  function pollDeviceFlow() {
    const d = state.device;
    if (!d) return;
    clearTimeout(d.timer);
    d.timer = setTimeout(async () => {
      if (!state.device || state.device.id !== d.id) return;
      try {
        const res = await api(`${apiBase(d.service)}/device/status?id=${encodeURIComponent(d.id)}`);
        if (!state.device || state.device.id !== d.id) return;
        if (res.status === 'pending') {
          setDeviceStatus('等待在浏览器中完成登录…', 'pending');
          pollDeviceFlow();
        } else if (res.status === 'done') {
          setDeviceStatus(`登录成功，账号已保存：${res.name || ''}`, 'success');
          const retry = $('#device-retry');
          if (retry) retry.hidden = true;
          state.device = null;
          toast(`账号已添加：${res.name || ''}`, 'success');
          await loadOverview();
        } else if (res.status === 'expired') {
          showDeviceRetry('登录链接已过期，请重新生成。');
        } else {
          showDeviceRetry(res.message || '登录失败，请重试。');
        }
      } catch (err) {
        if (err.status === 401) return;
        if (!state.device || state.device.id !== d.id) return;
        setDeviceStatus('网络波动，正在重试…', 'pending');
        pollDeviceFlow();
      }
    }, 1500);
  }

  async function startDeviceFlow(name, service) {
    stopDeviceFlow();
    const targetService = service || state.modalService || viewService();
    state.deviceName = name || '';
    const form = $('#device-form');
    const result = $('#device-result');
    const submit = form ? form.querySelector('button[type="submit"]') : null;
    if (submit) submit.disabled = true;
    try {
      const data = await api(`${apiBase(targetService)}/device/start`, { method: 'POST', body: { name: state.deviceName } });
      const d = { id: data.id, url: data.url, name: state.deviceName, service: targetService, timer: null };
      state.device = d;
      if (form) form.hidden = true;
      if (result) result.hidden = false;
      const urlInput = $('#device-url');
      if (urlInput) urlInput.value = data.url;
      const retry = $('#device-retry');
      if (retry) retry.hidden = true;
      setDeviceStatus('等待在浏览器中完成登录…', 'pending');
      pollDeviceFlow();
    } catch (err) {
      if (submit) submit.disabled = false;
      toast(err.message || '无法生成登录链接', 'error');
    }
  }

  async function copyDeviceURL() {
    const input = $('#device-url');
    if (!input || !input.value) return;
    try {
      if (navigator.clipboard && window.isSecureContext) {
        await navigator.clipboard.writeText(input.value);
      } else {
        input.focus();
        input.select();
        const ok = document.execCommand('copy');
        if (!ok) throw new Error('copy failed');
      }
      toast('登录链接已复制', 'success');
    } catch (_err) {
      input.focus();
      input.select();
      toast('复制失败，请手动复制', 'error');
    }
  }

  function openDeviceURL() {
    const input = $('#device-url');
    if (input && input.value) window.open(input.value, '_blank', 'noopener');
  }

  /* ---------------- actions ---------------- */

  async function toggleAccount(service, index, enabled, btn) {
    if (btn) btn.disabled = true;
    try {
      await api(`${apiBase(service)}/accounts/${index}`, { method: 'PUT', body: { enabled } });
      toast(enabled ? '账号已启用' : '账号已停用', 'success');
      await loadOverview();
    } catch (err) {
      toast(err.message || '操作失败', 'error');
      if (btn) btn.disabled = false;
    }
  }

  async function deleteAccount(service, index) {
    const ov = state.overviews[service];
    const acc = ((ov && ov.accounts) || []).find((a) => a.index === index);
    if (!acc) return;
    if (!window.confirm(`确定删除账号「${acc.name}」吗？此操作会从 config.json 移除该账号。`)) return;
    try {
      await api(`${apiBase(service)}/accounts/${index}`, { method: 'DELETE' });
      toast('账号已删除', 'success');
      await loadOverview();
    } catch (err) {
      toast(err.message || '删除失败', 'error');
    }
  }

  async function startCheckin() {
    const service = viewService();
    const btn = $('#checkin-btn');
    const ov = state.overviews[service];
    if (!ov || (ov.checkin && ov.checkin.running)) return;
    if (btn) btn.disabled = true;
    const isWb = service === 'workbuddy';
    try {
      await api(`${apiBase(service)}/checkin`, { method: 'POST', body: {} });
      toast(isWb ? '已开始领取积分' : '已开始签到', 'info');
      await loadOverview(true);
    } catch (err) {
      if (err.status === 409) {
        toast(err.message || '签到正在进行中', 'info');
        await loadOverview(true);
      } else {
        toast(err.message || '无法启动签到', 'error');
        if (btn) btn.disabled = false;
      }
    }
  }

  async function saveSettings(service, btn) {
    const root = $(`#view-${service}-settings`);
    if (!root) return;
    const isWb = service === 'workbuddy';
    const timeInput = $('.setting-time', root);
    const time = timeInput ? timeInput.value.trim() : '';
    if (!/^([01]?\d|2[0-3]):[0-5]\d$/.test(time)) {
      setSettingsHint(service, '时间格式应为 HH:MM，例如 ' + (isWb ? '09:05' : '10:08'), 'error');
      if (timeInput) timeInput.focus();
      return;
    }
    const body = { scheduleTime: time };
    if (!isWb) {
      const enabledBtn = $('.notify-enabled', root);
      const enabled = enabledBtn ? enabledBtn.getAttribute('aria-checked') === 'true' : false;
      const notify = { enabled, type: state.settingsNotifyType };
      ['sendKey', 'webhook', 'botToken', 'chatId'].forEach((key) => {
        const input = $(`.notify-input[data-field="${key}"]`, root);
        notify[key] = input ? input.value.trim() : '';
      });
      body.notify = notify;
    }
    if (btn) btn.disabled = true;
    try {
      await api(`${apiBase(service)}/settings`, { method: 'PUT', body });
      state.settingsDirty = false;
      setSettingsHint(service, '已保存', 'success');
      toast('设置已保存', 'success');
      await loadOverview();
    } catch (err) {
      setSettingsHint(service, err.message || '保存失败', 'error');
      toast(err.message || '保存失败', 'error');
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  async function submitPasswordForm(form) {
    const current = ($('.pw-current', form) || {}).value ? $('.pw-current', form).value : '';
    const next = ($('.pw-new', form) || {}).value ? $('.pw-new', form).value : '';
    const confirmValue = ($('.pw-confirm', form) || {}).value ? $('.pw-confirm', form).value : '';
    if (!current || !next) { toast('请填写当前密码和新密码', 'error'); return; }
    if (next.length < 8) { toast('新密码至少需要 8 位', 'error'); return; }
    if (next !== confirmValue) { toast('两次输入的新密码不一致', 'error'); return; }
    const btn = form.querySelector('button[type="submit"]');
    if (btn) btn.disabled = true;
    try {
      await api('/api/password', { method: 'POST', body: { currentPassword: current, newPassword: next } });
      toast('密码已更新，请重新登录', 'success');
      setTimeout(showLogin, 450);
    } catch (err) {
      toast(err.message || '修改失败', 'error');
      if (btn) btn.disabled = false;
    }
  }

  /* ---------------- auth ---------------- */

  function showLoginError(message) {
    const el = $('#login-error');
    if (!el) return;
    el.textContent = message;
    el.hidden = false;
  }

  function showLogin() {
    state.authenticated = false;
    state.overviews = { qoder: null, workbuddy: null };
    clearTimeout(state.pollTimer);
    stopDeviceFlow();
    closeModal();
    const app = $('#app-view');
    const login = $('#login-view');
    if (app) app.hidden = true;
    if (login) login.hidden = false;
    const err = $('#login-error');
    if (err) err.hidden = true;
    const pw = $('#login-password');
    if (pw) { pw.value = ''; pw.type = 'password'; setTimeout(() => pw.focus(), 40); }
    const toggle = $('#login-toggle-pw');
    if (toggle) { toggle.textContent = '显示'; toggle.setAttribute('aria-label', '显示密码'); }
    document.title = '登录 · 签到控制台';
  }

  async function submitLogin() {
    const input = $('#login-password');
    const btn = $('#login-submit');
    const errEl = $('#login-error');
    if (!input) return;
    const password = input.value;
    if (!password) { showLoginError('请输入管理员密码'); input.focus(); return; }
    if (errEl) errEl.hidden = true;
    const oldText = btn ? btn.textContent : '';
    if (btn) { btn.disabled = true; btn.textContent = '登录中…'; }
    try {
      await api('/api/login', { method: 'POST', body: { password }, noRedirect: true });
      input.value = '';
      await showApp();
    } catch (err) {
      showLoginError(err.message || '登录失败');
      input.select();
    } finally {
      if (btn) { btn.disabled = false; btn.textContent = oldText; }
    }
  }

  async function showApp() {
    state.authenticated = true;
    const login = $('#login-view');
    const app = $('#app-view');
    if (login) login.hidden = true;
    if (app) app.hidden = false;
    const hashView = (location.hash || '').replace('#', '');
    state.view = VIEW_META[hashView] ? hashView : 'qoder-overview';
    await loadOverview(false);
    applyView();
  }

  /* ---------------- events ---------------- */

  function bindEvents() {
    document.addEventListener('submit', (event) => {
      const form = event.target;
      if (form.id === 'login-form') {
        event.preventDefault();
        submitLogin();
      } else if (form.id === 'account-form') {
        event.preventDefault();
        submitAccountForm(form);
      } else if (form.id === 'device-form') {
        event.preventDefault();
        const nameInput = $('#device-name', form);
        startDeviceFlow(nameInput ? nameInput.value.trim() : '', form.dataset.service || state.modalService || viewService());
      } else if (form.classList && form.classList.contains('password-form')) {
        event.preventDefault();
        submitPasswordForm(form);
      }
    });

    document.addEventListener('click', async (event) => {
      const target = event.target.closest('[data-action], [data-view]');
      if (target && target.classList.contains('notify-enabled')) {
        const next = target.getAttribute('aria-checked') === 'true' ? 'false' : 'true';
        target.setAttribute('aria-checked', next);
        state.settingsDirty = true;
        setSettingsHint(viewService(), '有未保存的修改', '');
        return;
      }
      if (!target) return;
      if (target.dataset.view && target.classList.contains('nav-item')) {
        switchView(target.dataset.view);
        return;
      }
      const action = target.dataset.action;
      if (!action) return;
      const service = viewService();
      switch (action) {
        case 'close-modal':
          closeModal();
          break;
        case 'toggle-account':
          await toggleAccount(service, Number(target.dataset.index), target.dataset.enabled !== 'true', target);
          break;
        case 'edit-account':
          openAccountModal('edit', Number(target.dataset.index));
          break;
        case 'delete-account':
          await deleteAccount(service, Number(target.dataset.index));
          break;
        case 'add-account':
          openAccountModal('add');
          break;
        case 'device-login':
          openDeviceModal(service);
          break;
        case 'copy-device-url':
          await copyDeviceURL();
          break;
        case 'open-device-url':
          openDeviceURL();
          break;
        case 'retry-device':
          await startDeviceFlow(state.deviceName || '', state.modalService || service);
          break;
        case 'preset-time': {
          const viewEl = target.closest('.view');
          const input = viewEl ? $('.setting-time', viewEl) : null;
          if (input) {
            input.value = target.dataset.time || '';
            state.settingsDirty = true;
            setSettingsHint(service, '有未保存的修改', '');
          }
          break;
        }
        case 'notify-type':
          if (NOTIFY_FIELDS[target.dataset.type]) {
            state.settingsNotifyType = target.dataset.type;
            updateNotifyVisibility(service);
            state.settingsDirty = true;
            setSettingsHint(service, '有未保存的修改', '');
          }
          break;
        case 'save-settings':
          await saveSettings(service, target);
          break;
        case 'refresh-balances':
          await refreshBalances(service, true);
          break;
        case 'refresh-records':
          await loadOverview(true);
          break;
        case 'refresh-logs':
          loadLogs(service);
          break;
        case 'goto-accounts':
          switchView(`${service}-accounts`);
          break;
        case 'goto-records':
          switchView(`${service}-records`);
          break;
        default:
          break;
      }
    });

    document.addEventListener('input', (event) => {
      const viewEl = event.target.closest ? event.target.closest('.view') : null;
      if (viewEl && viewEl.id.endsWith('-settings')) {
        const service = viewEl.id.replace('view-', '').replace('-settings', '');
        state.settingsDirty = true;
        setSettingsHint(service, '有未保存的修改', '');
      }
    });

    const loginToggle = $('#login-toggle-pw');
    if (loginToggle) {
      loginToggle.addEventListener('click', () => {
        const input = $('#login-password');
        if (!input) return;
        const show = input.type === 'password';
        input.type = show ? 'text' : 'password';
        loginToggle.textContent = show ? '隐藏' : '显示';
        loginToggle.setAttribute('aria-label', show ? '隐藏密码' : '显示密码');
      });
    }

    const themeBtn = $('#theme-btn');
    if (themeBtn) {
      themeBtn.addEventListener('click', () => {
        const next = currentTheme() === 'dark' ? 'light' : 'dark';
        try { localStorage.setItem(THEME_KEY, next); } catch (_err) { /* ignore */ }
        applyTheme(next);
      });
    }

    const logoutBtn = $('#logout-btn');
    if (logoutBtn) {
      logoutBtn.addEventListener('click', async () => {
        try { await api('/api/logout', { method: 'POST', body: {}, noRedirect: true }); } catch (_err) { /* ignore */ }
        showLogin();
        toast('已退出登录', 'info');
      });
    }

    const checkinBtn = $('#checkin-btn');
    if (checkinBtn) {
      checkinBtn.addEventListener('click', () => { startCheckin(); });
    }

    const modalRoot = $('#modal-root');
    if (modalRoot) {
      modalRoot.addEventListener('click', (event) => {
        if (event.target === modalRoot) closeModal();
      });
    }

    document.addEventListener('keydown', (event) => {
      if (event.key === 'Escape' && modalRoot && !modalRoot.hidden) closeModal();
    });

    document.addEventListener('toggle', (event) => {
      const id = (event.target && event.target.id) || '';
      if (id.endsWith('-logs-details')) state.logsOpen = event.target.open;
      if (id.endsWith('-password-details')) state.passwordOpen = event.target.open;
    }, true);

    document.addEventListener('visibilitychange', () => {
      if (!document.hidden && state.authenticated) loadOverview(true);
    });
  }

  async function init() {
    initTheme();
    bindEvents();
    try {
      const session = await api('/api/session', { noRedirect: true });
      if (session && session.authenticated) {
        await showApp();
      } else {
        showLogin();
      }
    } catch (_err) {
      showLogin();
    }
  }

  init();
})();
