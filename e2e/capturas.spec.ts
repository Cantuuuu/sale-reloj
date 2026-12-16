// The README screenshots: run `make capturas`. It seeds demo tables and takes only the module's own frame.
import { expect, type FrameLocator, test } from "@playwright/test";
import { payAsTeam, prepareTable } from "./reloj";
import { openCustomerScreen, openMerchantScreen, openTeamScreen, pay } from "./sale";

const docs = "../docs/capturas";
const tableCard = (frame: FrameLocator, name: string) =>
  frame.locator("#table-list li").filter({ has: frame.getByText(name, { exact: true }) });

test("capture the screens of the README with demo data", async ({ page, browser }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  let settings = await openMerchantScreen(page, "reloj");
  await expect(settings.locator("#daily-summary")).toHaveAttribute("aria-busy", "false");
  const tables = [];
  for (const name of ["Mesa 1", "Mesa 2", "Mesa 3", "Mesa 4"]) {
    tables.push(await prepareTable(settings, name));
  }
  await settings.getByLabel("Precio por hora en pesos").fill("60");
  await settings.getByLabel("Fracción en minutos").selectOption("15");
  await settings.getByLabel("Tolerancia en minutos").fill("0");
  await settings.getByLabel("Mínimo en pesos").fill("0");
  await settings.getByRole("button", { name: "Guardar tarifa" }).click();
  await expect(settings.getByText("Tarifa guardada.")).toBeVisible();
  for (const table of tables) await table.getByRole("button", { name: "Iniciar reloj" }).click();

  const customer = await openCustomerScreen(page, "reloj");
  await expect(customer.locator("#table-list li")).toHaveCount(4);
  await customer.locator("body").screenshot({ path: `${docs}/cliente.png` });

  const teamPage = await (await browser.newContext()).newPage();
  await teamPage.setViewportSize({ width: 390, height: 844 });
  const team = await openTeamScreen(teamPage, "reloj");
  await expect(team.locator("#table-list li")).toHaveCount(4);
  await team.locator("body").screenshot({ path: `${docs}/equipo.png` });
  await team.locator("#table-list li").filter({ hasText: "Mesa 3" }).getByRole("button").click();
  await payAsTeam(teamPage);

  const payerPage = await (await browser.newContext()).newPage();
  const payer = await openCustomerScreen(payerPage, "reloj");
  await payer.locator("#table-list li").filter({ hasText: "Mesa 4" }).getByRole("button").click();
  await pay(payerPage);

  settings = await openMerchantScreen(page, "reloj");
  await expect(settings.locator("#daily-summary")).toHaveAttribute("aria-busy", "false");
  const mesa2 = tableCard(settings, "Mesa 2");
  await mesa2.getByRole("button", { name: "Pagó en efectivo" }).click();
  await mesa2.scrollIntoViewIfNeeded();
  await mesa2.screenshot({ path: `${docs}/efectivo.png` });
  await mesa2
    .getByRole("group", { name: "Confirmar cierre en efectivo de Mesa 2" })
    .getByRole("button", { name: "Confirmar efectivo" })
    .click();
  await expect(mesa2.getByRole("button", { name: "Iniciar reloj" })).toBeVisible();
  await expect(
    tableCard(settings, "Mesa 3").getByRole("button", { name: "Iniciar reloj" }),
  ).toBeVisible({
    timeout: 15_000,
  });

  await settings.locator("body").evaluate(() => window.scrollTo(0, 0));
  await settings.locator("#daily-summary").screenshot({ path: `${docs}/resumen.png` });
  await page.setViewportSize({ width: 1280, height: 900 });
  await tableCard(settings, "Mesa 1").getByRole("button", { name: "Pagó en efectivo" }).waitFor();
  await page.locator("iframe").screenshot({ path: `${docs}/dueno.png`, animations: "disabled" });
});
