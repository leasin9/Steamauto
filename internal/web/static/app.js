const $ = id => document.getElementById(id);
let currentUUState = { sessionID: "", mode: "" };

const TAB_TITLES = {
  overview: "概览",
  stats: "统计",
  accounts: "配置",
  devices: "授权",
  logs: "日志",
};

/* ==========================================================================
   Interactive Color Rhythm, Spring Ripples & Sliding Segmented Thumbs
   ========================================================================== */
let pulseTimer = null;
function morphAuroraLayout(anchorX = 0.5) {
  const root = document.documentElement.style;
  const rand = (min, max) => min + Math.random() * (max - min);
  // Shift the primary blob near the interaction point, scatter the other two organically
  const b1x = Math.max(-5, Math.min(52, anchorX * 58 + rand(-14, 14)));
  const b2x = rand(18, 56);
  const b3x = rand(38, 72);
  root.setProperty("--b1-x", `${b1x.toFixed(1)}%`);
  root.setProperty("--b2-x", `${b2x.toFixed(1)}%`);
  root.setProperty("--b3-x", `${b3x.toFixed(1)}%`);
  root.setProperty("--b1-w", `${rand(42, 66).toFixed(1)}%`);
  root.setProperty("--b2-w", `${rand(38, 62).toFixed(1)}%`);
  root.setProperty("--b3-w", `${rand(34, 58).toFixed(1)}%`);
  root.setProperty("--b1-h", `${Math.round(rand(290, 460))}px`);
  root.setProperty("--b2-h", `${Math.round(rand(300, 480))}px`);
  root.setProperty("--b3-h", `${Math.round(rand(260, 430))}px`);
  root.setProperty("--aurora-scale", rand(0.95, 1.14).toFixed(2));
  root.setProperty("--aurora-rot", `${rand(-5, 5).toFixed(1)}deg`);
}

function triggerColorPulse(xRatio = 0.5) {
  morphAuroraLayout(xRatio);
  document.body.classList.remove("is-pulsing");
  void document.body.offsetWidth;
  document.body.classList.add("is-pulsing");
  clearTimeout(pulseTimer);
  pulseTimer = setTimeout(() => document.body.classList.remove("is-pulsing"), 820);
}
morphAuroraLayout(0.45);

// Spawn Material Design radial ripple from pointer coordinates
document.addEventListener("pointerdown", e => {
  const target = e.target.closest(".btn, .gemini-chip, .md-group-item, .dock-item, .switch-row, .switch-inline, .file-drop");
  if (!target) return;
  target.classList.add("ripple-host");
  const rect = target.getBoundingClientRect();
  const size = Math.max(rect.width, rect.height) * 0.9;
  const ripple = document.createElement("span");
  ripple.className = "md-ripple";
  ripple.style.width = ripple.style.height = `${size}px`;
  ripple.style.left = `${e.clientX - rect.left - size / 2}px`;
  ripple.style.top = `${e.clientY - rect.top - size / 2}px`;
  target.appendChild(ripple);
  setTimeout(() => ripple.remove(), 600);

  // Subtle color rhythm pulse aligned to pointer X
  if (target.matches(".btn.primary, .gemini-chip, .dock-item, .switch-row, .switch-inline")) {
    triggerColorPulse(e.clientX / Math.max(window.innerWidth, 1));
  }
});

// Mobile Safari can ignore the viewport scale limits.
document.addEventListener("gesturestart", e => {
  if (window.matchMedia("(pointer: coarse)").matches) e.preventDefault();
}, { passive: false });

// Lift bottom Gemini glow when typing in any input/search pill (like frame_06)
document.addEventListener("focusin", e => {
  if (e.target.matches("input, textarea, select")) {
    document.body.classList.add("is-focused");
  }
});
document.addEventListener("focusout", () => {
  setTimeout(() => {
    const a = document.activeElement;
    if (!a || !a.matches("input, textarea, select")) {
      document.body.classList.remove("is-focused");
    }
  }, 60);
});

// Trigger color pulse when toggling any MD3 Switch
document.addEventListener("change", e => {
  if (e.target.matches('.md-switch input[type="checkbox"]')) {
    const rect = e.target.getBoundingClientRect();
    triggerColorPulse((rect.left + rect.width / 2) / Math.max(window.innerWidth, 1));
  }
});

// Spring-sliding pill thumb for all .seg-control groups
function syncSegThumb(container, animate = true) {
  if (!container) return;
  let thumb = container.querySelector(".seg-thumb");
  if (!thumb) {
    thumb = document.createElement("div");
    thumb.className = "seg-thumb";
    container.prepend(thumb);
  }
  const active = container.querySelector("button.active");
  if (!active || active.offsetWidth === 0) {
    thumb.style.opacity = "0";
    return;
  }
  if (!animate) thumb.style.transition = "none";
  thumb.style.opacity = "1";
  thumb.style.width = `${active.offsetWidth}px`;
  thumb.style.transform = `translateX(${active.offsetLeft}px)`;
  if (!animate) {
    void thumb.offsetWidth;
    thumb.style.transition = "";
  }
}

function syncAllSegThumbs(animate = false) {
  document.querySelectorAll(".seg-control").forEach(el => syncSegThumb(el, animate));
}
window.addEventListener("resize", () => syncAllSegThumbs(false));

/* ==========================================================================
   Theme Management (Default: Gemini OLED Black, Toggleable to MD3 Light)
   ========================================================================== */
function applyTheme(theme) {
  const t = theme === "light" ? "light" : "dark";
  document.documentElement.setAttribute("data-theme", t);
  localStorage.setItem("steamauto_theme", t);
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) meta.setAttribute("content", t === "light" ? "#f0f4f9" : "#000000");
  const btn = $("btnThemeToggle");
  if (btn) btn.textContent = t === "dark" ? "浅色" : "深色";
}

function toggleTheme() {
  const cur = document.documentElement.getAttribute("data-theme") || "dark";
  applyTheme(cur === "dark" ? "light" : "dark");
  triggerColorPulse(0.85);
}

applyTheme(localStorage.getItem("steamauto_theme") || "dark");

/* ==========================================================================
   Helpers & API
   ========================================================================== */
function toast(msg) {
  const el = $("toast");
  el.textContent = msg;
  el.hidden = false;
  el.style.animation = "none";
  void el.offsetWidth;
  el.style.animation = "";
  clearTimeout(el._t);
  el._t = setTimeout(() => { el.hidden = true; }, 3200);
}

function setSyncing(active) {
  document.body.classList.toggle("is-syncing", !!active);
  const btn = $("btnRefreshTop");
  if (btn) btn.textContent = active ? "同步中..." : "刷新";
}

async function api(path, opts = {}) {
  const res = await fetch(path, {
    headers: { "Content-Type": "application/json" },
    ...opts,
  });
  if (res.status === 403) location.replace("/");
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
  return data;
}

function fmtTime(ts) {
  if (!ts) return "—";
  const d = new Date(ts * 1000);
  const pad = n => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function esc(s) {
  return String(s ?? "").replace(/[&<>"']/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
}

/* ==========================================================================
   Adaptive Navigation + Dynamic Mood Color Shift
   ========================================================================== */
function switchTab(tab, targetId) {
  const entering = $(`tab-${tab}`).hidden;
  document.body.setAttribute("data-mood", tab);
  triggerColorPulse(0.5);
  document.querySelectorAll('[data-nav-group="main"] button').forEach(b => {
    b.classList.toggle("active", b.dataset.tab === tab);
  });
  Object.keys(TAB_TITLES).forEach(t => {
    $(`tab-${t}`).hidden = t !== tab;
  });
  const titleEl = $("topbarPageTitle");
  if (titleEl) titleEl.textContent = TAB_TITLES[tab] || "概览";
  if (tab === "accounts" && entering) loadConfig().catch(e => toast("配置加载失败：" + e.message));
  if (tab === "stats") loadStats();
  if (tab === "devices") loadDevices();
  if (tab === "logs") loadLogs().catch(() => {});
  requestAnimationFrame(() => syncAllSegThumbs(false));
  if (targetId) $(targetId).scrollIntoView({ behavior: "smooth" });
  else window.scrollTo({ top: 0, behavior: "smooth" });
}

document.querySelectorAll('[data-nav-group="main"] button').forEach(btn => {
  btn.onclick = () => switchTab(btn.dataset.tab);
});

/* ==========================================================================
   Status & Monitor Rendering
   ========================================================================== */
async function loadStatus() {
  const data = await api("/api/status");

  const st = data.steam || {};
  const stBadge = $("steamBadge");
  const stLoginBadge = $("steamLoginBadge");
  stBadge.textContent = stLoginBadge.textContent = st.logged_in ? "已登录" : "未登录";
  stBadge.className = stLoginBadge.className = `badge ${st.logged_in ? "ok" : "err"}`;
  $("railSteamDot").className = `status-dot ${st.logged_in ? "ok" : "err"}`;
  const mStDot = $("mobileSteamDot");
  if (mStDot) mStDot.className = `status-dot ${st.logged_in ? "ok" : "err"}`;
  $("steamSummary").innerHTML = st.logged_in
    ? `<b>${esc(st.username)}</b> · <code>${esc(st.steam_id)}</code><br>令牌过期 ${fmtTime(st.access_token_exp)}${st.guard_code ? ` · <span class="guard-code">${esc(st.guard_code)}</span>` : ""}`
    : (st.last_error ? `登录失败：${esc(st.last_error)}` : "尚未登录 Steam，请前往「配置」登录。");

  const uu = data.uu || {};
  const uuBadge = $("uuBadge");
  const uuLoginBadge = $("uuLoginBadge");
  uuBadge.textContent = uuLoginBadge.textContent = uu.logged_in ? "已登录" : "未登录";
  uuBadge.className = uuLoginBadge.className = `badge ${uu.logged_in ? "ok" : "err"}`;
  $("railUUDot").className = `status-dot ${uu.logged_in ? "ok" : "err"}`;
  const mUUDot = $("mobileUUDot");
  if (mUUDot) mUUDot.className = `status-dot ${uu.logged_in ? "ok" : "err"}`;
  $("uuSummary").innerHTML = uu.logged_in
    ? `<b>${esc(uu.nickname)}</b> · ID <code>${esc(uu.user_id)}</code>`
    : (uu.last_error ? `状态异常：${esc(uu.last_error)}` : "尚未登录悠悠有品，请前往「配置」登录。");

  const runningCount = (data.workers || []).filter(w => w.running).length;
  const heroEl = $("heroGreeting");
  if (heroEl) {
    if (st.logged_in && uu.logged_in) {
      heroEl.textContent = `${uu.nickname || st.username}，${runningCount} 项任务运行中`;
    } else if (st.logged_in || uu.logged_in) {
      heroEl.textContent = "部分账号已连接";
    } else {
      heroEl.textContent = "你好，欢迎使用 Steamauto";
    }
  }

  $("workerList").innerHTML = (data.workers || []).map(w => `
    <div class="md-group-item">
      <div class="item-main">
        <div class="item-title">${esc(w.label)}</div>
        <div class="item-meta">${w.last_error ? `错误: ${esc(w.last_error)}` : (w.last_run_at ? `最近执行 ${fmtTime(w.last_run_at)}` : "等待执行")}</div>
      </div>
      <div class="item-right">
        <span class="badge ${w.running ? "ok" : (w.enabled ? "warn" : "")}">
          <span class="status-dot ${w.running ? "ok" : (w.enabled ? "warn" : "")}"></span>
          ${w.running ? "运行中" : (w.enabled ? "待登录" : "已关闭")}
        </span>
      </div>
    </div>
  `).join("") || `<div class="empty-state">暂无后台任务</div>`;
}

async function loadMonitor() {
  renderMonitor(await api("/api/monitor?view=summary"));
}

function renderMonitor({ sync_stamp, sync_message, counts }) {
  $("syncStateText").textContent = sync_stamp
    ? `${fmtTime(sync_stamp)} · ${sync_message}`
    : (sync_message || "等待首次同步");

  let total = 0;
  document.querySelectorAll(".portfolio-bar [data-state]").forEach(segment => {
    const state = segment.dataset.state;
    const count = counts?.[state];
    segment.style.flexGrow = count ?? 0;
    document.querySelector(`.portfolio-legend [data-state="${state}"] strong`).textContent = count ?? "—";
    total += count ?? 0;
  });
  $("portfolioTotal").textContent = counts ? `共 ${total} 件` : "";
}

async function triggerSync() {
  setSyncing(true);
  try {
    toast("正在同步悠悠有品数据...");
    const { monitor } = await api("/api/monitor/sync?view=summary", { method: "POST" });
    renderMonitor(monitor);
    toast("同步完成");
  } catch (e) {
    toast("同步失败: " + e.message);
  } finally {
    setTimeout(() => setSyncing(false), 600);
  }
}

/* ==========================================================================
   Steam Login Actions
   ========================================================================== */
function switchSteamLoginMode(mode) {
  const wrap = $("steamLoginTabs");
  wrap.querySelectorAll("button").forEach(b => b.classList.toggle("active", b.dataset.mode === mode));
  syncSegThumb(wrap, true);
  triggerColorPulse(0.4);
  $("steam-mode-mafile").hidden = mode !== "mafile";
  $("steam-mode-manual").hidden = mode !== "manual";
}

function handleMaFileUpload(event) {
  const file = event.target.files && event.target.files[0];
  if (!file) return;
  const lbl = $("maFileSelectedLabel");
  if (lbl) lbl.textContent = `已选择: ${file.name}`;
  const reader = new FileReader();
  reader.onload = () => {
    $("st_mafile_text").value = String(reader.result || "");
    previewMaFile();
  };
  reader.readAsText(file);
}

function previewMaFile() {
  const raw = ($("st_mafile_text").value || "").trim();
  const box = $("st_mafile_preview");
  if (!raw) {
    box.hidden = true;
    return;
  }
  try {
    const obj = JSON.parse(raw);
    const acc = obj.account_name || "";
    if (acc) $("st_mf_username").value = acc;
    const hasShared = !!obj.shared_secret;
    const hasIdentity = !!obj.identity_secret;
    const hasSession = !!(obj.Session && (obj.Session.RefreshToken || obj.Session.AccessToken));
    const dev = obj.device_id || "未指定（将自动派生）";
    box.hidden = false;
    box.textContent = `解析成功 · 账号: ${acc || "未包含"} | shared_secret: ${hasShared ? "已包含" : "缺失"} | identity_secret: ${hasIdentity ? "已包含" : "缺失"} | device_id: ${dev} | Session 令牌: ${hasSession ? "已包含（可免密尝试）" : "无（需填密码）"}`;
  } catch {
    box.hidden = false;
    box.textContent = "JSON 格式无效，请检查 maFile 文件内容";
  }
}

async function loginSteamMaFile() {
  const mafile = ($("st_mafile_text").value || "").trim();
  if (!mafile) return toast("请先选择或粘贴 maFile 内容");
  setSyncing(true);
  try {
    toast("正在使用 maFile 登录 Steam，请稍候...");
    await api("/api/steam/login", {
      method: "POST",
      body: JSON.stringify({
        mafile,
        steam_username: $("st_mf_username").value.trim(),
        steam_password: $("st_mf_password").value,
      }),
    });
    $("st_mf_password").value = "";
    $("st_mafile_text").value = "";
    $("st_mafile_file").value = "";
    $("st_mafile_preview").hidden = true;
    toast("Steam 登录成功！");
    await loadStatus();
  } catch (e) {
    toast("Steam 登录失败: " + e.message);
  } finally {
    setSyncing(false);
  }
}

async function loginSteam() {
  setSyncing(true);
  try {
    toast("正在登录 Steam，请稍候...");
    await api("/api/steam/login", {
      method: "POST",
      body: JSON.stringify({
        steam_username: $("st_username").value.trim(),
        steam_password: $("st_password").value,
        shared_secret: $("st_shared").value.trim(),
        identity_secret: $("st_identity").value.trim(),
      }),
    });
    $("st_password").value = "";
    $("st_shared").value = "";
    $("st_identity").value = "";
    toast("Steam 登录成功！");
    await loadStatus();
  } catch (e) {
    toast("Steam 登录失败: " + e.message);
  } finally {
    setSyncing(false);
  }
}

async function refreshSteam() {
  setSyncing(true);
  try {
    await api("/api/steam/refresh", { method: "POST" });
    toast("Steam 会话刷新成功");
    await loadStatus();
  } catch (e) {
    toast("刷新失败: " + e.message);
  } finally {
    setSyncing(false);
  }
}

async function logoutSteam() {
  await api("/api/steam/logout", { method: "POST" });
  toast("已退出 Steam 登录");
  await loadStatus();
}

/* ==========================================================================
   UU Login Actions
   ========================================================================== */
function switchUULoginMode(mode) {
  const wrap = $("uuLoginTabs");
  wrap.querySelectorAll("button").forEach(b => b.classList.toggle("active", b.dataset.mode === mode));
  syncSegThumb(wrap, true);
  triggerColorPulse(0.6);
  $("uu-mode-sms").hidden = mode !== "sms";
  $("uu-mode-token").hidden = mode !== "token";
}

async function startUUSMS() {
  const phone = $("uu_phone").value.trim();
  if (!phone) return toast("请输入手机号");
  try {
    toast("正在发送验证码...");
    const res = await api("/api/uu/sms/start", { method: "POST", body: JSON.stringify({ phone }) });
    currentUUState = { sessionID: res.session_id, mode: res.mode };
    $("uu_sms_step2").hidden = false;
    if (res.mode === "sms_up") {
      $("uu_sms_code_row").hidden = true;
      $("uu_sms_tip").textContent = `需要上行短信验证：请用本机编辑短信内容「${res.sms_up_content}」发送到号码「${res.sms_up_number}」，发送完成后点击下方按钮登录。`;
      $("uu_sms_submit_btn").textContent = "我已发送短信，完成登录";
    } else {
      $("uu_sms_code_row").hidden = false;
      $("uu_sms_tip").textContent = res.message || "验证码已发送，请查收短信";
      $("uu_sms_submit_btn").textContent = "提交验证码并登录";
    }
  } catch (e) {
    toast("发送失败: " + e.message);
  }
}

async function completeUUSMS() {
  const phone = $("uu_phone").value.trim();
  const code = currentUUState.mode === "sms_up" ? "" : $("uu_code").value.trim();
  try {
    toast("正在验证悠悠有品登录...");
    await api("/api/uu/sms/complete", {
      method: "POST",
      body: JSON.stringify({ phone, code, session_id: currentUUState.sessionID }),
    });
    $("uu_sms_step2").hidden = true;
    $("uu_code").value = "";
    toast("悠悠有品登录成功！");
    await loadStatus();
  } catch (e) {
    toast("登录失败: " + e.message);
  }
}

async function loginUUToken() {
  try {
    await api("/api/uu/token", {
      method: "POST",
      body: JSON.stringify({
        token: $("uu_token").value.trim(),
        device_token: $("uu_dev_token").value.trim(),
      }),
    });
    $("uu_token").value = "";
    toast("悠悠有品 Token 登录成功！");
    await loadStatus();
  } catch (e) {
    toast("Token 登录失败: " + e.message);
  }
}

async function logoutUU() {
  await api("/api/uu/logout", { method: "POST" });
  toast("已退出悠悠有品登录");
  await loadStatus();
}

/* ==========================================================================
   Config Load / Save
   ========================================================================== */
function splitCSV(s) {
  return String(s || "").split(/[,，\n]/).map(x => x.trim()).filter(Boolean);
}

async function loadConfig() {
  const res = await api("/api/config");
  const c = res.config;
  $("st_username").value = c.steam.steam_username || "";
  $("st_password").placeholder = res.has_steam_password ? "已保存（留空保持不变）" : "Steam 登录密码";
  $("st_shared").placeholder = res.has_steam_shared_secret ? "已保存（留空保持不变）" : "令牌 shared_secret";
  $("st_identity").placeholder = res.has_steam_identity_secret ? "已保存（留空保持不变）" : "令牌 identity_secret";

  $("cfg_uu_accept_enable").checked = c.uu_auto_accept.enable;
  $("cfg_uu_accept_interval").value = c.uu_auto_accept.interval;

  $("cfg_uu_lease_enable").checked = c.uu_auto_lease.enable;
  $("cfg_uu_lease_days").value = c.uu_auto_lease.lease_max_days;
  $("cfg_uu_lease_filter_price").value = c.uu_auto_lease.filter_price;
  $("cfg_uu_lease_run_time").value = c.uu_auto_lease.run_time;
  $("cfg_uu_lease_zerocd_time").value = c.uu_auto_lease.zero_cd_run_time;
  $("cfg_uu_lease_interval").value = c.uu_auto_lease.interval;
  $("cfg_uu_lease_comp").value = c.uu_auto_lease.compensation_type;
  $("cfg_uu_lease_ratio").value = c.uu_auto_lease.fix_lease_ratio;
  $("cfg_uu_lease_fix_ratio").checked = c.uu_auto_lease.enable_fix_lease_ratio;
  $("cfg_uu_lease_filter_name").value = (c.uu_auto_lease.filter_name || []).join(", ");

  $("cfg_uu_sell_enable").checked = c.uu_auto_sell.enable;
  $("cfg_uu_sell_run_time").value = c.uu_auto_sell.run_time;
  $("cfg_uu_sell_interval").value = c.uu_auto_sell.interval;
  $("cfg_uu_sell_max_price").value = c.uu_auto_sell.max_on_sale_price;
  $("cfg_uu_sell_tp_ratio").value = c.uu_auto_sell.take_profit_ratio;
  $("cfg_uu_sell_adj_th").value = c.uu_auto_sell.price_adjustment_threshold;
  $("cfg_uu_sell_tp").checked = c.uu_auto_sell.take_profit;
  $("cfg_uu_sell_adj").checked = c.uu_auto_sell.use_price_adjustment;
  $("cfg_uu_sell_names").value = (c.uu_auto_sell.names || []).join(", ");
  $("cfg_uu_sell_blacklist").value = (c.uu_auto_sell.blacklist_words || []).join(", ");

  $("cfg_steam_gift_enable").checked = c.steam_auto_accept.enable;
  $("cfg_steam_gift_interval").value = c.steam_auto_accept.interval;
  $("cfg_sync_enable").checked = c.monitor_sync.enable;
  $("cfg_sync_interval").value = c.monitor_sync.interval;
  $("cfg_log_level").value = c.log_level || "info";

  $("cfg_proxy_enable").checked = c.proxy.enable;
  $("cfg_proxy_uu").checked = c.proxy.apply_to_uu;
  $("cfg_proxy_insecure").checked = c.proxy.ignore_ssl_error;
  $("cfg_proxy_url").value = c.proxy.url || "";

  $("cfg_notify_enable").checked = c.notify.enable;
  $("cfg_notify_steam_info").checked = c.notify.include_steam_info;
  $("cfg_notify_title").value = c.notify.custom_title || "";
  $("cfg_notify_blacklist").value = (c.notify.blacklist_words || []).join(", ");
  $("cfg_notify_feishu").value = c.notify.feishu_webhook || "";
  $("cfg_notify_dingtalk").value = c.notify.dingtalk_webhook || "";
  $("cfg_notify_tg_token").value = c.notify.telegram_bot_token || "";
  $("cfg_notify_tg_chat").value = c.notify.telegram_chat_id || "";
  $("cfg_notify_sc").value = c.notify.serverchan_key || "";
  $("cfg_notify_bark").value = c.notify.bark_url || "";
  $("cfg_notify_webhooks").value = (c.notify.webhook_urls || []).join(", ");
}

async function saveConfig() {
  setSyncing(true);
  try {
    await api("/api/config", {
      method: "PUT",
      body: JSON.stringify({
        uu_auto_accept: {
          enable: $("cfg_uu_accept_enable").checked,
          interval: parseInt($("cfg_uu_accept_interval").value, 10) || 60,
        },
        uu_auto_lease: {
          enable: $("cfg_uu_lease_enable").checked,
          lease_max_days: parseInt($("cfg_uu_lease_days").value, 10) || 60,
          filter_price: parseFloat($("cfg_uu_lease_filter_price").value) || 0,
          run_time: $("cfg_uu_lease_run_time").value.trim() || "17:30",
          zero_cd_run_time: $("cfg_uu_lease_zerocd_time").value.trim() || "23:30",
          interval: parseInt($("cfg_uu_lease_interval").value, 10) || 31,
          compensation_type: parseInt($("cfg_uu_lease_comp").value, 10) || 0,
          enable_fix_lease_ratio: $("cfg_uu_lease_fix_ratio").checked,
          fix_lease_ratio: parseFloat($("cfg_uu_lease_ratio").value) || 0.001,
          filter_name: splitCSV($("cfg_uu_lease_filter_name").value),
        },
        uu_auto_sell: {
          enable: $("cfg_uu_sell_enable").checked,
          run_time: $("cfg_uu_sell_run_time").value.trim() || "15:30",
          interval: parseInt($("cfg_uu_sell_interval").value, 10) || 51,
          max_on_sale_price: parseFloat($("cfg_uu_sell_max_price").value) || 0,
          take_profit: $("cfg_uu_sell_tp").checked,
          take_profit_ratio: parseFloat($("cfg_uu_sell_tp_ratio").value) || 0.1,
          use_price_adjustment: $("cfg_uu_sell_adj").checked,
          price_adjustment_threshold: parseFloat($("cfg_uu_sell_adj_th").value) || 1.0,
          names: splitCSV($("cfg_uu_sell_names").value),
          blacklist_words: splitCSV($("cfg_uu_sell_blacklist").value),
        },
        steam_auto_accept: {
          enable: $("cfg_steam_gift_enable").checked,
          interval: parseInt($("cfg_steam_gift_interval").value, 10) || 300,
        },
        monitor_sync: {
          enable: $("cfg_sync_enable").checked,
          interval: parseInt($("cfg_sync_interval").value, 10) || 600,
        },
        log_level: $("cfg_log_level").value,
        proxy: {
          enable: $("cfg_proxy_enable").checked,
          apply_to_uu: $("cfg_proxy_uu").checked,
          ignore_ssl_error: $("cfg_proxy_insecure").checked,
          url: $("cfg_proxy_url").value.trim(),
        },
        notify: {
          enable: $("cfg_notify_enable").checked,
          include_steam_info: $("cfg_notify_steam_info").checked,
          custom_title: $("cfg_notify_title").value.trim(),
          blacklist_words: splitCSV($("cfg_notify_blacklist").value),
          feishu_webhook: $("cfg_notify_feishu").value.trim(),
          dingtalk_webhook: $("cfg_notify_dingtalk").value.trim(),
          telegram_bot_token: $("cfg_notify_tg_token").value.trim(),
          telegram_chat_id: $("cfg_notify_tg_chat").value.trim(),
          serverchan_key: $("cfg_notify_sc").value.trim(),
          bark_url: $("cfg_notify_bark").value.trim(),
          webhook_urls: splitCSV($("cfg_notify_webhooks").value),
        },
      }),
    });
    toast("配置已保存并热重载");
    await loadStatus();
  } catch (e) {
    toast("保存失败: " + e.message);
  } finally {
    setTimeout(() => setSyncing(false), 500);
  }
}

async function testNotify() {
  try {
    await api("/api/notify/test", { method: "POST" });
    toast("已发送测试通知");
  } catch (e) {
    toast("发送失败: " + e.message);
  }
}

/* ==========================================================================
   Device authorization
   ========================================================================== */
async function loadDevices() {
  const list = $("deviceList");
  try {
    const { devices, current_id } = await api("/api/auth/devices");
    list.innerHTML = devices.map(device => `
      <div class="md-group-item">
        <div class="item-main">
          <div class="item-title">${esc(device.note || "未命名设备")} ${device.id === current_id ? '<span class="badge ok">当前浏览器</span>' : ""}</div>
          <div class="item-meta">${esc(device.id.slice(0, 8))} · 授权于 ${esc(new Date(device.created_at).toLocaleString())}</div>
        </div>
        <div class="item-right"><button class="btn danger sm">撤销授权</button></div>
      </div>
    `).join("");
    list.querySelectorAll("button").forEach((button, i) => {
      button.onclick = () => revokeDevice(devices[i], devices[i].id === current_id);
    });
  } catch (e) {
    list.textContent = "无法加载设备列表，请刷新重试。";
  }
}

async function revokeDevice(device, current) {
  const name = current ? "当前浏览器" : device.note || device.id.slice(0, 8);
  if (!confirm(`撤销「${name}」的授权？再次访问需要新的授权链接。`)) return;
  try {
    await api(`/api/auth/devices?id=${encodeURIComponent(device.id)}`, { method: "DELETE" });
    if (current) return location.replace("/");
    toast("已撤销授权");
    await loadDevices();
  } catch (e) {
    toast("撤销失败：" + e.message);
  }
}

/* ==========================================================================
   Logs & Refresh Loop (Adaptive Structured Log Polling)
   ========================================================================== */
let logPollTimer = null;
function scheduleLogPoll(hasRunning) {
  clearTimeout(logPollTimer);
  const auto = $("logAutoRefresh");
  if (document.hidden || $("tab-logs").hidden || (auto && !auto.checked)) return;
  logPollTimer = setTimeout(() => {
    loadLogs().catch(() => {});
  }, hasRunning ? 1000 : 10000);
}

async function loadLogs() {
  clearTimeout(logPollTimer);
  const level = $("logLevelFilter").value;
  const res = await api(`/api/logs?limit=200&level=${encodeURIComponent(level)}`);
  const items = res.entries || [];
  let hasRunning = false;
  $("logBox").innerHTML = items.map(e => {
    const st = e.status || (e.level === "ERROR" ? "error" : e.level === "WARN" ? "warn" : e.level === "DEBUG" ? "debug" : "ok");
    if (st === "running") hasRunning = true;
    const msgColor = !e.result ? (st === "error" ? "log-res-error" : st === "warn" ? "log-res-warn" : st === "running" ? "log-res-running" : "") : "";
    const resLine = e.result
      ? `<div class="log-res"><span class="log-time">${esc(e.result_time || e.time)}</span><span class="log-res-${esc(st)}">↳ ${esc(e.result)}</span></div>`
      : (st === "running" ? `<div class="log-res"><span class="log-time">...</span><span class="log-res-running">↳ 执行中</span></div>` : "");
    return `<div class="log-item st-${esc(st)}"><div class="log-main"><span class="log-time">${esc(e.time)}</span><span class="log-msg ${msgColor}">${esc(e.message)}</span></div>${resLine}</div>`;
  }).join("") || '<div class="muted">暂无日志</div>';
  scheduleLogPoll(hasRunning);
}

async function refreshAll() {
  setSyncing(true);
  try {
    await Promise.all([loadStatus(), loadMonitor(), $("tab-stats").hidden ? null : loadStats()]);
  } catch (e) {
    toast("刷新失败: " + e.message);
  } finally {
    setTimeout(() => setSyncing(false), 550);
  }
}

refreshAll();
requestAnimationFrame(() => syncAllSegThumbs(false));
if ($("logAutoRefresh")) {
  $("logAutoRefresh").onchange = () => {
    if ($("logAutoRefresh").checked) loadLogs().catch(() => {});
    else clearTimeout(logPollTimer);
  };
}
document.addEventListener("visibilitychange", () => {
  if (!document.hidden && !$("tab-logs").hidden && $("logAutoRefresh") && $("logAutoRefresh").checked) {
    loadLogs().catch(() => {});
  }
});
setInterval(() => {
  if (!document.hidden) {
    loadStatus().catch(() => {});
  }
}, 10000);
