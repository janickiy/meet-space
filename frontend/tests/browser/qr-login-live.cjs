const assert = require("node:assert/strict");
const { test } = require("node:test");
const { chromium } = require("../../../admin/tests/browser/harness.cjs");
const { randomUUID } = require("node:crypto");

// Explicitly opt in only on a disposable loopback Vite/Go/Postgres stack.
// The test registers two users and creates one encrypted direct conversation.
const origin = process.env.MEETSPACE_QR_TEST_ORIGIN;
test(
  "Live browser QR login, encrypted history and direct typing in both directions",
  { skip: !origin, timeout: 90000 },
  async (t) => {
    const url = new URL(origin);
    assert(
      url.origin === origin &&
        url.protocol === "http:" &&
        url.hostname === "127.0.0.1" &&
        url.port,
      "Expected http://127.0.0.1:<vite-port> without a path",
    );
    const browser = await chromium.launch({
      channel: "chrome",
      headless: true,
    });
    t.after(() => browser.close());
    const marker = "QR encrypted history " + randomUUID();
    const errors = [];
    /**
     * Открывает изолированный браузерный профиль с проверкой запросов входа по QR-коду.
     */
    async function page() {
      const ctx = await browser.newContext({ serviceWorkers: "block" });
      const p = await ctx.newPage();
      p.setDefaultTimeout(15000);
      p.on("response", (r) => {
        const path = new URL(r.url()).pathname;
        if (path.startsWith("/api/v1/") && r.status() >= 500)
          errors.push([path, r.status()]);
        if (r.request().postData()?.includes(marker))
          errors.push("plaintext message in HTTP request");
      });
      p.on("pageerror", (e) => errors.push(e.message));
      await p.route("**/*", (route) =>
        new URL(route.request().url()).origin === origin
          ? route.continue()
          : route.abort(),
      );
      return p;
    }
    /**
     * Повторяет проверку на странице до успеха или истечения тайм-аута.
     *
     * @param page — страница Playwright с тестовым клиентом.
     * @param cb — функция проверки в контексте страницы.
     * @param arg — значение для функции проверки.
     */
    async function until(page, cb, arg) {
      const begin = Date.now();
      do {
        if (await page.evaluate(cb, arg)) return;
        await new Promise((resolve) => setTimeout(resolve, 200));
      } while (Date.now() - begin < 13000);
      throw Error(
        "Local device or encrypted history did not become available in time",
      );
    }
    /**
     * Создаёт тестовый аккаунт для проверки входа и синхронизации по QR-коду.
     *
     * @param label — метка участника теста.
     */
    async function account(label) {
      const p = await page();
      const body = {
        email: "qr-" + randomUUID() + "@example.invalid",
        password: randomUUID() + "u!A",
      };
      /**
       * Отправляет на стенд запрос регистрации или входа.
       *
       * @param action — название операции авторизации.
       * @param data — поля запроса.
       */
      async function post(action, data) {
        const r = await p.request.post(origin + "/api/v1/auth/" + action, {
          headers: { Origin: origin },
          data,
          maxRedirects: 0,
        });
        if (!r.ok())
          throw Error(
            action + ": " + r.status() + " " + (await r.json()).message,
          );
        return await r.json();
      }
      await post("register", { ...body, displayName: "QR Fixture " + label });
      const { user } = await post("login", body);
      await p.goto(origin + "/app/settings");
      await until(
        p,
        async (id) =>
          !!(await (await import("/src/e2ee/devices.ts")).currentDevice(id)),
        user.id,
      );
      return { p, user };
    }
    const trusted = await account("trusted");
    const peer = await account("peer");
    const p = trusted.p;
    const cid = await p.evaluate(
      async ({ uid, peer, marker }) => {
        const { api } = await import("/src/api.ts");
        const { sendEncrypted } = await import("/src/e2ee/chat.ts");
        const { item } = await api.createPersonalConversation(peer);
        await sendEncrypted(
          uid,
          item.id,
          {
            text: marker,
            clientRequestId: crypto.randomUUID(),
            attachmentIds: [],
          },
          [],
        );
        return item.id;
      },
      { uid: trusted.user.id, peer: peer.user.id, marker },
    );

    // Both clients have real sessions and a shared encrypted conversation.
    /**
     * Ожидает статус «Онлайн» в заголовке открытого чата.
     *
     * @param tab — вкладка с перепиской.
     */
    const online = (tab) =>
      tab
        .locator(".personal-header")
        .getByText("Онлайн", { exact: true })
        .waitFor();
    await Promise.all(
      [p, peer.p].map((tab) => tab.goto(origin + "/personal/" + cid)),
    );
    await Promise.all([online(p), online(peer.p)]);
    for (const [writer, reader] of [
      [p, peer.p],
      [peer.p, p],
    ]) {
      const field = writer.getByRole("textbox", {
        name: "Сообщение",
        exact: true,
      });
      /**
       * Заполняет поле сообщения и ожидает подтверждения отправки статуса набора.
       *
       * @param text — текст черновика.
       */
      const sendTyping = async (text) => {
        const [response] = await Promise.all([
          writer.waitForResponse((r) => r.url().endsWith("/typing")),
          field.fill(text),
        ]);
        assert.equal(response.status(), 204);
        assert.deepEqual(response.request().postDataJSON(), { typing: !!text });
      };
      await sendTyping(marker);
      const header = reader.locator(".personal-header");
      await header.locator(".personal-peer-typing").waitFor({ timeout: 3000 });
      assert.equal(
        await header.getByText("Онлайн", { exact: true }).count(),
        0,
      );
      assert.equal(
        await writer.locator(".personal-header .personal-peer-typing").count(),
        0,
      );
      await sendTyping("");
      await online(reader);
    }

    /**
     * Проверяет сведения о подключённых устройствах и получает время входа.
     *
     * @param page — страница Playwright с тестовым клиентом.
     * @param expected — ожидаемое число устройств.
     */
    async function deviceLogins(page, expected) {
      if (page.url() === origin + "/app/settings#devices") await page.reload();
      else await page.goto(origin + "/app/settings#devices");
      const rows = page.locator(".linked-device");
      await rows.nth(expected - 1).waitFor();
      assert.equal(await rows.count(), expected);
      assert.equal(await rows.first().getByText("Это устройство").count(), 1);
      const logins = [];
      for (const row of await rows.all()) {
        const details = await row.innerText();
        assert.match(details, /Chrome \d+/);
        assert.match(details, /127\.0\.0\.1/);
        const date = await row.locator("time").getAttribute("datetime");
        assert(Number.isFinite(Date.parse(date)));
        logins.push(date);
      }
      return logins;
    }
    const [trustedLogin] = await deviceLogins(p, 1);
    for (const direction of ["new", "trusted"]) {
      await p
        .getByText("Подключить устройство по QR-коду", { exact: true })
        .click();
      const fresh = await page();
      await fresh.goto(origin + "/login");
      const source = direction === "new" ? fresh : p;
      const scanner = direction === "new" ? p : fresh;
      const btn = direction === "new" ? "Вход по QR-коду" : "Подключить";
      await source.getByText(btn, { exact: true }).click();
      const image = await source.locator(".pairing-qr").screenshot();
      if (direction === "new") {
        assert.equal(
          await scanner
            .locator('.pairing input[type="file"], .pairing video')
            .count(),
          0,
        );
        const link = await scanner.evaluate(async (data) => {
          const file = new File(
            [Uint8Array.from(atob(data), (c) => c.charCodeAt(0))],
            "qr.png",
            { type: "image/png" },
          );
          return (await import("/src/e2ee/Pairing.tsx")).readFile(file);
        }, image.toString("base64"));
        assert(link?.startsWith(origin + "/app/settings#ms-request="));
        // A phone camera opens the QR link as a fresh document.
        await scanner.goto("about:blank");
        await scanner.goto(link);
      } else {
        await scanner
          .locator('.pairing input[type="file"]')
          .last()
          .setInputFiles({
            name: "qr.png",
            mimeType: "image/png",
            buffer: image,
          });
        await scanner.getByText("Продолжить", { exact: true }).click();
      }
      const a = await p.locator(".pairing-fingerprint").textContent();
      assert.equal(
        await p
          .getByRole("tab", { name: "Мои устройства" })
          .getAttribute("aria-selected"),
        "true",
      );
      const b = await fresh.locator(".pairing-fingerprint").textContent();
      assert.equal(a, b);
      // Only a scanned link carries a one-time fragment that must be cleared.
      assert.equal(
        await p.evaluate(() => location.hash),
        direction === "new" ? "" : "#devices",
      );
      assert(a);
      assert.equal(
        (await fresh.context().cookies()).filter(
          (c) => c.name === "meetrix_session",
        ).length,
        0,
      );
      await p.getByText("Коды совпадают, подключить", { exact: true }).click();
      await fresh.getByText("Подтвердить вход", { exact: true }).waitFor();
      assert(
        (await fresh.locator(".login-pairing").innerText()).includes(
          trusted.user.email,
        ),
      );
      await fresh.getByText("Подтвердить вход", { exact: true }).click();
      await fresh.waitForURL((url) => url.pathname !== "/login");
      await until(
        fresh,
        async (id) =>
          Object.keys(
            (await (await import("/src/e2ee/backup.ts")).confirmedHistory(id))
              .records,
          ).length === 1,
        trusted.user.id,
      );
      const result = await fresh.evaluate(
        async ({ id, cid, marker }) => {
          const { api } = await import("/src/api.ts");
          const { currentDevice, authority } =
            await import("/src/e2ee/devices.ts");
          const { readHistoryPage } = await import("/src/e2ee/chat.ts");
          const user = (await api.me()).user;
          return {
            correct: user.id === id,
            device: !!(await currentDevice(id)),
            noAuthority: !(await authority(id)),
            opened: (await readHistoryPage(id, cid)).items[0]?.text === marker,
          };
        },
        { id: trusted.user.id, cid, marker },
      );

      assert.deepEqual(result, {
        correct: true,
        device: true,
        noAuthority: true,
        opened: true,
      });
      assert(
        (await fresh.context().cookies()).some(
          (c) => c.name === "meetrix_session" && c.httpOnly,
        ),
      );
      const count = direction === "new" ? 2 : 3;
      const freshLogins = await deviceLogins(fresh, count);
      const trustedLogins = await deviceLogins(p, count);
      assert.equal(trustedLogins[0], trustedLogin);
      assert.equal(freshLogins[0], trustedLogins[1]);
      assert.notEqual(freshLogins[0], trustedLogin);
      assert.deepEqual(freshLogins.toSorted(), trustedLogins.toSorted());
      await fresh.reload();
      await until(
        fresh,
        async ({ id, cid, marker }) => {
          const { api } = await import("/src/api.ts");
          const { readHistoryPage } = await import("/src/e2ee/chat.ts");
          try {
            return (
              (await api.me()).user.id === id &&
              (await readHistoryPage(id, cid)).items[0]?.text === marker
            );
          } catch {
            return false;
          }
        },
        { id: trusted.user.id, cid, marker },
      );
    }
    assert.deepEqual(errors, []);
  },
);
