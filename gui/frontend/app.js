"use strict";

const byID = (id) => document.getElementById(id);
const form = byID("probe-form");
const parameters = byID("parameters");
const family = byID("family");
const region = byID("region");
const regionStatus = byID("region-status");
const retry = byID("retry-regions");
const start = byID("start");
const cancel = byID("cancel");
const progress = byID("progress");
const status = byID("status");
const exportButton = byID("export");
const filter = byID("result-filter");
const empty = byID("empty");
const table = byID("table-wrap");
const message = byID("report-message");
const scope = byID("report-scope");

let app;
let report = null;
let running = false;
let regionRequest = 0;

function reportMessage(text, isError = false) {
  message.textContent = text;
  message.classList.toggle("error", isError);
  message.hidden = !text;
}

async function loadRegions() {
  const request = ++regionRequest;
  region.replaceChildren(new Option("所有区域", ""));
  region.disabled = true;
  start.disabled = true;
  retry.hidden = true;
  regionStatus.textContent = "正在获取区域…";
  regionStatus.removeAttribute("title");
  status.textContent = "正在获取 AWS 区域";
  try {
    const regions = await app.ListRegions(family.value);
    if (request !== regionRequest) return;
    for (const name of regions) region.add(new Option(name, name));
    regionStatus.textContent = `${regions.length} 个区域可用`;
    status.textContent = "就绪";
    region.disabled = false;
    start.disabled = false;
  } catch (error) {
    if (request !== regionRequest) return;
    regionStatus.textContent = "区域列表获取失败";
    regionStatus.title = String(error);
    retry.hidden = false;
    status.textContent = String(error);
  }
}

function latency(nanoseconds) {
  if (nanoseconds == null) return "—";
  const ms = nanoseconds / 1e6;
  return `${ms.toFixed(ms < 1 ? 3 : 1)} ms`;
}

function detailCell(row, label, detail, className) {
  const cell = row.insertCell();
  const title = document.createElement("span");
  title.className = className;
  title.textContent = label;
  cell.append(title);
  if (detail) {
    const subline = document.createElement("span");
    subline.className = className === "address" ? "prefix address" : "reason";
    subline.textContent = detail;
    cell.append(subline);
  }
}

function renderRows() {
  const body = byID("table-body");
  body.replaceChildren();
  if (!report) return;
  const rows = report.results.filter((entry) =>
    filter.value === "all" || entry.reachable === (filter.value === "reachable")
  );
  const fragment = document.createDocumentFragment();
  for (const entry of rows) {
    const row = document.createElement("tr");
    row.insertCell().textContent = entry.region;
    detailCell(row, entry.address, entry.prefix, "address");
    const avg = row.insertCell();
    avg.className = "numeric";
    avg.textContent = latency(entry.stats?.rtt_ns?.avg);
    const loss = row.insertCell();
    loss.className = "numeric";
    const percent = entry.stats?.packet_loss_pct;
    loss.textContent = percent == null ? "—" : `${Number(percent.toFixed(1))}%`;
    detailCell(row, entry.reachable ? "可达" : "失败", entry.reason, entry.reachable ? "reachable" : "unreachable");
    fragment.append(row);
  }
  body.append(fragment);
  table.scrollTop = 0;
  table.hidden = rows.length === 0;
  empty.hidden = rows.length > 0;
  empty.querySelector("p").textContent = "当前筛选没有匹配结果";
}

function setReport(value) {
  report = value;
  filter.value = "all";
  filter.disabled = !report;
  exportButton.disabled = !report;
  byID("tested").textContent = report?.tested_targets ?? "—";
  byID("reachable").textContent = report?.reachable_targets ?? "—";
  byID("fastest").textContent = latency(report?.results.find((entry) => entry.reachable)?.stats?.rtt_ns?.avg);
  if (report) {
    renderRows();
  } else {
    byID("table-body").replaceChildren();
    table.hidden = true;
    empty.hidden = false;
  }
}

function collectSettings() {
  return {
    family: family.value,
    region: region.value,
    count: byID("count").valueAsNumber,
    timeout_ms: Math.round(byID("timeout").valueAsNumber * 1000),
    interval_ms: byID("interval").valueAsNumber,
    parallel: byID("parallel").valueAsNumber,
    privileged: byID("privileged").checked,
  };
}

form.addEventListener("submit", async (event) => {
  event.preventDefault();
  if (running || start.disabled) return;
  const settings = collectSettings();
  running = true;
  setReport(null);
  reportMessage("");
  scope.textContent = `${settings.family.toUpperCase()} · ${settings.region || "所有区域"}`;
  scope.hidden = false;
  parameters.disabled = true;
  start.hidden = true;
  cancel.hidden = false;
  cancel.disabled = false;
  progress.hidden = false;
  progress.removeAttribute("value");
  empty.querySelector("p").textContent = "正在载入 AWS 测试目标…";
  status.textContent = "正在载入 AWS 测试目标";
  try {
    const result = await app.Run(settings);
    if (result) {
      setReport(result);
      status.textContent = `探测完成 · ${result.reachable_targets} / ${result.tested_targets} 个目标可达`;
      if (result.reachable_targets === 0) {
        reportMessage("本次没有可达目标。失败原因见结果表。");
      }
    } else {
      status.textContent = "探测已停止";
      empty.querySelector("p").textContent = "可重新开始探测";
    }
  } catch (error) {
    reportMessage(String(error), true);
    status.textContent = "探测失败";
    empty.querySelector("p").textContent = "可重新开始探测";
  } finally {
    running = false;
    parameters.disabled = false;
    start.hidden = false;
    cancel.hidden = true;
    progress.hidden = true;
  }
});

cancel.addEventListener("click", async () => {
  cancel.disabled = true;
  status.textContent = "正在停止探测…";
  try {
    await app.Cancel();
  } catch (error) {
    if (!running) return;
    cancel.disabled = false;
    reportMessage(String(error), true);
  }
});

exportButton.addEventListener("click", async () => {
  exportButton.disabled = true;
  try {
    const path = await app.Export();
    if (path) status.textContent = `已导出至 ${path}`;
  } catch (error) {
    reportMessage(String(error), true);
  } finally {
    exportButton.disabled = !report;
  }
});

filter.addEventListener("change", renderRows);
retry.addEventListener("click", loadRegions);
family.addEventListener("change", loadRegions);

async function setup() {
  try {
    app = window.go.main.App;
    window.runtime.EventsOn("probe:progress", (completed, total) => {
      if (!running || cancel.disabled) return;
      progress.max = Math.max(total, 1);
      progress.value = completed;
      empty.querySelector("p").textContent = "正在测量 ICMP 往返延迟";
      status.textContent = `正在探测 · ${completed} / ${total}`;
    });
    const settings = await app.Defaults();
    family.value = settings.family;
    byID("count").value = settings.count;
    byID("timeout").value = settings.timeout_ms / 1000;
    byID("interval").value = settings.interval_ms;
    byID("parallel").value = settings.parallel;
    byID("privileged").checked = settings.privileged;
    parameters.disabled = false;
    status.textContent = "就绪";
    await app.Ready();
    await loadRegions();
  } catch (error) {
    status.textContent = "无法连接桌面后端";
    reportMessage(String(error), true);
    window.runtime?.LogError?.(String(error));
  }
}

setup();
