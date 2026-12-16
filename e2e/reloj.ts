import { expect, type FrameLocator } from "@playwright/test";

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
