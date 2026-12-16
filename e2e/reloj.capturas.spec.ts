import { expect, test } from "@playwright/test";
import { prepareTable } from "./reloj";
import { openCustomerScreen, openMerchantScreen, openTeamScreen, pay } from "./sale";

test("capture the customer, team and merchant screens for the README", async ({ page }) => {
  test.skip(process.env.CAPTURAS !== "1", "Run make capturas to generate README images.");

  await page.setViewportSize({ width: 390, height: 844 });
  let settings = await openMerchantScreen(page, "reloj");
  await expect(settings.locator("#daily-summary")).toHaveAttribute("aria-busy", "false");
  const mesa1 = await prepareTable(settings, "Mesa 1");
  const mesa2 = await prepareTable(settings, "Mesa 2");
  await settings.getByLabel("Precio por hora en pesos").fill("60");
  await settings.getByLabel("Fracción en minutos").selectOption("15");
  await settings.getByLabel("Tolerancia en minutos").fill("0");
  await settings.getByLabel("Mínimo en pesos").fill("0");
  await settings.getByRole("button", { name: "Guardar tarifa" }).click();
  await expect(settings.getByText("Tarifa guardada.")).toBeVisible();
  await mesa1.getByRole("button", { name: "Iniciar reloj" }).click();
  await mesa2.getByRole("button", { name: "Iniciar reloj" }).click();

  const customer = await openCustomerScreen(page, "reloj");
  await expect(customer.locator("#table-list")).toHaveAttribute("aria-busy", "false");
  await customer.locator("body").screenshot({ path: "../docs/capturas/customer-390.png" });

  const team = await openTeamScreen(page, "reloj");
  await expect(team.locator("#table-list")).toHaveAttribute("aria-busy", "false");
  await team.locator("body").screenshot({ path: "../docs/capturas/team-390.png" });

  const customerForPayment = await openCustomerScreen(page, "reloj");
  await customerForPayment
    .locator("#table-list li")
    .filter({ hasText: "Mesa 2" })
    .getByRole("button", { name: "Pagar $15.00" })
    .click();
  await pay(page);

  settings = await openMerchantScreen(page, "reloj");
  await expect(settings.locator("#daily-summary")).toHaveAttribute("aria-busy", "false");
  const mesa2AfterPayment = settings
    .locator("#table-list li")
    .filter({ has: settings.getByText("Mesa 2", { exact: true }) });
  await expect(mesa2AfterPayment.getByRole("button", { name: "Iniciar reloj" })).toBeVisible({
    timeout: 15_000,
  });
  const mesa1Running = settings
    .locator("#table-list li")
    .filter({ has: settings.getByText("Mesa 1", { exact: true }) });
  await mesa1Running.getByRole("button", { name: "Pagó en efectivo" }).click();
  const confirmation = mesa1Running.getByRole("group", {
    name: "Confirmar cierre en efectivo de Mesa 1",
  });
  await confirmation.getByRole("button", { name: "Confirmar efectivo" }).click();
  await expect(mesa1Running.getByRole("button", { name: "Iniciar reloj" })).toBeVisible();

  await page.setViewportSize({ width: 1280, height: 900 });
  await settings.locator("body").evaluate(() => window.scrollTo(0, 0));
  await settings.locator("body").screenshot({ path: "../docs/capturas/merchant-1280.png" });
});
