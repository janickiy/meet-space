const assert = require("node:assert/strict");
const { randomUUID } = require("node:crypto");
const { test } = require("node:test");
const { chromium } = require("../../../admin/tests/browser/harness.cjs");

// Opt in only on a disposable loopback Vite, API, database, SFU and S3 stack.
// Creates two accounts, a direct call, a meeting, a shared recording and a local recording.
const origin = process.env.MEETSPACE_MEDIA_TEST_ORIGIN;
test(
  "Live browser call, protected conference, second AV source and encrypted recording playback",
  { skip: !origin, timeout: 120_000 },
  async (t) => {
    const url = new URL(origin);
    assert(
      url.origin === origin &&
        url.protocol === "http:" &&
        url.hostname === "127.0.0.1" &&
        url.port,
    );
    const browser = await chromium.launch({
      channel: "chrome",
      args: [
        "--use-fake-device-for-media-stream",
        "--use-fake-ui-for-media-stream",
        "--autoplay-policy=no-user-gesture-required",
        "--disable-background-timer-throttling",
      ],
    });
    t.after(() => browser.close());
    const errors = [];
    /**
     * Ожидает выполнения условия в браузере с ограничением времени.
     *
     * @param page — страница Playwright с тестовым клиентом.
     * @param predicate — проверяемое условие на странице.
     * @param arg — параметр для функции проверки.
     * @param description — описание условия для сообщения о тайм-ауте.
     */
    async function until(page, predicate, arg, description) {
      const deadline = Date.now() + 15000;
      do {
        if (await page.evaluate(predicate, arg)) return;
        await page.waitForTimeout(100);
      } while (Date.now() < deadline);
      throw new Error("Timed out waiting for " + description);
    }
    /**
     * Создаёт тестовый аккаунт, входит в него и дожидается регистрации первого
     * устройства.
     *
     * @param label — отличительная метка участника.
     */
    async function account(label) {
      const page = await browser.newPage({
        serviceWorkers: "block",
        permissions: ["camera", "microphone"],
      });
      page.setDefaultTimeout(15000);
      await page.route("**/*", (route) =>
        new URL(route.request().url()).origin === origin
          ? route.continue()
          : route.abort(),
      );
      page.on("pageerror", (error) => errors.push(error.message));
      page.on("response", (response) => {
        if (response.status() >= 500)
          errors.push([new URL(response.url()).pathname, response.status()]);
      });
      await page.addInitScript(() => {
        window.testPeers = [];
        window.RTCPeerConnection = class extends RTCPeerConnection {
          /**
           * Регистрирует соединение WebRTC для последующего чтения статистики.
           *
           * @param args — аргументы конструктора RTCPeerConnection.
           */
          constructor(...args) {
            super(...args);
            window.testPeers.push(this);
          }
        };
        // Never capture the actual user's screen or system audio.
        /** Создаёт искусственный видеопоток для демонстрации экрана. */
        navigator.mediaDevices.getDisplayMedia = async () => {
          const canvas = document.createElement("canvas");
          canvas.width = 640;
          canvas.height = 360;
          const c = canvas.getContext("2d");
          setInterval(() => {
            c.fillStyle = "blue";
            c.fillRect(0, 0, 640, 360);
            c.fillStyle = "white";
            c.fillText(String(Date.now()), 240, 120);
          }, 65);
          const stream = canvas.captureStream(12);
          const ctx = new AudioContext(),
            oscillator = ctx.createOscillator(),
            sink = ctx.createMediaStreamDestination();
          oscillator.connect(sink);
          oscillator.start();
          await ctx.resume();
          stream.addTrack(sink.stream.getAudioTracks()[0]);
          return stream;
        };
      });
      /**
       * Выполняет POST-запрос к службе аутентификации стенда.
       *
       * @param path — операция относительно /auth/.
       * @param data — данные формы авторизации.
       */
      async function post(path, data) {
        const r = await page.request.post(origin + "/api/v1/auth/" + path, {
          headers: { Origin: origin },
          data,
          maxRedirects: 0,
        });
        assert(r.ok(), path + " HTTP " + r.status());
        return r.json();
      }
      const body = {
        email: randomUUID() + "@example.invalid",
        password: randomUUID() + "!1aA",
      };
      await post("register", { ...body, displayName: label });
      const { user } = await post("login", body);
      await page.goto(origin + "/personal");
      await until(
        page,
        async (id) =>
          !!(await (await import("/src/e2ee/devices.ts")).currentDevice(id)),
        user.id,
        "first device enrollment",
      );
      return { user, page };
    }
    /**
     * Проверяет поступление аудио и видео по статистике входящего RTP.
     *
     * @param page — страница Playwright с тестовым клиентом.
     * @param sources — ожидаемое число источников.
     */
    async function received(page, sources = 1) {
      await until(
        page,
        async (count) => {
          const pc = window.testPeers.find(
            (p) => p.connectionState === "connected",
          );
          if (!pc) return false;
          const stats = [...(await pc.getStats()).values()].filter(
            (s) => s.type === "inbound-rtp",
          );
          return (
            stats.filter((s) => s.kind === "audio" && s.totalAudioEnergy > 0)
              .length >= count &&
            stats.filter((s) => s.kind === "video" && s.framesDecoded > 3)
              .length >= count
          );
        },
        sources,
        "remote audio and video",
      );
    }
    const caller = await account("Media Test Caller");
    const callee = await account("Media Test Peer");
    const users = [caller, callee];
    const a = caller.page,
      b = callee.page;
    const conversation = await a.evaluate(async (peer) => {
      const { api } = await import("/src/api.ts");
      return (await api.createPersonalConversation(peer)).item.id;
    }, callee.user.id);
    await a.goto(origin + "/personal/" + conversation);
    await a
      .getByRole("button", { name: /Позвонить:/ })
      .first()
      .click();
    await b.getByRole("button", { name: "Ответить" }).click();
    for (const { page } of users) {
      await page.getByText("E2EE", { exact: true }).waitFor();
      await page
        .getByRole("button", { name: "Включить камеру" })
        .first()
        .click();
    }
    await Promise.all(users.map(({ page }) => received(page)));
    await a.getByRole("button", { name: "Завершить звонок" }).click();
    await b.getByText("E2EE", { exact: true }).waitFor({ state: "hidden" });

    const meeting = await a.evaluate(async () => {
      const { api } = await import("/src/api.ts");
      const { item } = await api.create({
        title: "Media E2EE test",
        mediaE2ee: true,
      });
      await api.transition(item.id, "start");
      await api.membership(item.id, "join");
      return item;
    });
    assert.equal(meeting.mediaE2ee, true);
    await b.evaluate(
      async (code) => (await import("/src/api.ts")).api.joinInvite(code),
      meeting.inviteCode,
    );
    for (const { page } of users) {
      await page.goto(origin + "/conferences/" + meeting.id);
      await page
        .getByRole("button", {
          name: /Включить камеру и микрофон|Подключить с выбранными устройствами/,
        })
        .click();
      await page
        .getByText("Сквозное шифрование включено", { exact: true })
        .waitFor();
      for (const name of ["Включить микрофон", "Включить камеру"]) {
        const enable = page.getByRole("button", { name, exact: true });
        if (await enable.isVisible()) await enable.click();
      }
    }
    await Promise.all(users.map(({ page }) => received(page)));
    await a.getByRole("button", { name: "Показать экран" }).click();
    await received(b, 2);
    const recordingPath =
      "/api/v1/conferences/" + meeting.id + "/e2ee/recordings";
    const requests = [];
    const marker = Buffer.from("meetspace/local-recording/v1").toString(
      "base64",
    );
    a.on("request", (request) => {
      const path = new URL(request.url()).pathname;
      if (!path.startsWith(recordingPath)) return;
      const body =
        path === recordingPath && request.method() === "POST"
          ? request.postDataJSON()
          : undefined;
      requests.push({ method: request.method(), path, body });
    });

    /**
     * Записывает встречу и проверяет индикацию записи у второго участника.
     *
     * @param audience — режим доступа к записи, включая local для записи на устройстве.
     */
    async function record(audience) {
      const local = audience === "local";
      const indicator = b.getByText("Идёт зашифрованная запись");
      await indicator.waitFor({ state: "hidden" });
      await a.getByRole("button", { name: "Записать встречу" }).click();
      await a
        .locator(".encrypted-recording-setup select")
        .selectOption(audience);
      await a.getByRole("button", { name: "Начать запись" }).click();
      await indicator.waitFor();
      await a.getByRole("button", { name: "Остановить запись" }).waitFor();
      if (local) {
        // Keep the recording running through a real lease renewal.
        await a.waitForResponse(
          (response) =>
            new URL(response.url()).pathname === recordingPath &&
            response.request().method() === "POST" &&
            response.ok(),
          { timeout: 42000 },
        );
      } else await a.waitForTimeout(3300);
      await a.getByRole("button", { name: "Остановить запись" }).click();
      await a
        .getByText(
          local
            ? /Зашифрованная запись сохранена в этом браузере/
            : /Зашифрованная запись сохранена в разделе/,
        )
        .waitFor();
      await indicator.waitFor({ state: "hidden" });
    }
    await record("participants");
    assert(
      requests.some((r) => r.method === "PUT" && r.path.includes("/parts/")),
    );
    assert(
      requests.some((r) => r.method === "POST" && r.path.endsWith("/finish")),
    );
    requests.length = 0;
    await record("local");
    const writes = requests.filter((r) => r.method !== "GET");
    const notices = writes.filter(
      (r) => r.method === "POST" && r.path === recordingPath,
    );
    assert(notices.length >= 2);
    const id = notices[0].body.id;
    for (const { body } of notices) {
      assert.equal(body.id, id);
      assert.equal(body.parts, 0);
      assert.equal(body.data, marker);
      assert(body.signature);
    }
    assert.equal(writes.length, notices.length + 1);
    assert.equal(writes.at(-1).method, "DELETE");
    assert.equal(writes.at(-1).path, recordingPath + "/" + id);

    for (const { page } of users) {
      // A fresh page has no ephemeral group keys. Local playback must work
      // from the owner's vault without downloading any recording parts.
      await page.goto(origin + "/app/recordings");
      const list = page.locator(".encrypted-recording-list");
      const local = list
        .locator("article")
        .filter({ hasText: "В этом браузере" });
      const shared = list
        .locator("article")
        .filter({ hasNotText: "В этом браузере" });
      await shared.first().waitFor();
      if (page === a) await local.waitFor();
      assert.equal(await shared.count(), 1);
      assert.equal(await local.count(), page === a ? 1 : 0);
      for (const row of page === a ? [local, shared] : [shared]) {
        requests.length = 0;
        await row.getByRole("button", { name: "Смотреть" }).click();
        const video = row.locator("video");
        await video.waitFor();
        await video.evaluate(async (element) => {
          element.muted = true;
          await element.play();
        });
        await page.waitForFunction(() => {
          const video = document.querySelector(
            ".encrypted-recording-list video",
          );
          return video?.videoWidth > 0 && video.currentTime > 0;
        });
        if (row === local)
          assert(!requests.some((r) => r.path.includes("/parts/")));
        await row.getByRole("button", { name: "Закрыть" }).click();
      }
    }
    assert.deepEqual(errors, []);
  },
);
