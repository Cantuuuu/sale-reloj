import { attempt, call, pesos, ready, toCents } from "./ui/sale.js";

const find = (selector) => document.querySelector(selector);
const tableForm = find("#table-form");
const rateForm = find("#rate-form");
const tableList = find("#table-list");
const retry = find("#retry");
const rateSaved = find("#rate-saved");
let tables = [];
let serverOffset = 0;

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
      total.textContent = pesos(liveTotal(elapsed, table.rate));
      clock.append(total);
      const actions = document.createElement("div");
      actions.dataset.actions = "";
      actions.className = "stack";
      const cancel = actionButton("Cancelar", "cancel");
      actions.append(cancel);
      row.append(clock, actions);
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
    const elapsed = Math.max(
      0,
      Math.floor((Date.now() + serverOffset - Date.parse(clock.dataset.startedAt)) / 1000),
    );
    const rate = JSON.parse(clock.dataset.rate);
    clock.firstChild.textContent = `Tiempo: ${elapsedLabel(elapsed)} · Total: `;
    clock.querySelector("[data-total]").textContent = pesos(liveTotal(elapsed, rate));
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
  rateForm.setAttribute("aria-busy", "true");
  try {
    const [snapshot, rate] = await Promise.all([
      call("GET", "settings/tables"),
      call("GET", "settings/rate"),
    ]);
    tables = snapshot.tables;
    serverOffset = Date.parse(snapshot.now) - Date.now();
    renderTables();
    setRate(rate);
  } catch (error) {
    retry.hidden = false;
    throw error;
  } finally {
    rateForm.setAttribute("aria-busy", "false");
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

await attempt(load);
ready();
setInterval(() => attempt(refreshTables), 30_000);
setInterval(updateClocks, 1000);
