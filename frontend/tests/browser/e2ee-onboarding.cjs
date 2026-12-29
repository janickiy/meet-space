// Production bundle and isolated browser profiles. Only the API is simulated.
const assert = require("node:assert/strict");
const { randomUUID } = require("node:crypto");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, serve } = require("../../../admin/tests/browser/harness.cjs");
const { fixture } = require("./fixtures/e2ee.cjs");

test(
  "First login, automatic first session, consent, Passkey recovery and encrypted history in the web UI",
  { timeout: 90000 },
  async (t) => {
    const server = await serve(path.join(__dirname, "../../dist"));
    t.after(() => server.close());
    const origin = server.url.replace("127.0.0.1", "localhost");
    const browser = await chromium.launch({
      channel: "chrome",
      headless: true,
    });
    t.after(() => browser.close());
    const alice = randomUUID(),
      bob = randomUUID(),
      conversation = randomUUID();
    const api = fixture([alice, bob], conversation, true);
    const errors = [],
      records = new Map(),
      requests = [];
    const base = "/conversations/" + conversation;
    const url = origin + "/personal/" + conversation;
    const stamp = new Date().toISOString();
    let simulateLoss = true;
    const marker = "test-" + randomUUID();
    async function profile(userId) {
      const context = await browser.newContext({ serviceWorkers: "block" });
      const user = {
        id: userId,
        displayName: userId === alice ? "Анна" : "Борис",
        email: "test@example.test",
        authSource: "local",
        createdAt: stamp,
        updatedAt: stamp,
      };
      const direct = {
        id: conversation,
        type: "direct",
        e2eeEnabled: true,
        peer: {
          id: userId === alice ? bob : alice,
          displayName: userId === alice ? "Борис" : "Анна",
        },
        historyClearedThrough: 0,
        createdAt: stamp,
        updatedAt: stamp,
        unreadCount: 0,
        notificationsEnabled: true,
      };
      context.setDefaultTimeout(7500);
      context.on("page", (p) =>
        p.on("pageerror", (error) => errors.push(error)),
      );
      await context.routeWebSocket(/\/api\/v1\/ws\?ticket=/, () => {});
      await context.route("**/api/v1/**", async (route) => {
        const req = route.request(),
          method = req.method();
        const endpoint = new URL(req.url()).pathname.slice("/api/v1".length);
        requests.push(req.url(), req.postData() || "");
        const send = (json) => route.fulfill({ json });
        try {
          if (endpoint === "/auth/refresh")
            return send({
              user,
              accessToken: userId,
              expiresIn: 900,
              tokenType: "Bearer",
            });
          if (endpoint === "/auth/me") return send({ user });
          if (endpoint === "/ws-ticket")
            return send({ ticket: randomUUID(), expiresAt: stamp });
          if (endpoint === "/calls/active") return send({ item: null });
          if (endpoint === "/notifications/events")
            return route.fulfill({ status: 204 });
          if (endpoint === "/conversations")
            return send({ items: [direct], nextCursor: null, unreadCount: 0 });
          if (endpoint === base) return send({ item: direct });
          if (endpoint.endsWith("/chat/read"))
            return send({
              item: { lastReadMessageId: api.items.at(-1)?.id, unreadCount: 0 },
            });
          if (endpoint.startsWith("/e2ee/sync/")) {
            const [, , , kind, id] = endpoint.split("/");
            const prefix = userId + "/" + kind + "/";
            const key = prefix + id;
            if (!id)
              return send({
                items: [...records]
                  .filter(([k]) => k.startsWith(prefix))
                  .map(([, r]) => ({
                    id: r.id,
                    revision: r.revision,
                    deviceId: r.deviceId,
                    updatedAt: r.updatedAt,
                  })),
              });
            if (method === "PUT") {
              records.set(key, {
                ...req.postDataJSON(),
                id,
                updatedAt: new Date().toISOString(),
              });
              return route.fulfill({ status: 204 });
            }
            if (method === "DELETE") {
              records.delete(key);
              return route.fulfill({ status: 204 });
            }
            return records.has(key)
              ? send(records.get(key))
              : route.fulfill({ status: 404, json: {} });
          }
          if (
            endpoint === "/e2ee/devices" ||
            endpoint.startsWith(base + "/messages") ||
            endpoint.startsWith(base + "/e2ee")
          ) {
            const data = api.respond(req, userId);
            // Simulate a connection drop after the server saved the enrollment.
            if (
              simulateLoss &&
              method === "POST" &&
              endpoint === "/e2ee/devices"
            ) {
              simulateLoss = false;
              return route.abort();
            }
            return data === null
              ? route.fulfill({ status: 403, json: {} })
              : send(data);
          }
          return send({ items: [], nextCursor: null, unreadCount: 0 });
        } catch (e) {
          errors.push(e);
          return route.fulfill({ status: 500, json: {} });
        }
      });
      const page = await context.newPage();
      await page.goto(url);
      return page;
    }
    const button = (page, name) =>
      page.getByRole("button", { name, exact: true });
    const lock = (page) => button(page, "Сквозное шифрование включено").click();
    const composer = (page) => page.getByRole("textbox", { name: "Сообщение" });
    const panel = (page) => page.locator(".encryption-panel");
    const copies = (page) =>
      panel(page).locator("summary").filter({ hasText: "История сообщений" });
    const recorded = (kind) =>
      [...records.keys()].filter((k) => k.startsWith(alice + "/" + kind + "/"))
        .length;
    const first = await profile(alice);
    await first
      .getByText("Не удалось подключить шифрование.", { exact: false })
      .waitFor();
    const tab = await first.context().newPage();
    await Promise.all([tab.goto(url), first.reload()]);
    await Promise.all([composer(first).waitFor(), composer(tab).waitFor()]);
    await tab.close();
    assert.equal(api.devices.get(alice).length, 1);
    await first.getByText(/Ждём, пока все участники/).waitFor();
    const peer = await profile(bob);
    await composer(peer).waitFor();
    await composer(first).fill(marker);
    const sent = first.waitForResponse(
      (r) =>
        r.request().method() === "POST" && r.url().endsWith(base + "/messages"),
    );
    await button(first, "Отправить").click();
    assert.ok((await sent).ok());
    await first.getByText(marker, { exact: true }).first().waitFor();
    assert.equal(api.sessions.size, 1);
    await peer.reload();
    await peer.getByText(marker, { exact: true }).first().waitFor();
    await lock(first);
    await panel(first).getByText("Ключ доступа", { exact: true }).click();
    await button(first, "Создать ключ доступа").waitFor();
    assert.equal(await panel(first).locator(".encryption-code").count(), 0);
    assert.equal(records.size, 0);
    const cdp = await first.context().newCDPSession(first);
    await cdp.send("WebAuthn.enable");
    await cdp.send("WebAuthn.addVirtualAuthenticator", {
      options: {
        protocol: "ctap2",
        ctap2Version: "ctap2_1",
        transport: "internal",
        hasResidentKey: true,
        hasUserVerification: true,
        isUserVerified: true,
        automaticPresenceSimulation: true,
        hasPrf: true,
      },
    });
    await button(first, "Создать ключ доступа").click();
    await panel(first)
      .getByText(/Ключ доступа готов/)
      .waitFor();
    assert.equal(recorded("recovery"), 1);
    assert.equal(recorded("chunk"), 0);
    assert.equal(recorded("backup"), 0);
    await copies(first).click();
    await panel(first)
      .getByRole("checkbox", { name: /Разрешаю/ })
      .check();
    await panel(first)
      .getByText(/Последняя копия/)
      .waitFor();
    assert.equal(recorded("backup"), 1);
    assert.equal(recorded("chunk"), 1);
    await panel(first)
      .getByText("Сохранить резервный ключ", { exact: true })
      .click();
    await button(first, "Показать резервный ключ").click();
    const recovery = await panel(first)
      .locator(".encryption-code code")
      .innerText();
    assert.ok(recovery.length > 32);
    // A new local profile with the original OS authenticator, but no IndexedDB.
    await first.goto("about:blank");
    await cdp.send("Storage.clearDataForOrigin", {
      origin,
      storageTypes: "indexeddb",
    });
    await first.goto(url);
    await first.getByText(/Подтвердите этот браузер/).waitFor();
    assert.equal(api.devices.get(alice).length, 1);
    await lock(first);
    await button(first, "Показать QR-код").waitFor();
    await button(first, "Восстановить через Passkey").click();
    await panel(first)
      .getByText(/Доступ восстановлен/)
      .waitFor();
    assert.equal(api.devices.get(alice).length, 2);
    await copies(first).click();
    assert.equal(
      await panel(first)
        .getByRole("checkbox", { name: /Разрешаю/ })
        .isChecked(),
      false,
    );
    await button(first, "Восстановить").click();
    await panel(first)
      .getByText(/Восстановлено сообщений — 1/)
      .waitFor();
    await first.reload();
    await first.getByText(marker, { exact: true }).first().waitFor();
    const manual = await profile(alice);
    await manual.setViewportSize({ width: 380, height: 800 });
    await manual.getByText(/Подтвердите этот браузер/).waitFor();
    await lock(manual);
    await panel(manual).getByText("Использовать резервный ключ").click();
    const input = panel(manual).locator("input[type=password]");
    await input.fill("wrong");
    await button(manual, "Восстановить по ключу").click();
    await panel(manual)
      .getByText(/Ключ восстановления не подходит/)
      .waitFor();
    assert.equal(api.devices.get(alice).length, 2);
    await input.fill(recovery);
    await button(manual, "Восстановить по ключу").click();
    await panel(manual)
      .getByText(/Доступ восстановлен/)
      .waitFor();
    assert.equal(api.devices.get(alice).length, 3);
    assert.ok(
      await panel(manual).evaluate(
        (el) => el.scrollWidth <= el.clientWidth + 1,
      ),
    );
    assert.ok(
      !requests.some((r) => r.includes(marker) || r.includes(recovery)),
    );
    assert.deepEqual(errors, []);
  },
);
