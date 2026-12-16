import { expect, type FrameLocator, type Page } from "@playwright/test";

// SALE's dev board; the team payment page differs from the customer one, so this helper stays here.
const BOARD = "http://localhost:8780";
let counter = 0;

/** Sends the team's proposal to a customer's bank and accepts it in the simulated bank. */
export async function payAsTeam(page: Page) {
  counter += 1;
  const phone = `56${String(Date.now()).slice(-5)}${String(counter).padStart(3, "0")}`;
  await page.getByLabel("Celular de tu cliente").fill(phone);
  await page.getByRole("checkbox", { name: /aceptó recibir este cobro/ }).check();
  await page.getByRole("button", { name: "Mandar a su banco" }).click();
  await expect(page.getByRole("heading", { name: "Esperando el pago" })).toBeVisible();
  const response = await page.request.post(`${BOARD}/pagar-push`);
  expect(response.ok()).toBe(true);
  await expect(page.getByRole("heading", { name: "Ya te pagaron" })).toBeVisible({
    timeout: 15_000,
  });
}

export async function prepareTable(settings: FrameLocator, name: string) {
  const tableCard = settings
    .locator("#table-list li")
    .filter({ has: settings.getByText(name, { exact: true }) })
    .first();
  if ((await tableCard.count()) === 0) {
    await settings.getByLabel("Nombre de la mesa").fill(name);
    await settings.getByRole("button", { name: "Agregar mesa" }).click();
    await expect(tableCard).toBeVisible();
  } else {
    if (await tableCard.getByText("Corriendo").count()) {
      await tableCard.getByRole("button", { name: "Cancelar", exact: true }).click();
      await tableCard.getByRole("button", { name: "Sí, cancelar reloj" }).click();
      await expect(tableCard.getByRole("button", { name: "Iniciar reloj" })).toBeVisible();
    }
    if (await tableCard.getByRole("button", { name: "Reactivar" }).count()) {
      await tableCard.getByRole("button", { name: "Reactivar" }).click();
      await expect(tableCard.getByRole("button", { name: "Iniciar reloj" })).toBeVisible();
    }
  }
  return tableCard;
}
