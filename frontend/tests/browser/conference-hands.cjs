const assert = require("node:assert/strict");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, serve } = require("../../../admin/tests/browser/harness.cjs");

test("conference hand queue, keyboard, moderation and responsive controls", async (t) => {
  const server = await serve(path.join(__dirname, "../../dist"));
  t.after(() => server.close());
  const browser = await chromium.launch({ channel: "chrome", headless: true });
  t.after(() => browser.close());
  const conferenceId = crypto.randomUUID();
  const base = "/conferences/" + conferenceId;
  const stamp = new Date().toISOString();
  const members = ["Елена Орлова", "Андрей Петров"].map((displayName, i) => ({
    id: crypto.randomUUID(),
    conferenceId,
    userId: crypto.randomUUID(),
    displayName,
    role: i ? "participant" : "owner",
    admissionState: "admitted",
    status: "joined",
    createdAt: stamp,
    updatedAt: stamp,
    joinedAt: stamp,
    microphoneEnabled: false,
    cameraEnabled: false,
    connections: 1,
    online: true,
    connectionIds: [crypto.randomUUID()],
  }));
  const meeting = {
    id: conferenceId,
    ownerId: members[0].userId,
    status: "active",
    title: "Встреча команды",
    startedAt: stamp,
    createdAt: stamp,
    updatedAt: stamp,
  };
  const snapshots = [],
    requests = [],
    errors = [];
  let rejectNext = false;
  /**
   * Открывает конференцию для участника и связывает страницу с тестовым каналом событий.
   *
   * @param self — участник с ролью и идентификаторами сессий.
   */
  async function participant(self) {
    const page = await browser.newPage({
      viewport: { width: 1366, height: 840 },
    });
    page.setDefaultTimeout(5000);
    page.on("pageerror", (e) => errors.push(e.message));
    const user = {
      id: self.userId,
      email: "meet@example.test",
      authSource: "local",
      displayName: self.displayName,
      createdAt: stamp,
      updatedAt: stamp,
    };
    await page.route("**/api/v1/**", (route) => {
      const endpoint = new URL(route.request().url()).pathname.slice(
        "/api/v1".length,
      );
      /**
       * Отвечает на перехваченный запрос участника.
       *
       * @param json — данные для ответа в формате JSON.
       */
      const send = (json) => route.fulfill({ json });
      if (endpoint === "/auth/refresh")
        return send({
          accessToken: "test",
          tokenType: "Bearer",
          expiresIn: 900,
          user,
        });
      if (endpoint === "/auth/me") return send({ user });
      if (endpoint.endsWith("/ws-ticket"))
        return send({ ticket: "test", expiresAt: stamp });
      if (endpoint === "/notifications/events")
        return route.fulfill({ status: 204 });
      if (endpoint === "/calls/active") return send({ item: null });
      if (endpoint.endsWith("/chat/read"))
        return send({ item: { lastReadMessageId: null, unreadCount: 0 } });
      if (endpoint === base) return send({ item: meeting });
      if (endpoint === base + "/participants/me") return send({ item: self });
      if (endpoint === base + "/participants") return send({ items: members });
      if (endpoint === base + "/e2ee") return send({ enabled: false });
      if (endpoint === "/webrtc/config") return send({ iceServers: [] });
      return send({ items: [], nextCursor: null, unreadCount: 0 });
    });
    await page.routeWebSocket(/\/api\/v1\/.*ws\?ticket=/, (socket) => {
      if (!socket.url().includes(base)) return;
      /**
       * Передаёт событие конференции в WebSocket клиента.
       *
       * @param type — тип события.
       * @param data — полезная нагрузка.
       * @param replyTo — идентификатор исходной команды при отправке ответа.
       */
      const send = (type, data, replyTo) =>
        socket.send(
          JSON.stringify({
            version: 1,
            id: crypto.randomUUID(),
            timestamp: stamp,
            conferenceId,
            type,
            data,
            replyTo,
          }),
        );
      /** Публикует текущий список участников с очередью поднятых рук. */
      const snapshot = () =>
        send("conference.state", {
          connectionId: self.connectionIds[0],
          participantId: self.id,
          status: "active",
          participants: members,
        });
      snapshots.push(snapshot);
      socket.onMessage((raw) => {
        const { id, type, data } = JSON.parse(raw);
        if (type === "media.join") {
          send(
            "media.joined",
            {
              mediaPeerId: crypto.randomUUID(),
              workerId: "test",
              maxPeers: 2,
              tracks: [],
              iceServers: [],
            },
            id,
          );
          return;
        }
        if (type !== "hand.set") return;
        requests.push(data);
        if (rejectNext) {
          rejectNext = false;
          send("error", { code: "hand_forbidden" }, id);
          return;
        }
        for (const p of members) {
          if (data.all || p.id === (data.participantId ?? self.id))
            p.handRaisedAt = data.raised ? Date.now() : undefined;
        }
        send("ack", {}, id);
        snapshots.forEach((publish) => publish());
      });
      snapshot();
    });
    await page.goto(server.url + base);
    await page.waitForSelector(".room-hand-control:enabled");
    return page;
  }
  const [owner, guest] = await Promise.all(members.map(participant));
  /**
   * Находит кнопку поднятия руки.
   *
   * @param page — страница Playwright с тестовым клиентом.
   */
  const hand = (page) => page.locator(".room-hand-control");
  /**
   * Ожидает подтверждения положения руки и доступности кнопки.
   *
   * @param page — страница Playwright с тестовым клиентом.
   * @param value — ожидаемый признак поднятой руки.
   */
  const raised = (page, value) =>
    page.waitForSelector(`.room-hand-control[aria-pressed="${value}"]:enabled`);
  /**
   * Находит кнопку списка участников.
   *
   * @param page — страница Playwright с тестовым клиентом.
   */
  const panel = (page) => page.locator(".room-participants-control");
  /**
   * Сохраняет снимок состояния конференции после отрисовки, если задан каталог снимков.
   *
   * @param page — страница Playwright с тестовым клиентом.
   * @param name — имя снимка.
   */
  const shot = async (page, name) => {
    if (process.env.MS_TEST_SHOTS) {
      await page.evaluate(
        () =>
          new Promise((resolve) =>
            requestAnimationFrame(() => requestAnimationFrame(resolve)),
          ),
      );
      await page.screenshot({
        fullPage: true,
        path: path.join(process.env.MS_TEST_SHOTS, name + ".png"),
      });
    }
  };
  await guest.setViewportSize({ width: 390, height: 840 });
  const beforeMedia = await guest
    .locator(".conference-control-bar > .button")
    .evaluateAll((buttons) =>
      buttons.map((button) => button.getBoundingClientRect().top),
    );
  assert.equal(new Set(beforeMedia).size, 2);
  assert.equal(beforeMedia.at(-2), beforeMedia.at(-1));
  await guest.setViewportSize({ width: 1366, height: 840 });
  // Только синтетическая звуковая дорожка, без доступа к камере и микрофону.
  await guest.evaluate(() => {
    /** Подменяет захват микрофона синтетическим тоном для проверки индикации речи. */
    navigator.mediaDevices.getUserMedia = async () => {
      const context = new AudioContext();
      const tone = context.createOscillator();
      const sink = context.createMediaStreamDestination();
      tone.connect(sink);
      tone.start();
      await context.resume();
      return sink.stream;
    };
  });
  await guest.getByText("Включить камеру и микрофон", { exact: true }).click();
  const speaker = guest.locator(".media-tile-local.media-tile-speaking");
  await speaker.waitFor();
  const frame = await speaker.evaluate((tile) => {
    const border = getComputedStyle(tile, "::after");
    const microphone = getComputedStyle(
      tile.querySelector(".media-microphone-speaking svg"),
    );
    return [
      border.borderColor,
      border.opacity,
      border.animationName,
      microphone.animationName,
    ];
  });
  assert.deepEqual(frame, [
    "rgb(66, 216, 139)",
    "1",
    "none",
    "conference-mic-pulse",
  ]);
  await shot(guest, "speaker");
  await hand(guest).click();
  await raised(guest, true);
  await owner
    .locator(".room-hand-notice")
    .getByText(/Андрей Петров/)
    .waitFor();
  await owner.locator(".media-tile-hand").waitFor();
  assert.equal(await panel(owner).locator(".room-hand-count").innerText(), "1");
  await panel(owner).click();
  await owner.getByRole("textbox", { name: "Поиск участника" }).press("h");
  assert.deepEqual(requests, [{ raised: true }]);
  await owner.getByRole("textbox", { name: "Поиск участника" }).clear();
  await owner.keyboard.press("Tab");
  await owner.keyboard.press("h");
  await raised(owner, true);
  await guest.locator('.room-hand-count:text-is("2")').waitFor();
  const rows = owner.locator(".room-participant-row");
  assert.match(await rows.first().innerText(), /Андрей Петров/);
  assert.match(await rows.last().innerText(), /В очереди · 2/);
  await shot(owner, "organizer");
  await shot(guest, "desktop");
  for (const width of [1366, 800, 768, 390, 320]) {
    await guest.setViewportSize({ width, height: 840 });
    const boxes = await guest
      .locator(".conference-control-bar > .button")
      .evaluateAll((buttons) =>
        buttons.map((button) => button.getBoundingClientRect().toJSON()),
      );
    assert.equal(boxes.length, 8);
    assert.equal(
      new Set(boxes.map((box) => box.top)).size,
      width < 768 ? 2 : 1,
    );
    assert.ok(boxes.every((box) => box.x >= 0 && box.right <= width));
    const [chat, exit] = boxes.slice(-2);
    assert.ok(
      exit.x - chat.right >= (width < 768 ? 12 : 20) - 1,
      JSON.stringify(boxes),
    );
    if (width === 390 || width === 320) await shot(guest, "mobile-" + width);
  }
  await panel(guest).click();
  assert.equal(
    await guest.getByRole("button", { name: "Опустить все руки" }).count(),
    0,
  );
  assert.equal(
    await guest.getByRole("button", { name: /Опустить руку — Елена/ }).count(),
    0,
  );
  await owner.getByRole("button", { name: /Опустить руку — Андрей/ }).click();
  await raised(guest, false);
  await owner.locator('.room-hand-count:text-is("1")').waitFor();
  assert.deepEqual(requests.at(-1), {
    participantId: members[1].id,
    raised: false,
  });
  assert.equal(await owner.locator(".media-tile-hand").innerText(), "1");
  await guest.getByRole("button", { name: "Закрыть панель встречи" }).click();
  await hand(guest).click();
  await raised(guest, true);
  await owner.locator('.room-hand-count:text-is("2")').waitFor();
  await owner.getByRole("button", { name: "Опустить все руки" }).click();
  await Promise.all([raised(guest, false), raised(owner, false)]);
  assert.deepEqual(requests.at(-1), { raised: false, all: true });
  assert.equal(await owner.locator(".media-tile-hand").count(), 0);
  rejectNext = true;
  await hand(guest).click();
  await guest
    .locator(".room-hand-notice", { hasText: /Недостаточно прав/ })
    .waitFor();
  await raised(guest, false);
  await hand(guest).click();
  await raised(guest, true);
  await hand(guest).click();
  await raised(guest, false);
  assert.deepEqual(requests.at(-1), { raised: false });
  await hand(guest).click();
  await owner.locator(".media-tile-hand").waitFor();
  members[1].online = false;
  snapshots.forEach((publish) => publish());
  await owner.locator(".media-tile-hand").waitFor({ state: "detached" });
  assert.equal(await owner.locator(".room-hand-count").count(), 0);
  await owner.locator(".room-hand-notice:empty").waitFor({ state: "attached" });
  assert.deepEqual(errors, []);
});
