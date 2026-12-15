import { attempt, call, pesos, ready, toCents } from "./ui/sale.js";

const find = (selector) => document.querySelector(selector);
const tableForm = find("#table-form");
const rateForm = find("#rate-form");
const tableList = find("#table-list");
const retry = find("#retry");
const rateSaved = find("#rate-saved");
const loading = find("#loading");
const summaryPanel = find("#daily-summary");
const summaryDateLabel = find("#summary-date");
const summaryNext = find("#next-day");
const summarySale = find("#summary-sale");
const summaryCash = find("#summary-cash");
const summarySessions = find("#summary-sessions");
const summaryCancelled = find("#summary-cancelled");
const extraWarning = find("#extra-warning");
const extraPayments = find("#extra-payments");
let tables = [];
let serverOffset = 0;
let summaryDate = "";
let settingsLoaded = false;

function setSettingsBusy(busy) {
  for (const form of [tableForm, rateForm]) {
    form.setAttribute("aria-busy", String(busy));
    for (const control of form.elements) {
      control.disabled = busy || !settingsLoaded;
    }
  }
}

function setRate(rate) {
  rateForm.elements.hour.value = (rate.hour_cents / 100).toFixed(2);
  rateForm.elements.fraction.value = String(rate.fraction_minutes);
  rateForm.elements.tolerance.value = String(rate.tolerance_minutes);
  rateForm.elements.minimum.value = (rate.minimum_cents / 100).toFixed(2);
  rateForm.elements.tolerance.max = String(rate.fraction_minutes - 1);
}

function elapsedLabel(seconds) {
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  return hours > 0
    ? `${hours} h ${String(minutes).padStart(2, "0")} min`
    : `${Math.floor(seconds / 60)} min`;
}

function liveTotal(seconds, rate) {
  const remaining = seconds - rate.tolerance_minutes * 60;
  const duration = rate.fraction_minutes * 60;
  const fractions = Math.max(1, Math.ceil(remaining / duration));
  const perFraction = Math.floor((rate.hour_cents * rate.fraction_minutes + 30) / 60);
  return Math.max(fractions * perFraction, rate.minimum_cents);
}

function actionButton(text, action) {
  const button = document.createElement("button");
  button.type = "button";
  button.textContent = text;
  button.dataset.action = action;
  return button;
}

function dateInMexicoCity(date) {
  const parts = new Intl.DateTimeFormat("en-US", {
    timeZone: "America/Mexico_City",
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).formatToParts(date);
  const part = (type) => parts.find((item) => item.type === type).value;
  return `${part("year")}-${part("month")}-${part("day")}`;
}

function displayDate(date) {
  return new Intl.DateTimeFormat("es-MX", {
    timeZone: "UTC",
    day: "numeric",
    month: "short",
    year: "numeric",
  }).format(new Date(`${date}T12:00:00Z`));
}

function shiftedDate(date, days) {
  const value = new Date(`${date}T00:00:00Z`);
  value.setUTCDate(value.getUTCDate() + days);
  return value.toISOString().slice(0, 10);
}

function renderSummary(summary) {
  summaryDate = summary.date;
  summaryDateLabel.dateTime = summary.date;
  summaryDateLabel.textContent = displayDate(summary.date);
  summaryNext.disabled = summary.date >= dateInMexicoCity(new Date(Date.now() + serverOffset));
  summarySale.dataset.cents = String(summary.sale_cents);
  summarySale.textContent = pesos(summary.sale_cents);
  summaryCash.dataset.cents = String(summary.cash_cents);
  summaryCash.textContent = pesos(summary.cash_cents);
  summarySessions.textContent = String(summary.sessions);
  summaryCancelled.textContent = String(summary.cancelled);
  extraPayments.replaceChildren();
  extraWarning.hidden = summary.extra_payments.length === 0;
  extraPayments.hidden = summary.extra_payments.length === 0;
  for (const payment of summary.extra_payments) {
    const item = document.createElement("li");
    item.className = "card";
    item.textContent = `${payment.table_name} · ${payment.time} · ${pesos(payment.amount_cents)}`;
    extraPayments.append(item);
  }
}

async function refreshSummary(date = summaryDate) {
  summaryPanel.setAttribute("aria-busy", "true");
  try {
    const path = date ? `settings/summary?date=${encodeURIComponent(date)}` : "settings/summary";
    renderSummary(await call("GET", path));
  } finally {
    summaryPanel.setAttribute("aria-busy", "false");
  }
}

function showCancelConfirmation(row, table) {
  const actions = row.querySelector("[data-actions]");
  actions.hidden = true;
  const confirmation = document.createElement("div");
  confirmation.className = "stack";
  confirmation.setAttribute("role", "group");
  confirmation.setAttribute("aria-label", `Confirmar cancelación de ${table.name}`);
  const prompt = document.createElement("p");
  prompt.textContent = `¿Quieres cancelar el reloj de ${table.name}?`;
  const confirm = actionButton("Sí, cancelar reloj", "confirm-cancel");
  const keepRunning = actionButton("Seguir corriendo", "keep-running");
  confirmation.append(prompt, confirm, keepRunning);
  row.append(confirmation);
  confirm.addEventListener("click", () => {
    attempt(async () => {
      await call("POST", `settings/sessions/${table.session_id}/cancel`);
      await refreshTables();
      await refreshSummary(summaryDate);
    });
  });
  keepRunning.addEventListener("click", () => {
    confirmation.remove();
    actions.hidden = false;
  });
}

function showCashConfirmation(row, table) {
  const actions = row.querySelector("[data-actions]");
  actions.hidden = true;
  const confirmation = document.createElement("div");
  confirmation.className = "stack";
  confirmation.dataset.cashConfirmation = "";
  confirmation.setAttribute("role", "group");
  confirmation.setAttribute("aria-label", `Confirmar cierre en efectivo de ${table.name}`);
  const changed = document.createElement("p");
  changed.className = "problem";
  changed.setAttribute("role", "status");
  changed.hidden = true;
  const prompt = document.createElement("p");
  const note = document.createElement("p");
  note.className = "muted";
  note.textContent = "SALE no comprueba el efectivo.";
  const confirm = actionButton("Confirmar efectivo", "confirm-cash");
  const keepRunning = actionButton("Seguir corriendo", "keep-running");
  confirmation.append(changed, prompt, note, confirm, keepRunning);
  row.append(confirmation);

  let currentTable = table;
  let amountCents = Number(row.querySelector("[data-total]").dataset.cents);
  const updatePrompt = () => {
    prompt.textContent = `¿Te pagaron ${pesos(amountCents)} en efectivo?`;
  };
  updatePrompt();
  confirm.addEventListener("click", () => {
    attempt(async () => {
      try {
        await call("POST", `settings/sessions/${currentTable.session_id}/cash`, {
          amount_cents: amountCents,
        });
      } catch (error) {
        if (error.status !== 409) throw error;
        const snapshot = await call("GET", "settings/tables");
        tables = snapshot.tables;
        serverOffset = Date.parse(snapshot.now) - Date.now();
        currentTable = tables.find((item) => item.session_id === currentTable.session_id);
        if (!currentTable?.running) {
          confirmation.remove();
          await refreshTables();
          return;
        }
        amountCents = currentTable.total_cents;
        changed.textContent = `El total cambió a ${pesos(amountCents)}. Revísalo y confirma.`;
        changed.hidden = false;
        updatePrompt();
        row.querySelector("[data-total]").textContent = pesos(amountCents);
        row.querySelector("[data-total]").dataset.cents = String(amountCents);
        return;
      }
      await refreshTables();
      await refreshSummary(summaryDate);
    });
  });
  keepRunning.addEventListener("click", () => {
    confirmation.remove();
    actions.hidden = false;
  });
}

function renderTables() {
  tableList.replaceChildren();
  if (tables.length === 0) {
    const empty = document.createElement("li");
    empty.className = "muted";
    empty.textContent = "Todavía no agregas mesas.";
    tableList.append(empty);
  }
  for (const table of tables) {
    const row = document.createElement("li");
    row.className = "card stack";
    row.dataset.tableId = table.id;
    const heading = document.createElement("div");
    const name = document.createElement("strong");
    name.textContent = table.name;
    const state = document.createElement("span");
    state.className = "muted";
    state.textContent = table.running ? " · Corriendo" : table.active ? " · Lista" : " · Inactiva";
    heading.append(name, state);
    row.append(heading);

    if (table.running) {
      const startedAt = Date.parse(table.started_at);
      const elapsed = Math.max(0, Math.floor((Date.now() + serverOffset - startedAt) / 1000));
      const clock = document.createElement("p");
      clock.dataset.clock = "";
      clock.dataset.startedAt = table.started_at;
      clock.dataset.rate = JSON.stringify(table.rate);
      clock.append(`Tiempo: ${elapsedLabel(elapsed)} · Total: `);
      const total = document.createElement("strong");
      total.dataset.total = "";
      const totalCents = liveTotal(elapsed, table.rate);
      total.dataset.cents = String(totalCents);
      total.textContent = pesos(totalCents);
      clock.append(total);
      const actions = document.createElement("div");
      actions.dataset.actions = "";
      actions.className = "stack";
      const cash = actionButton("Pagó en efectivo", "cash");
      const cancel = actionButton("Cancelar", "cancel");
      actions.append(cash, cancel);
      row.append(clock, actions);
      cash.addEventListener("click", () => showCashConfirmation(row, table));
      cancel.addEventListener("click", () => showCancelConfirmation(row, table));
    } else {
      const actions = document.createElement("div");
      actions.className = "stack";
      if (table.active) {
        const start = actionButton("Iniciar reloj", "start");
        actions.append(start, actionButton("Dar de baja", "deactivate"));
        start.addEventListener("click", () => {
          attempt(async () => {
            await call("POST", `settings/tables/${table.id}/start`);
            await refreshTables();
          });
        });
        actions.querySelector('[data-action="deactivate"]').addEventListener("click", () => {
          attempt(async () => {
            await call("PUT", `settings/tables/${table.id}`, { active: false });
            await refreshTables();
          });
        });
      } else {
        const activate = actionButton("Reactivar", "activate");
        actions.append(activate);
        activate.addEventListener("click", () => {
          attempt(async () => {
            await call("PUT", `settings/tables/${table.id}`, { active: true });
            await refreshTables();
          });
        });
      }
      row.append(actions);
    }
    tableList.append(row);
  }
  tableList.setAttribute("aria-busy", "false");
}

function updateClocks() {
  for (const clock of tableList.querySelectorAll("[data-clock]")) {
    if (clock.closest("li").querySelector("[data-cash-confirmation]")) continue;
    const elapsed = Math.max(
      0,
      Math.floor((Date.now() + serverOffset - Date.parse(clock.dataset.startedAt)) / 1000),
    );
    const rate = JSON.parse(clock.dataset.rate);
    const totalCents = liveTotal(elapsed, rate);
    clock.firstChild.textContent = `Tiempo: ${elapsedLabel(elapsed)} · Total: `;
    clock.querySelector("[data-total]").dataset.cents = String(totalCents);
    clock.querySelector("[data-total]").textContent = pesos(totalCents);
  }
}

async function refreshTables() {
  retry.hidden = true;
  tableList.setAttribute("aria-busy", "true");
  try {
    const snapshot = await call("GET", "settings/tables");
    tables = snapshot.tables;
    serverOffset = Date.parse(snapshot.now) - Date.now();
    renderTables();
  } catch (error) {
    retry.hidden = false;
    throw error;
  } finally {
    tableList.setAttribute("aria-busy", "false");
  }
}

async function load() {
  retry.hidden = true;
  loading.hidden = false;
  setSettingsBusy(true);
  summaryPanel.setAttribute("aria-busy", "true");
  try {
    const [snapshot, rate, summary] = await Promise.all([
      call("GET", "settings/tables"),
      call("GET", "settings/rate"),
      call("GET", "settings/summary"),
    ]);
    tables = snapshot.tables;
    serverOffset = Date.parse(snapshot.now) - Date.now();
    renderTables();
    setRate(rate);
    renderSummary(summary);
    settingsLoaded = true;
  } catch (error) {
    retry.hidden = false;
    throw error;
  } finally {
    loading.hidden = true;
    setSettingsBusy(false);
    summaryPanel.setAttribute("aria-busy", "false");
  }
}

tableForm.addEventListener("submit", (event) => {
  event.preventDefault();
  attempt(async () => {
    await call("POST", "settings/tables", { name: tableForm.elements.name.value });
    tableForm.reset();
    await refreshTables();
  });
});

rateForm.elements.fraction.addEventListener("change", () => {
  rateForm.elements.tolerance.max = String(Number(rateForm.elements.fraction.value) - 1);
});

rateForm.addEventListener("input", () => {
  rateSaved.hidden = true;
});

rateForm.addEventListener("submit", (event) => {
  event.preventDefault();
  attempt(async () => {
    const rate = {
      hour_cents: toCents(rateForm.elements.hour.value),
      fraction_minutes: Number(rateForm.elements.fraction.value),
      tolerance_minutes: Number(rateForm.elements.tolerance.value),
      minimum_cents: toCents(rateForm.elements.minimum.value),
    };
    await call("PUT", "settings/rate", rate);
    rateSaved.hidden = false;
  });
});

retry.addEventListener("click", () => attempt(load));
find("#previous-day").addEventListener("click", () => {
  if (summaryDate) attempt(() => refreshSummary(shiftedDate(summaryDate, -1)));
});
summaryNext.addEventListener("click", () => {
  if (summaryDate && !summaryNext.disabled) {
    attempt(() => refreshSummary(shiftedDate(summaryDate, 1)));
  }
});

await attempt(load);
ready();
setInterval(
  () =>
    attempt(async () => {
      await refreshTables();
      await refreshSummary(summaryDate);
    }),
  30_000,
);
setInterval(updateClocks, 1000);
