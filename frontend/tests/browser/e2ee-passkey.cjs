// Run with Node 24, Chrome and PLAYWRIGHT_MODULE_PATH as in e2ee.cjs.
// Use the browser's real WebAuthn PRF implementation and virtual CTAP2 devices.
const assert = require("node:assert/strict");
const { randomUUID, subtle } = require("node:crypto");
const { mkdtemp, rm } = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium } = require("../../../admin/tests/browser/harness.cjs");

test(
  "WebAuthn PRF protects account recovery and refuses a non-PRF authenticator",
  { timeout: 60000 },
  async (t) => {
    const { createServer } = await import("vite");
    const root = path.resolve(__dirname, "../..");
    const cacheDir = await mkdtemp(
      path.join(root, "node_modules/.vite-passkey-"),
    );
    const server = await createServer({
      root,
      cacheDir,
      configFile: false,
      appType: "custom",
      logLevel: "error",
      server: { host: "localhost", port: 0, hmr: false },
      optimizeDeps: { include: ["ts-mls"] },
    });
    t.after(async () => {
      await server.close();
      await rm(cacheDir, { recursive: true, force: true });
    });
    await server.listen();
    const origin = "http://localhost:" + server.httpServer.address().port;
    const browser = await chromium.launch({
      channel: "chrome",
      headless: true,
    });
    t.after(() => browser.close());
    const page = await browser.newPage({ serviceWorkers: "block" });
    const cdp = await page.context().newCDPSession(page);
    await cdp.send("WebAuthn.enable");
    /**
     * Подключает виртуальный аутентификатор WebAuthn к сеансу Chrome.
     *
     * @param hasPrf — поддержка расширения PRF.
     */
    const authenticator = (hasPrf) =>
      cdp.send("WebAuthn.addVirtualAuthenticator", {
        options: {
          protocol: "ctap2",
          ctap2Version: "ctap2_1",
          transport: "internal",
          hasResidentKey: true,
          hasUserVerification: true,
          isUserVerified: true,
          automaticPresenceSimulation: true,
          hasPrf,
        },
      });
    const first = await authenticator(true);
    const userId = randomUUID();
    const deviceId = randomUUID();
    const records = [];
    const assertions = [];
    cdp.on("WebAuthn.credentialAsserted", (ev) =>
      assertions.push(ev.authenticatorId),
    );
    await page.route("**/*", (route) => {
      const req = route.request();
      const url = new URL(req.url());
      if (url.origin !== origin) return route.abort();
      if (url.pathname === "/fixture")
        return route.fulfill({
          contentType: "text/html",
          body: "<main></main>",
        });
      if (!url.pathname.startsWith("/api/")) return route.continue();
      if (url.pathname.startsWith("/api/v1/e2ee/sync/recovery/")) {
        const id = url.pathname.split("/").at(-1);
        if (req.method() === "PUT") {
          records.push({ id, ...req.postDataJSON() });
          return route.fulfill({ json: {} });
        }
        const record = records.find((item) => item.id === id);
        if (record) return route.fulfill({ json: record });
      }
      return route.fulfill({ status: 404, json: {} });
    });
    /** Загружает тестовую страницу ключей доступа и подключает модули восстановления. */
    async function open() {
      await page.goto(origin + "/fixture");
      await page.evaluate(
        async ({ userId, deviceId }) => {
          const { configureAuth } = await import("/src/api.ts");
          configureAuth(userId);
          Object.assign(window, {
            userId,
            deviceId,
            api: await import("/src/e2ee/devices.ts"),
            passkeys: await import("/src/e2ee/passkey.ts"),
          });
        },
        { userId, deviceId },
      );
    }
    /** Регистрирует тестовое устройство и создаёт ключ доступа. */
    async function create() {
      return page.evaluate(async () => {
        const keys = await api.newRecoveryKey();
        await passkeys.createPasskey(
          userId,
          { ...keys, deviceId },
          AbortSignal.timeout(10000),
        );
        return keys;
      });
    }
    await open();
    const { rootKey, code } = await create();
    assert.equal(records.length, 1);
    const record = records[0];
    const info = {
      id: record.id,
      deviceId,
      revision: 1,
      updatedAt: new Date().toISOString(),
    };
    assert.equal(record.deviceId, deviceId);
    assert.equal(record.revision, 1);
    const data = Buffer.from(record.data, "base64").toString("utf8");
    assert(!data.includes(code));
    const envelope = JSON.parse(data);
    assert.deepEqual(Object.keys(envelope).sort(), [
      "ciphertext",
      "credentialId",
      "iv",
      "salt",
      "v",
    ]);
    assert.equal(Buffer.from(envelope.salt, "base64").length, 32);
    assert.equal(Buffer.from(envelope.iv, "base64").length, 12);
    const key = await subtle.importKey(
      "raw",
      Buffer.from(rootKey, "base64"),
      "Ed25519",
      false,
      ["verify"],
    );
    const transcript = [
      "meetspace/sync/v1",
      userId,
      "recovery",
      record.id,
      deviceId,
      1,
      record.data,
    ].join("\n");
    assert(
      await subtle.verify(
        "Ed25519",
        key,
        Buffer.from(record.signature, "base64"),
        Buffer.from(transcript),
      ),
    );

    // Reload first, to rule out accidental recovery from in-memory application state.
    await open();
    /** Загружает запись восстановления Passkey для тестового аккаунта. */
    const load = () =>
      page.evaluate(
        ({ rootKey, info }) => passkeys.loadPasskey(userId, rootKey, info),
        { rootKey, info },
      );
    /**
     * Запрашивает восстановление доступа по загруженной записи.
     *
     * @param item — запись ключа доступа с параметрами восстановления.
     */
    const recover = (item) =>
      page.evaluate(
        ({ rootKey, item }) =>
          passkeys.recoverPasskey(
            userId,
            rootKey,
            item,
            AbortSignal.timeout(10000),
          ),
        { rootKey, item },
      );
    const loaded = await load();
    const initialCount = assertions.length;
    assert.equal(await recover(loaded), code);
    assert(assertions.length > initialCount);
    assert.equal(assertions.at(-1), first.authenticatorId);
    const ciphertext = Buffer.from(loaded.envelope.ciphertext, "base64");
    ciphertext[0] ^= 1;
    loaded.envelope.ciphertext = ciphertext.toString("base64");
    await assert.rejects(recover(loaded), /Не удалось открыть/);
    const before = assertions.length;
    record.data = Buffer.from(JSON.stringify(loaded.envelope)).toString(
      "base64",
    );
    await assert.rejects(load(), /Подпись/);
    assert.equal(assertions.length, before);
    await cdp.send("WebAuthn.removeVirtualAuthenticator", first);
    await authenticator(false);
    await assert.rejects(create(), /PRF/);
    assert.equal(records.length, 1);
  },
);
