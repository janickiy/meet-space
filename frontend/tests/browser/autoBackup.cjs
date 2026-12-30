const assert = require("node:assert/strict");
const { randomUUID, createPublicKey, verify } = require("node:crypto");
const path = require("node:path");
const { test } = require("node:test");
const { chromium } = require("../../../admin/tests/browser/harness.cjs");

// The HTTP fixture verifies the exact signed transcript independently with
// Node's Ed25519 implementation. Encryption and vaults run in separate browsers.
test(
  "Encrypted history sync is opt-in, atomic and recoverable on another trusted device",
  { timeout: 90000 },
  async (t) => {
    const { createServer } = await import("vite");
    const server = await createServer({
      root: path.resolve(__dirname, "../.."),
      configFile: false,
      appType: "custom",
      server: { host: "127.0.0.1", port: 0, hmr: false },
      optimizeDeps: { include: ["ts-mls"] },
      logLevel: "error",
    });
    t.after(() => server.close());
    await server.listen();
    const origin = "http://127.0.0.1:" + server.httpServer.address().port;
    const browser = await chromium.launch({
      channel: "chrome",
      headless: true,
    });
    t.after(() => browser.close());
    const userId = randomUUID(),
      conversation = randomUUID(),
      marker = "private-" + randomUUID();
    const devices = [],
      errors = [],
      records = { chunk: new Map(), backup: new Map() };
    /** Возвращает текущие серверные записи резервных копий на тестовом стенде. */
    const live = () => [...records.backup.values()];
    /**
     * Декодирует манифест резервной копии из записи синхронизации.
     *
     * @param item — сохранённая запись с полем data в Base64.
     */
    const manifest = (item) =>
      JSON.parse(Buffer.from(item.data, "base64").toString("utf8"));
    /**
     * Оставляет только открытые метаданные копии для списка архивов.
     *
     * @param item — запись с идентификаторами копии и устройства, ревизией и датой
     *   обновления.
     */
    const info = ({ id, deviceId, revision, updatedAt }) => ({
      id,
      deviceId,
      revision,
      updatedAt,
    });
    let key,
      requests = 0,
      publicationFailure;

    /**
     * Обслуживает тестовый API синхронизации и проверяет авторизацию запросов.
     *
     * @param route — перехваченный маршрут Playwright.
     * @param request — исходный запрос клиента.
     * @param endpoint — путь операции синхронизации.
     */
    function respond(route, request, endpoint) {
      assert.equal(request.headers().authorization, "Bearer " + userId);
      const method = request.method();
      const body = method === "GET" ? null : request.postDataJSON();
      if (endpoint === "/api/v1/e2ee/devices") {
        if (method === "GET")
          return route.fulfill({
            json: { rootKey: devices[0]?.rootKey || "", devices },
          });
        assert.equal(method, "POST");
        devices.push({ ...body, userId });
        return route.fulfill({ json: {} });
      }
      requests++;
      const [, kind, id] = endpoint.match(
        /^\/api\/v1\/e2ee\/sync\/(backup|chunk)(?:\/([0-9a-f-]{36}))?$/,
      );
      const store = records[kind];
      if (!id)
        return route.fulfill({
          json: { items: [...store.values()].map(info) },
        });
      const previous = store.get(id);
      if (method === "GET")
        return previous
          ? route.fulfill({ json: previous })
          : route.fulfill({ status: 404, json: {} });
      const { deviceId, revision, signature, data = "" } = body;
      assert.ok(devices.some((d) => d.deviceId === deviceId));
      assert.ok(!request.postData().includes(key.code));
      const transcript = [
        "meetspace/sync/v1",
        userId,
        kind,
        id,
        deviceId,
        revision,
        data,
      ].join("\n");
      const publicKey = createPublicKey({
        format: "jwk",
        key: {
          kty: "OKP",
          crv: "Ed25519",
          x: Buffer.from(key.rootKey, "base64").toString("base64url"),
        },
      });
      assert.ok(
        verify(
          null,
          Buffer.from(transcript),
          publicKey,
          Buffer.from(signature, "base64"),
        ),
      );
      if (method === "DELETE") {
        assert.equal(revision, previous.revision);
        if (kind === "chunk")
          assert.ok(
            !live().some((m) => manifest(m).chunks.some((c) => c.id === id)),
            "deleted a live chunk",
          );
        store.delete(id);
        return route.fulfill({ status: 204 });
      }
      assert.equal(method, "PUT");
      assert.equal(revision, (previous?.revision || 0) + 1);
      const decoded = Buffer.from(data, "base64");
      assert.ok(!decoded.includes(marker));
      assert.ok(!decoded.includes(key.code));
      assert.ok(decoded.length <= 600 * 1024);
      if (kind === "chunk") assert.equal(revision, 1);
      if (kind === "backup") {
        assert.ok(manifest(body).chunks.every((c) => records.chunk.has(c.id)));
        if (publicationFailure === "before") {
          publicationFailure = undefined;
          return route.fulfill({ status: 409, json: {} });
        }
      }
      store.set(id, { ...body, id, updatedAt: new Date().toISOString() });
      if (kind === "backup" && publicationFailure === "after") {
        publicationFailure = undefined;
        return route.fulfill({ status: 503, json: {} });
      }
      return route.fulfill({ status: 204 });
    }
    /** Открывает изолированный профиль для теста синхронизации истории. */
    async function connect() {
      const context = await browser.newContext({ serviceWorkers: "block" });
      const page = await context.newPage();
      page.on("pageerror", (error) => errors.push(error));
      await page.route("**/*", async (route) => {
        const request = route.request(),
          url = new URL(request.url());
        if (url.origin !== origin) return route.abort();
        if (url.pathname === "/fixture")
          return route.fulfill({
            contentType: "text/html",
            body: "<main></main>",
          });
        if (!url.pathname.startsWith("/api/")) return route.continue();
        try {
          return await respond(route, request, url.pathname);
        } catch (error) {
          errors.push(error);
          return route.fulfill({ status: 500, json: {} });
        }
      });
      await page.goto(origin + "/fixture");
      key = await page.evaluate(
        async ({ userId, key, conversation, marker }) => {
          const { configureAuth } = await import("/src/api.ts");
          const devices = await import("/src/e2ee/devices.ts");
          const backup = await import("/src/e2ee/autoBackup.ts");
          const vault = await import("/src/e2ee/vault.ts");
          configureAuth(userId);
          const account = key || (await devices.newRecoveryKey());
          await devices.register(userId, account.rootKey, "Test", account.code);
          /**
           * Добавляет запись в локальное хранилище переписки.
           *
           * @param sequence — порядковый номер сообщения.
           * @param large — создать ли увеличенное сообщение для проверки разбиения архива.
           */
          async function add(sequence, large = false) {
            const name =
              "history/" +
              conversation +
              "/" +
              userId +
              "/" +
              crypto.randomUUID() +
              "/" +
              (await vault.digest(marker));
            const item = {
              body: { text: marker + (large ? ".".repeat(480000) : "") },
              ...(sequence
                ? { messageId: crypto.randomUUID(), sequence: String(sequence) }
                : {}),
            };
            await vault.withVault(userId, (v) => v.save({ [name]: item }));
          }
          Object.assign(window, { backup, userId, conversation, vault, add });
          return account;
        },
        { userId, key, conversation, marker },
      );
      return page;
    }
    const a = await connect(),
      b = await connect();
    /**
     * Запускает фоновое копирование истории в выбранном браузере.
     *
     * @param page — страница Playwright с тестовым клиентом.
     */
    const run = (page) => page.evaluate(() => backup.runAutoBackup(userId));
    /**
     * Изменяет согласие на автокопирование истории в выбранном профиле.
     *
     * @param page — страница Playwright с тестовым клиентом.
     * @param value — новое состояние согласия.
     */
    const set = (page, value) =>
      page.evaluate((value) => backup.setAutoBackup(userId, value), value);
    /**
     * Читает статус автокопирования в тестовом браузере.
     *
     * @param page — страница Playwright с тестовым клиентом.
     */
    const status = (page) => page.evaluate(() => backup.backupStatus(userId));
    /**
     * Восстанавливает выбранную копию во втором доверенном профиле.
     *
     * @param item — запись резервной копии.
     */
    const restore = (item) =>
      b.evaluate((item) => backup.restoreBackup(userId, item), info(item));
    /**
     * Удаляет выбранную копию через указанный профиль.
     *
     * @param page — страница Playwright с тестовым клиентом.
     * @param item — запись резервной копии.
     */
    const remove = (page, item) =>
      page.evaluate((item) => backup.deleteBackup(userId, item), info(item));
    await a.evaluate(async () => {
      await add(1, true);
      await add(0);
    });
    await run(a);
    assert.equal(requests, 0);
    await set(a, true);
    assert.ok((await status(a)).lastBackup);
    assert.equal(records.chunk.size, 2);
    const first = live()[0],
      before = requests;
    await a.evaluate(() => add(0));
    await run(a);
    await run(b);
    assert.equal(
      requests,
      before,
      "unchanged history and no consent skip the network",
    );
    const part = records.chunk.values().next().value;
    const signed = part.signature;
    const manifestSignature = first.signature;
    first.signature = signed;
    await assert.rejects(remove(b, first), /подпись/i);
    first.signature = manifestSignature;
    part.signature = first.signature;
    await assert.rejects(restore(first), /подпись/i);
    part.signature = signed;
    assert.equal(await restore(first), 1, "draft was not restored");
    assert.equal(await restore(first), 0);
    assert.ok(
      await b.evaluate(
        async (marker) =>
          vault.withVault(userId, async (v) => {
            const names = await v.list("history/");
            return (
              names.length === 1 &&
              (await v.get(names[0])).body.text.startsWith(marker)
            );
          }),
        marker,
      ),
    );

    await a.evaluate(() => add(2));
    publicationFailure = "before";
    await assert.rejects(run(a));
    assert.ok((await status(a)).error);
    assert.equal(live()[0].revision, 1);
    assert.equal(await restore(first), 0);
    await a.evaluate(() =>
      Promise.all([backup.runAutoBackup(userId), backup.runAutoBackup(userId)]),
    );
    assert.equal(live()[0].revision, 2);
    assert.equal(
      records.chunk.size,
      2,
      "interrupted and superseded chunks were reclaimed",
    );
    await assert.rejects(remove(a, first), /изменилась/i);
    await a.evaluate(() => add(3));
    publicationFailure = "after";
    await assert.rejects(run(a));
    await run(a);
    assert.equal(
      live()[0].revision,
      3,
      "lost response did not trigger a duplicate publication",
    );
    assert.equal(records.chunk.size, 2);
    assert.equal((await status(a)).error, undefined);
    assert.equal(await restore(live()[0]), 2);
    await a.evaluate(() => add(4));
    publicationFailure = "before";
    await assert.rejects(run(a));
    await set(a, false);
    assert.equal(
      records.chunk.size,
      2,
      "disabling reclaimed only the interrupted generation",
    );
    assert.equal(live()[0].revision, 3);
    const stopped = requests;
    await a.evaluate(() => add(5));
    await run(a);
    assert.equal(requests, stopped);

    await set(b, true);
    assert.equal(live().length, 2);
    await remove(b, live()[0]);
    assert.equal(records.chunk.size, 2);
    assert.equal((await status(b)).enabled, true);
    await remove(b, live()[0]);
    assert.equal((await status(b)).enabled, false);
    assert.equal(records.chunk.size, 0);
    assert.equal(live().length, 0);
    await b.evaluate(() =>
      vault.withVault(userId, (v) => v.save({}, ["authority"])),
    );
    await assert.rejects(set(b, true), /подтвердите/i);
    assert.deepEqual(errors, []);
  },
);
