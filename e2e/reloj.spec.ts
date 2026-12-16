import { expect, test } from "@playwright/test";
import { expectFits, openMerchantScreen } from "./sale";

test("the owner manages the table clock", async ({ page }) => {
  const settings = await openMerchantScreen(page, "reloj");
  const tableCard = settings.locator("#table-list li").filter({ hasText: "Mesa 1" }).first();
  await expect(settings.locator("#table-list")).toHaveAttribute("aria-busy", "false");
  await expect(settings.locator("#rate-form")).toHaveAttribute("aria-busy", "false");

  if ((await tableCard.count()) === 0) {
    await settings.getByLabel("Nombre de la mesa").fill("Mesa 1");
    await settings.getByRole("button", { name: "Agregar mesa" }).click();
    await expect(settings.getByText("Mesa 1", { exact: true })).toBeVisible();
  } else {
    if (await tableCard.getByText("Corriendo").count()) {
      await tableCard.getByRole("button", { name: "Cancelar", exact: true }).click();
      await tableCard.getByRole("button", { name: "Sí, cancelar reloj" }).click();
      await expect(tableCard.getByRole("button", { name: "Iniciar reloj" })).toBeVisible();
    }
    if (await tableCard.getByRole("button", { name: "Reactivar" }).count()) {
      await tableCard.getByRole("button", { name: "Reactivar" }).click();
    }
  }

  await settings.getByLabel("Precio por hora en pesos").fill("60");
  await settings.getByLabel("Fracción en minutos").selectOption("15");
  await settings.getByLabel("Tolerancia en minutos").fill("0");
  await settings.getByLabel("Mínimo en pesos").fill("0");
  await settings.getByRole("button", { name: "Guardar tarifa" }).click();
  await expect(settings.getByText("Tarifa guardada.")).toBeVisible();

  await tableCard.getByRole("button", { name: "Iniciar reloj" }).click();
  await expect(tableCard.getByText("Corriendo")).toBeVisible();
  await expect(tableCard.getByText("$15.00")).toBeVisible();

  await page.setViewportSize({ width: 390, height: 844 });
  await settings.locator("body").screenshot({ path: "../scratch/shots/mesas-390.png" });
  await page.setViewportSize({ width: 1280, height: 900 });
  await settings.locator("body").screenshot({ path: "../scratch/shots/mesas-1280.png" });

  await tableCard.getByRole("button", { name: "Cancelar", exact: true }).click();
  await expect(
    tableCard.getByRole("group", { name: "Confirmar cancelación de Mesa 1" }),
  ).toBeVisible();
  await tableCard.getByRole("button", { name: "Sí, cancelar reloj" }).click();
  await expect(tableCard.getByRole("button", { name: "Iniciar reloj" })).toBeVisible();

  await expectFits(page, "Controla tus mesas");
});
