let statsData, statsRequest = 0, statsDays = 365, statsSort = "rate";

async function loadStats() {
  const request = ++statsRequest;
  try {
    const data = await api("/api/monitor?view=stats");
    if (request !== statsRequest) return;
    statsData = data;
    renderStats();
  } catch (error) {
    if (request === statsRequest) $("tab-stats").textContent = "统计加载失败，请刷新重试。" + error.message;
  }
}

const statMoney = cents => "¥" + (cents / 100).toLocaleString("zh-CN", {
  minimumFractionDigits: 2, maximumFractionDigits: 2
});
const chinaDay = seconds => new Date((seconds + 28800) * 1000).toISOString().slice(0, 10);

let trendMetric = "Market";
const trendLabels = { Market: "市价", Change: "浮动盈亏", Cost: "购入价", Rate: "参考日租" };
const dayMillis = 86400000;

function trendSeries(points, today, field, days) {
  const start = days ? Date.parse(today) - (days - 1) * dayMillis : -Infinity;
  const series = points.filter(p => Date.parse(p.Date) >= start && p.Date <= today &&
    Number.isFinite(p[field]) && (field !== "Rate" || (p.Quoted === p.Leases && p.Leases > 0)))
    .map(p => ({ date: p.Date, time: Date.parse(p.Date), value: p[field], count: p.Count }));
  if (!series.length) return series;
  const values = series.map(p => p.value);
  const low = Math.min(...values), high = Math.max(...values);
  const first = series[0].time, span = series.at(-1).time - first;
  for (const p of series) {
    p.x = span ? 10 + 580 * (p.time - first) / span : 300;
    p.y = high === low ? 90 : 160 - 140 * (p.value - low) / (high - low);
  }
  return series;
}

function trendPanel(series) {
  const fields = Object.entries(trendLabels).map(([key,label]) =>
    `<button data-metric="${key}" aria-pressed="${trendMetric === key}">${label}</button>`).join("");
  const ranges = [[30,"30天"],[90,"90天"],[180,"半年"],[365,"1年"],[0,"全部"]].map(([days,label]) =>
    `<button data-days="${days}" aria-pressed="${statsDays === days}">${label}</button>`).join("");
  const controls = `<div class="stat-head"><div>${fields}</div><div>${ranges}</div></div>`;
  if (!series.length) return `<article>${controls}<small>所选时段暂无完整记录</small></article>`;
  const first = series[0], last = series.at(-1);
  const note = trendMetric === "Rate" ? "普通在租订单短租挂牌价合计，不含白玩订单。" :
    "包含已出租饰品，持有件数变化也会影响曲线。";
  const value = `<div class="trend-readout"><span id="trend-date">${last.date}</span><strong id="trend-value">${priceMoney(last.value)}</strong></div>`;
  if (series.length === 1) return `<article>${controls}${value}
    <small>已记录 1 天，第二个有数据的日期起显示曲线。</small><small>${note}</small></article>`;
  const delta = last.value - first.value;
  const change = (delta > 0 ? "+" : "") + priceMoney(delta);
  const pct = first.value > 0 && trendMetric !== "Change" ? " (" + (delta / first.value * 100).toFixed(2) + "%)" : "";
  const gap = i => i > 0 && series[i].time - series[i-1].time > dayMillis;
  const path = series.map((p,i) => (i === 0 || gap(i) ? "M" : "L") + p.x + "," + p.y).join(" ");
  const dots = series.map((p,i) => i===0 || i===series.length-1 || gap(i) || gap(i+1)
    ? `<circle cx="${p.x}" cy="${p.y}" r="3"/>` : "").join("");
  const values = series.map(p => p.value);
  return `<article>${controls}<div class="stat-head">${value}
    <span class="${changeTone(delta)}">区间变化 ${change}${pct}</span></div>
    <svg id="trend-plot" viewBox="0 0 600 180" preserveAspectRatio="none" role="img" aria-label="${trendLabels[trendMetric]}，${series.length} 天记录">
      <path d="M10 20H590M10 90H590M10 160H590" stroke="var(--outline)" opacity=".4"/>
      <path d="${path}" stroke="var(--primary)" stroke-width="2.5" vector-effect="non-scaling-stroke" fill="none"/>
      ${dots}<line id="trend-guide" x1="590" x2="590" y1="0" y2="180" stroke="var(--primary)" stroke-dasharray="4 4"/>
      <circle id="trend-dot" cx="${last.x}" cy="${last.y}" r="5"/>
    </svg>
    <div class="trend-axis"><span>${first.date}</span><span>${series.length} 天记录</span><span>${last.date}</span></div>
    <small>最低 ${priceMoney(Math.min(...values))}　最高 ${priceMoney(Math.max(...values))}</small>
    <small>${note}断线表示缺少记录。</small></article>`;
}

function bindTrend(root, series) {
  const plot = root.querySelector("#trend-plot");
  if (!plot) return;
  function inspect(event) {
    const bounds = plot.getBoundingClientRect();
    const x = (event.clientX - bounds.left) * 600 / bounds.width;
    const p = series.reduce((a,b) => Math.abs(a.x-x) < Math.abs(b.x-x) ? a : b);
    $("trend-date").textContent = p.date + (trendMetric !== "Rate" && p.count != null ? " · " + p.count + " 件" : "");
    $("trend-value").textContent = priceMoney(p.value);
    for (const key of ["x1","x2"]) $("trend-guide").setAttribute(key,p.x);
    $("trend-dot").setAttribute("cx",p.x);
    $("trend-dot").setAttribute("cy",p.y);
  }
  plot.onpointerdown = plot.onpointermove = inspect;
}

let priceSort = "Market";
const priceMoney = value => value == null ? "—" : (value < 0 ? "−" : "") + statMoney(Math.abs(value));
const changeTone = value => value < 0 ? "down" : value > 0 ? "up" : "";

function priceSummary(prices) {
  if (!prices) return "<article>悠悠涨跌数据暂不可用，请稍后重新同步。</article>";
  const { Market, Cost, Change, Own, Rented, Range } = prices;
  const percent = Range != null ? (Range / 100).toFixed(2) + "%" : Cost > 0 && Change != null ? (Change * 100 / Cost).toFixed(2) + "%" : "—";
  return `<article class="prices-summary">
    <div class="stat-head"><h3>悠悠涨跌 · ${Own + Rented} 件</h3><small>库存 ${Own} 件 · 出租 ${Rented} 件（含白玩、归还中）</small></div>
    <div class="price-totals">
      <div>总市价<strong>${priceMoney(Market)}</strong></div>
      <div>浮动盈亏<strong class="${changeTone(Change)}">${priceMoney(Change)}</strong><small class="${changeTone(Change)}">${percent}</small></div>
      <div>购入价<strong>${priceMoney(Cost)}</strong></div>
    </div></article>`;
}

function priceList(items) {
  if (!items?.length) return "";
  const rows = [...items].sort((a,b) => {
    const x = a[priceSort], y = b[priceSort];
    if (x == null || y == null) return (x == null) - (y == null);
    return priceSort === "Change" ? x - y : y - x;
  });
  const columns = [["Market","市价最高"],["Change","亏损最多"],["Rent","租金最高"]];
  return `<article class="price-detail"><div class="stat-head"><h3>饰品涨跌</h3>
    <div>${columns.map(([key,label]) => `<button data-price="${key}" aria-pressed="${priceSort===key}">${label}</button>`).join("")}</div></div>
    <div class="stat-list"><div class="price-row price-labels"><span>饰品 / 平均购入价</span><span>租金</span><span>市场单价</span><span>单件涨跌</span></div>
    ${rows.map(item => `<div class="price-row"><span>${esc(item.Name)} ×${item.Own + item.Rented}<small>库存 ${item.Own} · 出租 ${item.Rented} · 均价 ${priceMoney(item.Cost)}</small></span>
      <span>${priceMoney(item.Rent)}</span><span>${priceMoney(item.Market)}</span><span class="${changeTone(item.Change)}">${priceMoney(item.Change)}</span></div>`).join("")}
    </div></article>`;
}

function renderStats() {
  const { Current: p, Prices, Stamp, Message, Trend, Orders, Sales } = statsData;
  const root = $("tab-stats");
  const now = Date.now() / 1000, today = chinaDay(now);
  const orders = Orders || [], sales = Sales || [];
  const timestamp = Stamp ? new Date(Stamp * 1000).toLocaleString("zh-CN", { timeZone: "Asia/Shanghai", hour12: false }) : "";
  const header = `<div class="stat-head"><h2>长期趋势</h2><small>${esc(Message)} · ${timestamp} 北京时间</small></div>`;
  if (!Stamp || !Trend?.length) {
    root.innerHTML = header + "<article>等待首次完整同步。可前往概览，点击「立即同步悠悠数据」。</article>";
    return;
  }
  const trend = trendSeries(Trend, today, trendMetric, statsDays);
  const opened = new Set([...root.querySelectorAll("details[open]")].map(el => el.id));
  const amount = (n, count) => count ? statMoney(n) : "—";
  const salesCents = sales.map(r => /^¥[\d]+\.\d{2}$/.test(r.money) ? Math.round(Number(r.money.slice(1))*100) : null);
  const total = salesCents.reduce((a,b) => a + (b ?? 0), 0);
  const cards = [
    ["参考日租", amount(p.Rate,p.Quoted), `${p.Quoted} / ${p.Leases} 笔有短租报价`],
    ["30 天估算", amount(p.Rate*30,p.Quoted), "按当前日租持续出租"],
    ["租赁中", p.Leases + " 笔", `另有 ${p.Free} 笔白玩中`]
  ];
  const dated = orders.filter(o => o.expiry > 0);
  const upcoming = dated.filter(o => o.expiry > now);
  const buckets = [["今天",0,0],["明天",1,1],["第 3–7 天",2,6],["第 8–30 天",7,29],["更晚",30,Infinity]];
  const bars = buckets.map(([label,low,high]) => {
    const count = upcoming.filter(o => {
      const day = (Date.parse(chinaDay(o.expiry))-Date.parse(today))/86400000;
      return day >= low && day <= high;
    }).length;
    return `<div class="due-row">${label}<span><i style="width:${100*count/(upcoming.length||1)}%"></i></span><b>${count}</b></div>`;
  }).join("");
  const sorted = [...orders].sort((a,b) => statsSort === "rate"
    ? (b.daily_cents ?? -1) - (a.daily_cents ?? -1)
    : (a.expiry || Infinity) - (b.expiry || Infinity));
  root.innerHTML = header + `
    ${Message === "同步完成" ? "" : "<p>当前同步未完成，部分指标可能仍为上次数据。</p>"}
    ${priceSummary(Prices)}
    ${trendPanel(trend)}
    ${Prices?.Items?.length ? `<details id="movement" ${opened.has("movement")?"open":""}><summary>饰品涨跌 · ${Prices.Items.length} 组</summary>${priceList(Prices.Items)}</details>` : ""}
    <details id="rentals" ${opened.has("rentals")?"open":""}><summary>租赁与出售 · 参考日租 ${amount(p.Rate,p.Quoted)}</summary>
    <div class="stat-grid">${cards.map(([label,value,note]) =>
      `<article>${label}<strong>${value}</strong><small>${note}</small></article>`).join("")}</div>
    <small>参考日租为普通在租订单的短租挂牌价合计，不含白玩订单，实际结算以平台为准。</small>
    <div class="stat-pair"><article><h3>租赁到期分布</h3>${bars}
      <small>未提供日期 ${orders.length-dated.length} 笔 · 已过到期时间 ${dated.length-upcoming.length} 笔</small></article>
    <article><h3>近期出售成交额</h3><strong>${amount(total,salesCents.filter(v=>v!==null).length)}</strong>
      <small>当前同步的 ${sales.length} 笔已完成订单 · 最多 20 笔</small>
      ${sales.slice().sort((a,b)=>b.note.localeCompare(a.note)).slice(0,3).map(r =>
        `<div class="stat-sale"><span>${esc(r.name)}</span>${esc(r.money)}</div>`).join("")}</article></div>
    <article><div class="stat-head"><h3>在租明细 · ${orders.length} 笔</h3>
      <div><button data-sort="rate" aria-pressed="${statsSort==="rate"}">日租最高</button><button data-sort="expiry" aria-pressed="${statsSort==="expiry"}">最早到期</button></div></div>
      <div class="stat-list">${sorted.map(r => `<div class="stat-order"><div>${esc(r.name)}
        <small>${esc(r.status)} · ${esc(r.note.split(" · ")[0])} · ${r.expiry ? chinaDay(r.expiry)+" 到期" : "暂无到期日"}</small></div>
        <b>${r.daily_cents == null ? "—" : statMoney(r.daily_cents)+"/天"}</b></div>`).join("") || "暂无在租订单"}</div>
      <small>明细列出短租挂牌价，含白玩订单。</small></article></details>`;
  bindTrend(root, trend);
  root.querySelectorAll("button").forEach(button => button.onclick = () => {
    if (button.dataset.metric) trendMetric = button.dataset.metric;
    if (button.dataset.days) statsDays = Number(button.dataset.days);
    if (button.dataset.price) priceSort = button.dataset.price;
    if (button.dataset.sort) statsSort = button.dataset.sort;
    renderStats();
  });
}
