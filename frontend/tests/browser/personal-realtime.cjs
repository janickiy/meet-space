const assert = require("node:assert/strict");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, serve } = require("../../../admin/tests/browser/harness.cjs");

const userId = "00000000-0000-4000-8000-000000000001";
const peerId = "00000000-0000-4000-8000-000000000002";
const directId = "00000000-0000-4000-8000-000000000101";
const groupId = "00000000-0000-4000-8000-000000000102";
const stamp = "2026-11-16T16:00:00Z";
const user = {
  id: userId,
  displayName: "Ольга",
  email: "olga@example.test",
  authSource: "local",
  createdAt: stamp,
  updatedAt: stamp,
};
const peer = { id: peerId, displayName: "Анна" };
const common = {
  createdAt: stamp,
  updatedAt: stamp,
  unreadCount: 0,
  notificationsEnabled: true,
};
const direct = {
  ...common,
  id: directId,
  type: "direct",
  peer,
  historyClearedThrough: 0,
};
const group = {
  ...common,
  id: groupId,
  type: "group",
  name: "Проект",
  memberCount: 2,
  myRole: "member",
};
/**
 * Создаёт описание прикреплённого PDF-файла.
 *
 * @param id — идентификатор тестового файла.
 */
const file = (id) => ({
  id,
  filename: `${id}.pdf`,
  mimeType: "application/pdf",
  size: 1024,
  status: "attached",
});
const firstFile = file("00000000-0000-4000-8000-000000000201");
const secondFile = file("00000000-0000-4000-8000-000000000202");
const message = {
  id: "00000000-0000-4000-8000-000000000301",
  sequence: "1",
  conversationId: directId,
  senderId: peerId,
  senderName: peer.displayName,
  text: "Файлы для проверки",
  createdAt: stamp,
  updatedAt: stamp,
  version: 1,
  attachments: [firstFile, secondFile],
};

/**
 * Открывает тестовую страницу переписок с управляемыми событиями WebSocket.
 *
 * @param t — контекст теста для освобождения ресурсов.
 * @param history — начальная история сообщений.
 */
async function fixture(t, history = []) {
  const server = await serve(path.join(__dirname, "../../dist"));
  t.after(() => server.close());
  const browser = await chromium.launch({ channel: "chrome", headless: true });
  t.after(() => browser.close());
  const page = await browser.newPage({
    viewport: { width: 1440, height: 900 },
  });
  page.setDefaultTimeout(5000);
  const sockets = [];
  const typing = [];
  let tickets = 0;
  const firstSocket = Promise.withResolvers();
  await page.routeWebSocket(/\/api\/v1\/ws\?ticket=/, (socket) => {
    sockets.push(socket);
    firstSocket.resolve();
  });
  await page.route("**/api/v1/**", async (route) => {
    const url = new URL(route.request().url());
    const endpoint = url.pathname.slice("/api/v1".length);
    /**
     * Возвращает тестовые данные по запросу переписки.
     *
     * @param json — данные для ответа в формате JSON.
     */
    const send = (json) => route.fulfill({ json });
    if (endpoint === "/auth/refresh")
      return send({
        accessToken: "synthetic-web-audit",
        tokenType: "Bearer",
        expiresIn: 900,
        user,
      });
    if (endpoint === "/auth/me") return send({ user });
    if (endpoint === "/ws-ticket")
      return send({ ticket: `test-${++tickets}`, expiresAt: stamp });
    if (endpoint === "/notifications/events")
      return route.fulfill({ status: 204 });
    if (endpoint === "/calls/active") return send({ item: null });
    if (endpoint === "/conversations")
      return send({ items: [direct, group], nextCursor: null, unreadCount: 0 });
    if (endpoint === `/conversations/${directId}`)
      return send({ item: direct });
    if (endpoint === `/conversations/${directId}/peer-presence`)
      return send({
        status: "success",
        item: { conversationId: directId, peerId, online: true },
      });
    if (endpoint.endsWith("/typing")) {
      typing.push({
        endpoint,
        method: route.request().method(),
        body: route.request().postDataJSON(),
      });
      return route.fulfill({ status: 204 });
    }
    if (endpoint === `/conversations/${groupId}`) return send({ item: group });
    if (endpoint.endsWith("/messages")) {
      const current = Number(url.searchParams.get("before") || 0);
      return send({
        items:
          endpoint.split("/")[2] === directId
            ? history[current] || [message]
            : [],
        nextCursor: current < history.length - 1 ? String(current + 1) : null,
        unreadCount: 0,
        lastReadMessageId: message.id,
      });
    }
    if (endpoint.endsWith("/chat/read"))
      return send({ item: { lastReadMessageId: message.id, unreadCount: 0 } });
    if (endpoint.endsWith("/download")) return;
    return send({ items: [], nextCursor: null, unreadCount: 0 });
  });
  /** Открывает личный чат и дожидается сообщения и запроса билета WebSocket. */
  const open = async () => {
    await page.goto(`${server.url}/personal/${directId}`);
    await page.getByText(message.text, { exact: true }).waitFor();
    assert.ok(tickets > 0, "приложение запросило билет");
    await firstSocket.promise;
  };
  /** Переходит из текущей переписки в тестовую группу. */
  const selectGroup = () =>
    page
      .getByRole("navigation", { name: "Переписки" })
      .getByRole("link", {
        name: /Проект/,
      })
      .click();
  return {
    page,
    open,
    selectGroup,
    sockets,
    typing,
    /** Возвращает число запросов билета WebSocket. */
    tickets: () => tickets,
  };
}

test(
  "набор в открытом диалоге заменяет онлайн-статус, завершается после сообщения и истекает без сигнала остановки",
  { timeout: 25000 },
  async (t) => {
    const { page, open, sockets } = await fixture(t);
    await open();
    const header = page.locator(".personal-header");
    const status = header.locator(".personal-peer-status");
    /** Ожидает статус «Онлайн» под именем собеседника. */
    const online = () => header.getByText("Онлайн", { exact: true }).waitFor();
    /** Ожидает индикатор набора сообщения в заголовке переписки. */
    const writing = () => header.locator(".personal-peer-typing").waitFor();
    /**
     * Отправляет имитацию события набора сообщения через WebSocket.
     *
     * @param typing — набирает ли собеседник сообщение.
     * @param overrides — заменяемые поля события.
     */
    const notify = (typing, overrides = {}) =>
      sockets[0].send(
        JSON.stringify({
          type: "conversation.typing",
          data: {
            conversationId: directId,
            type: "direct",
            userId: peerId,
            typing,
            ...overrides,
          },
        }),
      );
    await online();
    assert.equal(await header.locator('[aria-label*="шифрование"]').count(), 0);
    notify(true, { userId });
    notify(true, { conversationId: groupId });
    notify("true");
    notify(true, { type: "group" });
    await page.evaluate(() => new Promise(requestAnimationFrame));
    assert.equal(await status.textContent(), "Онлайн");
    notify(true);
    await writing();
    assert.equal(await status.textContent(), "печатает...");
    if (process.env.MS_TEST_SHOTS)
      await header.screenshot({
        path: path.join(process.env.MS_TEST_SHOTS, "meetspace-typing.png"),
      });
    assert.equal(
      await status.evaluate((el) => el.getAnimations({ subtree: true }).length),
      3,
    );
    notify(false);
    await online();
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.setViewportSize({ width: 375, height: 812 });
    notify(true);
    await writing();
    assert.ok(
      await header.evaluate((el) => el.scrollWidth <= el.clientWidth + 1),
    );
    assert.equal(
      await status.evaluate((el) => el.getAnimations({ subtree: true }).length),
      0,
    );
    sockets[0].send(
      JSON.stringify({
        type: "message.created",
        data: { conversationId: directId, type: "direct", message },
      }),
    );
    await online();
    notify(true);
    await writing();
    await header
      .getByText("Онлайн", { exact: true })
      .waitFor({ timeout: 8000 });
    await header.locator(".personal-peer-button").click();
    await page.getByRole("button", { name: "Шифрование переписки" }).click();
    await page.getByRole("dialog", { name: "Сквозное шифрование" }).waitFor();
  },
);

test(
  "черновик не покидает клиент, набор ограничен по частоте и прекращается при очистке, паузе и переходе в группу",
  { timeout: 16000 },
  async (t) => {
    const { page, open, selectGroup, typing } = await fixture(t);
    await open();
    const composer = page.getByRole("textbox", {
      name: "Сообщение",
      exact: true,
    });
    /** Ожидает ответ на очередной запрос о наборе сообщения. */
    const next = () =>
      page.waitForResponse((response) => response.url().endsWith("/typing"));
    await Promise.all([next(), composer.pressSequentially("приватный текст")]);
    await Promise.all([next(), composer.fill("")]);
    const stopped = page.waitForResponse(
      (r) =>
        r.url().endsWith("/typing") &&
        r.request().postDataJSON().typing === false,
    );
    await composer.fill("черновик");
    await stopped;
    await Promise.all([next(), composer.fill("ещё текст")]);
    await Promise.all([next(), selectGroup()]);
    await page.getByRole("button", { name: "Информация о группе" }).waitFor();
    await composer.fill("для группы");
    assert.deepEqual(
      typing,
      [true, false, true, false, true, false].map((value) => ({
        endpoint: `/conversations/${directId}/typing`,
        method: "POST",
        body: { typing: value },
      })),
    );
  },
);

test(
  "соединение личных чатов сохраняется при переходах и обрабатывает события для текущего чата",
  { timeout: 15000 },
  async (t) => {
    const { page, open, selectGroup, sockets, tickets } = await fixture(t);
    await open();
    for (let i = 0; i < 2; i++) {
      await selectGroup();
      await page.getByRole("button", { name: "Информация о группе" }).waitFor();
      await page
        .getByRole("navigation", { name: "Переписки" })
        .getByRole("link", {
          name: /Анна/,
        })
        .click();
      await page.getByText(message.text, { exact: true }).waitFor();
    }
    await selectGroup();
    await page.getByRole("button", { name: "Информация о группе" }).waitFor();
    assert.deepEqual(
      { tickets: tickets(), sockets: sockets.length },
      { tickets: 1, sockets: 1 },
    );

    sockets[0].send(
      JSON.stringify({
        type: "conversation.member.removed",
        data: { conversationId: groupId, type: "group", userId },
      }),
    );
    await page.waitForURL(/\/personal$/);
    assert.equal(tickets(), 1);
  },
);

test(
  "при печати черновика история не пересортировывается и наблюдатель редактора не переустанавливается",
  { timeout: 15000 },
  async (t) => {
    const history = Array.from({ length: 3 }, (_, page) =>
      Array.from({ length: 50 }, (_, index) => {
        const number = 150 - page * 50 - index;
        if (number === 150) return { ...message, sequence: "60000000150" };
        return {
          ...message,
          id: `00000000-0000-4000-8000-${(500 + number).toString().padStart(12, "0")}`,
          sequence: String(60_000_000_000 + number),
          text: `Сообщение ${number}`,
          attachments: [],
        };
      }),
    );
    const { page, open } = await fixture(t, history);
    await page.addInitScript(() => {
      window.chatWork = { bigInts: 0, composerObservations: 0 };
      const bigInt = BigInt;
      /**
       * Учитывает преобразования порядковых номеров сообщений в BigInt.
       *
       * @param value — значение для преобразования.
       */
      window.BigInt = function (value) {
        if (typeof value === "string" && /^60000000\d{3}$/.test(value))
          window.chatWork.bigInts++;
        return bigInt(value);
      };
      const observe = ResizeObserver.prototype.observe;
      /**
       * Учитывает повторные подписки на изменение размеров поля сообщения.
       *
       * @param element — наблюдаемый элемент.
       * @param args — дополнительные параметры ResizeObserver.
       */
      ResizeObserver.prototype.observe = function (element, ...args) {
        if (element.matches('textarea[aria-label="Сообщение"]'))
          window.chatWork.composerObservations++;
        return observe.call(this, element, ...args);
      };
    });
    await open();
    const older = page.getByRole("button", { name: "Предыдущие сообщения" });
    await older.click();
    await page.getByText("Сообщение 51", { exact: true }).waitFor();
    await older.click();
    await page.getByText("Сообщение 1", { exact: true }).waitFor();
    const log = page.getByRole("log", { name: "Личные сообщения" });
    const articles = log.getByRole("article");
    assert.equal(await articles.count(), 150);
    assert.match(await articles.first().innerText(), /Сообщение 1/);
    assert.match(await articles.last().innerText(), /Файлы для проверки/);

    const draft = "Печатаю черновик чата";
    const composer = page.getByRole("textbox", { name: "Сообщение" });
    const before = await page.evaluate(() => window.chatWork);
    assert.ok(before.bigInts > 0 && before.composerObservations > 0);
    await composer.pressSequentially(draft, { delay: 20 });
    assert.equal(await composer.inputValue(), draft);
    const after = await page.evaluate(() => window.chatWork);
    assert.deepEqual(
      {
        bigInts: after.bigInts - before.bigInts,
        composerObservations:
          after.composerObservations - before.composerObservations,
      },
      { bigInts: 0, composerObservations: 0 },
    );
  },
);

test(
  "запрос ссылки на файл отменяется при выборе другого файла и уходе из чата",
  { timeout: 15000 },
  async (t) => {
    const { page, open, selectGroup } = await fixture(t);
    /**
     * Создаёт условие отбора HTTP-запросов на скачивание вложения.
     *
     * @param file — вложение с ожидаемым идентификатором.
     */
    const isDownload = (file) => (request) =>
      request.url().endsWith(`/attachments/${file.id}/download`);
    /**
     * Выбирает вложение и ожидает отправки запроса на его загрузку.
     *
     * @param file — проверяемый файл.
     */
    const selectFile = async (file) => {
      const sent = page.waitForRequest(isDownload(file));
      await page
        .locator(".chat-attachment")
        .filter({ hasText: file.filename })
        .getByRole("button", { name: "Получить ссылку" })
        .click();
      await sent;
    };
    await open();
    await selectFile(firstFile);
    const firstFailure = page.waitForEvent("requestfailed", {
      predicate: isDownload(firstFile),
    });
    await selectFile(secondFile);
    assert.equal((await firstFailure).failure().errorText, "net::ERR_ABORTED");

    const secondFailure = page.waitForEvent("requestfailed", {
      predicate: isDownload(secondFile),
    });
    await selectGroup();
    assert.equal((await secondFailure).failure().errorText, "net::ERR_ABORTED");
  },
);
