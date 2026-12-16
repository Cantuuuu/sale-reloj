import { expect, type Route, test } from "@playwright/test";
import { prepareTable } from "./reloj";
import {
  expectFits,
  openCustomerScreen,
  openMerchantScreen,
  openTeamScreen,
  pay,
  payAsTeam,
} from "./sale";

test("the owner manages the table clock", async ({ page }) => {
  let requestStarted: (() => void) | undefined;
  const tablesRequested = new Promise<void>((resolve) => {
    requestStarted = resolve;
  });
  const holdTables = async (route: Route) => {
    if (route.request().method() !== "GET") return route.continue();
    const response = await route.fetch();
    requestStarted?.();
    await new Promise((resolve) => setTimeout(resolve, 1200));
    await route.fulfill({ response });
  };
  await page.route("**/settings/tables", holdTables);
  const settings = await openMerchantScreen(page, "reloj");
  await tablesRequested;
  await expect(settings.getByText("Cargando configuración…")).toBeVisible();
  await expect(settings.getByLabel("Nombre de la mesa")).toBeDisabled();
  await expect(settings.getByLabel("Precio por hora en pesos")).toBeDisabled();
  await expect(settings.locator("#table-list")).toHaveAttribute("aria-busy", "false");
  await page.unroute("**/settings/tables", holdTables);
  await expect(settings.locator("#rate-form")).toHaveAttribute("aria-busy", "false");
  const tableCard = await prepareTable(settings, "Mesa 1");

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

test("team and customer payments close the running table", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  let settings = await openMerchantScreen(page, "reloj");
  await expect(settings.locator("#table-list")).toHaveAttribute("aria-busy", "false");
  const mesa1 = await prepareTable(settings, "Mesa 1");
  await prepareTable(settings, "Mesa 2");

  await settings.getByLabel("Precio por hora en pesos").fill("60");
  await settings.getByLabel("Fracción en minutos").selectOption("15");
  await settings.getByLabel("Tolerancia en minutos").fill("0");
  await settings.getByLabel("Mínimo en pesos").fill("0");
  await settings.getByRole("button", { name: "Guardar tarifa" }).click();
  await expect(settings.getByText("Tarifa guardada.")).toBeVisible();
  await mesa1.getByRole("button", { name: "Iniciar reloj" }).click();
  await expect(mesa1.getByText("Corriendo")).toBeVisible();

  const team = await openTeamScreen(page, "reloj");
  await expect(team.getByRole("heading", { name: "Mesas corriendo" })).toBeVisible();
  const teamMesa1 = team.locator("#table-list li").filter({ hasText: "Mesa 1" });
  await expect(teamMesa1.getByText(/Tiempo:/)).toBeVisible();
  await expect(teamMesa1.getByText("Total: $15.00")).toBeVisible();
  await team.locator("body").screenshot({ path: "../scratch/shots/cobro-team-1280.png" });
  await teamMesa1.getByRole("button", { name: "Cobrar $15.00" }).click();
  await payAsTeam(page);

  settings = await openMerchantScreen(page, "reloj");
  await expect(settings.locator("#table-list")).toHaveAttribute("aria-busy", "false");
  const mesa1AfterTeam = settings
    .locator("#table-list li")
    .filter({ has: settings.getByText("Mesa 1", { exact: true }) });
  await expect(mesa1AfterTeam.getByRole("button", { name: "Iniciar reloj" })).toBeVisible({
    timeout: 15_000,
  });
  const mesa2AfterTeam = settings
    .locator("#table-list li")
    .filter({ has: settings.getByText("Mesa 2", { exact: true }) });
  await mesa2AfterTeam.getByRole("button", { name: "Iniciar reloj" }).click();
  await expect(mesa2AfterTeam.getByText("Corriendo")).toBeVisible();

  await page.setViewportSize({ width: 390, height: 844 });
  let releaseTables: (() => void) | undefined;
  let requestStarted: (() => void) | undefined;
  const tablesRequested = new Promise<void>((resolve) => {
    requestStarted = resolve;
  });
  const holdTables = async (route: Route) => {
    requestStarted?.();
    await new Promise<void>((resolve) => {
      releaseTables = resolve;
    });
    const response = await route.fetch();
    const snapshot = (await response.json()) as {
      now: string;
      tables: { name: string; started_at: string | null; minutes: number }[];
    };
    const mesa2 = snapshot.tables.find((table) => table.name === "Mesa 2");
    if (!mesa2?.started_at) throw new Error("SALE no devolvió una Mesa 2 corriendo");
    mesa2.started_at = new Date(Date.parse(snapshot.now) - 20_000).toISOString();
    mesa2.minutes = 1;
    await route.fulfill({ response, json: snapshot });
  };
  await page.route("**/tables?install_id=*", holdTables);
  const customer = await openCustomerScreen(page, "reloj");
  await tablesRequested;
  await expect(customer.getByText("Cargando mesas…")).toBeVisible();
  releaseTables?.();
  await expect(customer.getByRole("heading", { name: "Elige tu mesa" })).toBeVisible();
  const customerMesa2 = customer.locator("#table-list li").filter({ hasText: "Mesa 2" });
  await expect(customerMesa2.getByRole("button", { name: "Pagar $15.00" })).toBeVisible();
  await expect(customer.getByText("Cargando mesas…")).toBeHidden();
  await expect(customerMesa2.getByText("Tiempo: 0 min")).toBeVisible();
  await expect(customerMesa2.getByText("Total: $15.00")).toBeVisible();
  await customer.locator("body").screenshot({ path: "../scratch/shots/cobro-customer-390.png" });
  await page.unroute("**/tables?install_id=*", holdTables);
  await expectFits(page, "Elige tu mesa");

  await page.setViewportSize({ width: 390, height: 844 });
  const customerForPayment = await openCustomerScreen(page, "reloj");
  await customerForPayment
    .locator("#table-list li")
    .filter({ hasText: "Mesa 2" })
    .getByRole("button", { name: "Pagar $15.00" })
    .click();
  await pay(page);

  settings = await openMerchantScreen(page, "reloj");
  await expect(settings.locator("#table-list")).toHaveAttribute("aria-busy", "false");
  const mesa2AfterCustomer = settings
    .locator("#table-list li")
    .filter({ has: settings.getByText("Mesa 2", { exact: true }) });
  await expect(mesa2AfterCustomer.getByRole("button", { name: "Iniciar reloj" })).toBeVisible({
    timeout: 15_000,
  });
});

test("owner notes cash and the daily summary separates it from SALE", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  let settings = await openMerchantScreen(page, "reloj");
  await expect(settings.locator("#daily-summary")).toHaveAttribute("aria-busy", "false");
  await expect(settings.getByRole("button", { name: "Día siguiente" })).toBeDisabled();
  const styleLoaded = await settings
    .locator('link[href="settings.css"]')
    .evaluate((link) => Boolean((link as HTMLLinkElement).sheet));
  expect(styleLoaded).toBe(true);
  const dateNavigation = await Promise.all(
    [
      settings.getByRole("button", { name: "Día anterior" }),
      settings.locator("#summary-date"),
      settings.getByRole("button", { name: "Día siguiente" }),
    ].map((element) => element.evaluate((node) => node.getBoundingClientRect().x)),
  );
  expect(dateNavigation[0]).toBeLessThan(dateNavigation[1]);
  expect(dateNavigation[1]).toBeLessThan(dateNavigation[2]);
  const saleBefore = Number(await settings.locator("#summary-sale").getAttribute("data-cents"));
  const cashBefore = Number(await settings.locator("#summary-cash").getAttribute("data-cents"));
  const mesa1 = await prepareTable(settings, "Mesa 1");
  const mesa2 = await prepareTable(settings, "Mesa 2");

  await settings.getByLabel("Precio por hora en pesos").fill("60");
  await settings.getByLabel("Fracción en minutos").selectOption("15");
  await settings.getByLabel("Tolerancia en minutos").fill("0");
  await settings.getByLabel("Mínimo en pesos").fill("0");
  await settings.getByRole("button", { name: "Guardar tarifa" }).click();
  await expect(settings.getByText("Tarifa guardada.")).toBeVisible();

  await mesa1.getByRole("button", { name: "Iniciar reloj" }).click();
  await expect(mesa1.getByText("Corriendo")).toBeVisible();
  await mesa1.getByRole("button", { name: "Pagó en efectivo" }).click();
  const confirmation = mesa1.getByRole("group", { name: "Confirmar cierre en efectivo de Mesa 1" });
  await expect(confirmation.getByText("¿Te pagaron $15.00 en efectivo?")).toBeVisible();
  await expect(confirmation.getByText("SALE no comprueba el efectivo.")).toBeVisible();
  await confirmation.getByRole("button", { name: "Confirmar efectivo" }).click();
  await expect(mesa1.getByRole("button", { name: "Iniciar reloj" })).toBeVisible();
  await expect(settings.locator("#summary-cash")).toHaveAttribute(
    "data-cents",
    String(cashBefore + 1500),
  );

  await mesa2.getByRole("button", { name: "Iniciar reloj" }).click();
  await expect(mesa2.getByText("Corriendo")).toBeVisible();
  const customer = await openCustomerScreen(page, "reloj");
  const customerMesa2 = customer.locator("#table-list li").filter({ hasText: "Mesa 2" });
  await customerMesa2.getByRole("button", { name: "Pagar $15.00" }).click();
  await pay(page);

  settings = await openMerchantScreen(page, "reloj");
  await expect(settings.locator("#daily-summary")).toHaveAttribute("aria-busy", "false");
  const mesa2AfterPayment = settings
    .locator("#table-list li")
    .filter({ has: settings.getByText("Mesa 2", { exact: true }) });
  await expect(mesa2AfterPayment.getByRole("button", { name: "Iniciar reloj" })).toBeVisible({
    timeout: 15_000,
  });
  await expect(settings.locator("#summary-sale")).toHaveAttribute(
    "data-cents",
    String(saleBefore + 1500),
  );
  await expect(settings.locator("#summary-cash")).toHaveAttribute(
    "data-cents",
    String(cashBefore + 1500),
  );
});
