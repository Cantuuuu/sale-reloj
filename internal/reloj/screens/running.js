import { attempt, call, pesos, propose, ready } from "./ui/sale.js";

const find = (selector) => document.querySelector(selector);
const tableList = find("#table-list");
const loading = find("#loading");
const empty = find("#empty");
const retry = find("#retry");
const source = document.body.dataset.chargeSource;
const isTeam = source === "team";
let tables = [];
let readySent = false;
let loaded = false;
let serverOffset = 0;

function timeLabel(minutes) {
  const hours = Math.floor(minutes / 60);
  const remaining = minutes % 60;
  return hours > 0 ? `${hours} h ${String(remaining).padStart(2, "0")} min` : `${minutes} min`;
}

function elapsedMinutes(startedAt) {
  return Math.max(0, Math.floor((Date.now() + serverOffset - Date.parse(startedAt)) / 60_000));
}

function chargePath(table) {
  const installID = new URLSearchParams(location.search).get("install_id") ?? "";
  const route = isTeam ? "team/sessions" : "sessions";
  return `${route}/${table.session_id}/charge?install_id=${encodeURIComponent(installID)}`;
}

function renderTables() {
  tableList.replaceChildren();
  empty.hidden = tables.length > 0;
  for (const table of tables) {
    const item = document.createElement("li");
    item.className = "card stack";
    item.dataset.tableId = table.id;

    const name = document.createElement("strong");
    name.textContent = table.name;
    const time = document.createElement("p");
    time.className = "muted";
    time.dataset.startedAt = table.started_at;
    time.textContent = `Tiempo: ${timeLabel(elapsedMinutes(table.started_at))}`;
    const total = document.createElement("p");
    total.append("Total: ");
    const amount = document.createElement("strong");
    amount.textContent = pesos(table.total_cents);
    total.append(amount);

    const charge = document.createElement("button");
    charge.type = "button";
    charge.className = "primary";
    charge.textContent = `${isTeam ? "Cobrar" : "Pagar"} ${pesos(table.total_cents)}`;
    charge.addEventListener("click", () => attempt(() => propose(chargePath(table), {})));
    item.append(name, time, total, charge);
    tableList.append(item);
  }
  tableList.setAttribute("aria-busy", "false");
  if (tables.length > 0 && !readySent) {
    ready();
    readySent = true;
  }
}

async function loadTables() {
  retry.hidden = true;
  if (!loaded) loading.hidden = false;
  tableList.setAttribute("aria-busy", "true");
  try {
    const installID = new URLSearchParams(location.search).get("install_id");
    const snapshot = await call("GET", `tables?install_id=${encodeURIComponent(installID ?? "")}`);
    serverOffset = Date.parse(snapshot.now) - Date.now();
    tables = snapshot.tables.filter((table) => table.running);
    renderTables();
    loaded = true;
    loading.hidden = true;
  } catch (error) {
    loading.hidden = true;
    retry.hidden = false;
    throw error;
  } finally {
    tableList.setAttribute("aria-busy", "false");
  }
}

function updateClocks() {
  for (const time of tableList.querySelectorAll("[data-started-at]")) {
    time.textContent = `Tiempo: ${timeLabel(elapsedMinutes(time.dataset.startedAt))}`;
  }
}

retry.addEventListener("click", () => attempt(loadTables));

await attempt(loadTables);
setInterval(() => attempt(loadTables), 30_000);
setInterval(updateClocks, 1000);
