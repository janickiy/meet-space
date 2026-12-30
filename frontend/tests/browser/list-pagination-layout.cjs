const assert = require("node:assert/strict");
const path = require("node:path");
const { chromium, serve } = require("../../../admin/tests/browser/harness.cjs");

/**
 * Формирует воспроизводимый UUID для строки списка.
 *
 * @param number — числовая часть идентификатора.
 */
const uuid = (number) =>
  `00000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const stamp = "2026-01-15T12:00:00Z";
const user = {
  id: uuid(1),
  displayName: "Пользователь проверки",
  email: "pagination@example.test",
  authSource: "local",
  createdAt: stamp,
  updatedAt: stamp,
};
/**
 * Создаёт двенадцать записей для проверки перехода между страницами.
 *
 * @param make — функция создания записи по её порядковому номеру.
 */
const fixtures = (make) => Array.from({ length: 12 }, (_, i) => make(i + 1));
const meetings = fixtures((number) => ({
  id: uuid(100 + number),
  ownerId: user.id,
  title: `Проверочная встреча №${number}`,
  status: "active",
  createdAt: stamp,
  updatedAt: stamp,
  startedAt: stamp,
  finishedAt: null,
}));
const selected = meetings[0];
const recordings = fixtures((number) => ({
  uuid: uuid(200 + number),
  conferenceId: selected.id,
  requestedBy: user.id,
  mode: "composite",
  status: "ready",
  createdAt: stamp,
  durationSec: 30,
  files: [
    { fileType: "final_mp4", url: "/recordings/example.mp4", sizeBytes: 1200 },
  ],
}));
const notifications = fixtures((number) => ({
  id: uuid(300 + number),
  type: "conference.invited",
  payload: { qaTestNumber: number },
  createdAt: stamp,
  readAt: null,
}));

/**
 * Перехватывает запросы списков и подставляет тестовые страницы данных.
 *
 * @param page — страница Playwright с тестовым клиентом.
 */
async function mockAPI(page) {
  await page.route("**/api/v1/**", async (route) => {
    const url = new URL(route.request().url());
    const endpoint = url.pathname.replace("/api/v1", "");
    const offset = Number(url.searchParams.get("offset") || 0);
    const limit = Number(url.searchParams.get("limit") || 10);
    /**
     * Передаёт клиенту тестовый ответ для списка.
     *
     * @param json — данные для ответа в формате JSON.
     */
    const send = (json) => route.fulfill({ json });
    /**
     * Выделяет запрошенную страницу списка с учётом смещения и лимита.
     *
     * @param items — весь набор записей.
     */
    const sendPage = (items) =>
      send({
        items: items.slice(offset, offset + limit),
        total: items.length,
        unreadCount: 0,
        nextCursor: null,
      });
    if (endpoint === "/auth/refresh")
      return send({ accessToken: "fixture-token", expiresIn: 900, user });
    if (endpoint === "/auth/me") return send({ user });
    if (endpoint === "/auth/accounts/list") return send({ items: [user] });
    if (endpoint === "/me/conferences") return sendPage(meetings);
    if (endpoint === `/conferences/${selected.id}`)
      return send({ item: selected });
    if (endpoint === `/conferences/${selected.id}/recordings`)
      return sendPage(recordings);
    if (endpoint === "/notifications") return sendPage(notifications);
    if (endpoint === "/notifications/events")
      return route.fulfill({ status: 204 });
    return sendPage([]);
  });
}

/**
 * Проверяет, что навигация расположена ниже последней строки списка.
 *
 * @param rows — локатор строк списка.
 * @param navigation — локатор панели навигации.
 */
async function assertBelow(rows, navigation) {
  const last = rows.last();
  await last.waitFor({ state: "visible" });
  assert.ok(
    await navigation.evaluate(
      (nav, row) =>
        Boolean(
          row.compareDocumentPosition(nav) & Node.DOCUMENT_POSITION_FOLLOWING,
        ) &&
        nav.getBoundingClientRect().top >=
          row.getBoundingClientRect().bottom - 1,
      await last.elementHandle(),
    ),
    "Страницы списка должны располагаться после последней строки",
  );
}

(async () => {
  const dist = process.argv[2] || path.join(__dirname, "../../dist");
  const server = await serve(dist);
  let browser;
  try {
    browser = await chromium.launch({ channel: "chrome", headless: true });
    const cases = [
      ["/meetings", "Страницы встреч", ".dashboard-meeting-row"],
      [
        `/recordings?conference=${selected.id}`,
        "Страницы записей",
        '[data-testid="recordings-row"]',
      ],
      ["/notifications", "Страницы уведомлений", ".notification-row"],
    ];
    for (const width of [1280, 390]) {
      for (const [url, name, selector] of cases) {
        const page = await browser.newPage({
          viewport: { width, height: 800 },
        });
        try {
          await mockAPI(page);
          await page.goto(server.url + url);
          const nav = page.getByRole("navigation", { name, exact: true });
          const rows = page.locator(selector);
          await nav.waitFor({ state: "visible" });
          await assertBelow(rows, nav);
          assert.equal(await rows.count(), 10);
          if (url.startsWith("/recordings")) {
            const chooser = page.getByRole("navigation", {
              name: "Страницы выбора встречи",
              exact: true,
            });
            await chooser.waitFor({ state: "visible" });
            assert.ok(
              await rows
                .first()
                .evaluate(
                  (row, picker) =>
                    Boolean(
                      picker.compareDocumentPosition(row) &
                      Node.DOCUMENT_POSITION_FOLLOWING,
                    ),
                  await chooser.elementHandle(),
                ),
              "Пагинация выбора встречи должна оставаться рядом с фильтром",
            );
            assert.equal(
              await rows
                .first()
                .locator(".recordings-delete-button")
                .innerText(),
              "Удалить",
            );
          }
          const target = nav.getByRole("button", {
            name: "Следующая страница",
          });
          const [response] = await Promise.all([
            page.waitForResponse(
              (response) =>
                new URL(response.url()).searchParams.get("offset") === "10",
            ),
            target.click(),
          ]);
          assert.ok(response.ok());
          await rows.nth(2).waitFor({ state: "detached" });
          await assertBelow(rows, nav);
          assert.equal(await rows.count(), 2);
          assert.equal(
            await nav
              .getByRole("button", { name: "Страница 2" })
              .getAttribute("aria-current"),
            "page",
          );
        } finally {
          await page.close();
        }
      }
    }
    console.log(
      "List paginators: below rows and next page works on desktop and mobile",
    );
  } finally {
    if (browser) await browser.close();
    await server.close();
  }
})().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
