// Run with Node 24, Chrome and PLAYWRIGHT_MODULE_PATH as in e2ee.cjs.
// Two isolated browser profiles use real keys, QR rendering and image decoding.
const assert = require("node:assert/strict");
const { randomUUID } = require("node:crypto");
const { mkdtemp, rm } = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium } = require("../../../admin/tests/browser/harness.cjs");

test(
  "QR enrollment requires confirmation and only transfers a certificate",
  { timeout: 90000 },
  async (t) => {
    const { createServer } = await import("vite");
    const root = path.resolve(__dirname, "../..");
    const cacheDir = await mkdtemp(path.join(root, "node_modules/.vite-qr-"));
    const fixture = path.join(root, "src", "pairing-fixture.js");
    const server = await createServer({
      root,
      cacheDir,
      configFile: false,
      appType: "custom",
      logLevel: "error",
      server: { host: "127.0.0.1", port: 0, hmr: false },
      optimizeDeps: {
        include: [
          "ts-mls",
          "@hpke/core",
          "qrcode.react",
          "jsqr",
          "react",
          "react-dom/client",
          "react/jsx-runtime",
          "react-router",
          "lucide-react",
        ],
      },
      plugins: [
        {
          name: "pairing-fixture",
          /**
           * Перенаправляет импорт тестовой страницы подключения на виртуальный модуль.
           *
           * @param id — имя импортируемого модуля.
           */
          resolveId(id) {
            if (id === "/pairing-fixture.js") return fixture;
          },
          /**
           * Создаёт виртуальный модуль React для двух сторон подключения по QR-коду.
           *
           * @param id — идентификатор запрошенного модуля.
           */
          load(id) {
            if (id === fixture)
              return `
          import {createElement,StrictMode} from "react";
          import {createRoot} from "react-dom/client";
          import {ShowPairing,ApprovePairing} from "./e2ee/Pairing";
          const root=createRoot(document.querySelector("main"));
          export const show=(props)=>root.render(createElement(ShowPairing,props));
          let attempt=0;
          export const approve=(props)=>root.render(createElement(StrictMode,null,createElement(ApprovePairing,{...props,key:++attempt})));
        `;
          },
        },
      ],
    });
    t.after(async () => {
      await server.close();
      await rm(cacheDir, { recursive: true, force: true });
    });
    await server.listen();
    const origin = "http://127.0.0.1:" + server.httpServer.address().port;
    const browser = await chromium.launch({
      channel: "chrome",
      headless: true,
    });
    t.after(() => browser.close());
    const userId = randomUUID();
    const roster = [];
    const relay = new Map();
    const transmissions = [];
    const errors = [];
    /** Открывает отдельный профиль браузера с тестовым API подключения устройств. */
    async function connect() {
      const profile = await browser.newContext({ serviceWorkers: "block" });
      const page = await profile.newPage();
      page.setDefaultTimeout(10000);
      page.on("pageerror", (e) => errors.push(e.message));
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
        if (req.postData()) transmissions.push(req.postData());
        if (url.pathname === "/api/v1/conversations")
          return route.fulfill({ json: { items: [] } });
        if (url.pathname === "/api/v1/e2ee/devices") {
          if (req.method() === "POST") {
            const { packages, ...device } = req.postDataJSON();
            roster.push({ ...device, userId });
            return route.fulfill({ json: {} });
          }
          return route.fulfill({
            json: { rootKey: roster[0]?.rootKey || "", devices: roster },
          });
        }
        if (url.pathname.startsWith("/api/v1/e2ee/sync/pair/")) {
          const id = url.pathname.split("/").at(-1);
          if (req.method() === "PUT") {
            const row = req.postDataJSON();
            relay.set(id, { ...row, id });
            return route.fulfill({ json: {} });
          }
          if (!relay.has(id)) return route.fulfill({ status: 404, json: {} });
          const row = relay.get(id);
          relay.delete(id);
          return route.fulfill({ json: row });
        }
        errors.push(req.method() + " " + url.pathname);
        return route.fulfill({ status: 500, json: {} });
      });
      await page.goto(origin + "/fixture");
      await page.evaluate(async (userId) => {
        const { configureAuth } = await import("/src/api.ts");
        configureAuth(userId);
        Object.assign(window, {
          userId,
          api: await import("/src/e2ee/devices.ts"),
          pairing: await import("/src/e2ee/pairingProtocol.ts"),
          ui: await import("/pairing-fixture.js"),
          signal: new AbortController().signal,
        });
      }, userId);
      return page;
    }
    const trusted = await connect();
    const { rootKey, code } = await trusted.evaluate(async () => {
      window.keys = await api.newRecoveryKey();
      await api.register(userId, keys.rootKey, "Trusted", keys.code);
      ui.approve({ userId, ...keys });
      return keys;
    });
    await trusted
      .getByRole("button", { name: "Подключить", exact: true })
      .waitFor();
    assert.equal(await trusted.locator('input[type="file"], video').count(), 0);
    assert.equal(await trusted.getByText(/Сканировать|Загрузить/).count(), 0);
    const fresh = await connect();
    const qr = await fresh.evaluate(async (rootKey) => {
      window.request = await pairing.makeOffer(userId, rootKey, "Second");
      return request.qr;
    }, rootKey);
    assert(!qr.includes(code));
    for (const invalid of [
      qr.replace("Second", "Tampered"),
      qr.replace(origin, "https://other.invalid"),
      qr.replace(userId, randomUUID()),
      qr.replace(/\n\d{13}\n/, "\n1000000000000\n"),
    ]) {
      await assert.rejects(
        trusted.evaluate((q) => pairing.scanOffer(userId, q), invalid),
      );
    }
    /** Ожидает подтверждения запроса на новом устройстве. */
    const receive = () =>
      fresh.evaluate(() => pairing.receiveOffer(request, signal));
    assert.equal(await receive(), false);
    await trusted.evaluate(
      (q) => pairing.approveOffer(userId, keys.code, q, signal),
      qr,
    );
    const original = [...relay.values()][0];
    assert.equal(Buffer.from(original.data, "base64").length, 112);
    relay.set(original.id, {
      ...original,
      signature: Buffer.alloc(64).toString("base64"),
    });
    await assert.rejects(receive());
    relay.set(original.id, original);
    roster[0].revokedAt = new Date().toISOString();
    await assert.rejects(receive());
    delete roster[0].revokedAt;
    relay.set(original.id, original);
    await fresh.evaluate(async (rootKey) => {
      const other = await pairing.makeOffer(userId, rootKey, "Second");
      request.privateKey = other.privateKey;
    }, rootKey);
    await assert.rejects(receive());
    assert.equal(roster.length, 1);
    assert.equal(relay.size, 0);

    await fresh.evaluate(
      (rootKey) =>
        ui.show({
          userId,
          rootKey,
          label: "Новый браузер",
          /** Фиксирует завершение подключения нового браузера. */
          onConnected: async () => {
            window.connected = true;
          },
        }),
      rootKey,
    );
    await fresh.getByText("Показать QR-код").click();
    const image = await fresh.locator(".pairing-qr").screenshot();
    // A system camera opens the URL in the trusted browser. Neither the
    // image nor the offer needs to pass through a settings upload control.
    const link = await trusted.evaluate(async (data) => {
      const file = new File(
        [Uint8Array.from(atob(data), (c) => c.charCodeAt(0))],
        "qr.png",
        { type: "image/png" },
      );
      return (await import("/src/e2ee/Pairing.tsx")).readFile(file);
    }, image.toString("base64"));
    const prefix = origin + "/app/settings#ms-pair=";
    assert(link?.startsWith(prefix));
    /**
     * Открывает ссылку подключения на доверенном устройстве и запускает подтверждение.
     *
     * @param url — ссылка из QR-кода.
     */
    const openLink = (url) =>
      trusted.evaluate((url) => {
        history.replaceState(null, "", url);
        ui.approve({ userId, ...keys });
      }, url);
    await openLink(prefix + "invalid");
    await trusted.getByText(/Код недействителен/).waitFor();
    assert.equal(await trusted.evaluate(() => location.hash), "");
    assert.equal(
      await trusted.getByText("Коды совпадают, подключить").count(),
      0,
    );
    await openLink(link);
    assert.equal(
      await trusted.locator(".pairing-fingerprint").textContent(),
      await fresh.locator(".pairing-fingerprint").textContent(),
    );
    assert.equal(await trusted.evaluate(() => location.hash), "");
    await trusted.getByText("Отменить").click();
    assert.equal(relay.size, 0);
    assert.equal(roster.length, 1);
    // Simulate a camera with a real video stream, including a frame without a QR.
    const cameraLink = await trusted.evaluate(async (data) => {
      const element = document.createElement("canvas");
      element.width = element.height = 480;
      const context = element.getContext("2d");
      context.fillStyle = "white";
      context.fillRect(0, 0, 480, 480);
      const qr = new Image();
      qr.src = "data:image/png;base64," + data;
      await qr.decode();
      /** Подменяет камеру видеопотоком с тестовым QR-кодом. */
      navigator.mediaDevices.getUserMedia = async () => {
        const stream = element.captureStream(10);
        window.camera = stream.getVideoTracks()[0];
        setTimeout(() => context.drawImage(qr, 70, 70), 550);
        return stream;
      };
      const video = document.createElement("video");
      video.muted = true;
      return (await import("/src/e2ee/Pairing.tsx")).readCamera(
        video,
        AbortSignal.timeout(6000),
      );
    }, image.toString("base64"));
    assert.equal(cameraLink, link);
    await openLink(cameraLink);
    await trusted.getByText("Коды совпадают, подключить").waitFor();
    assert.equal(await trusted.evaluate(() => camera.readyState), "ended");
    assert.equal(relay.size, 0);
    await trusted.getByText("Коды совпадают, подключить").click();
    await fresh.waitForFunction(() => window.connected);
    assert.equal(relay.size, 0);
    assert.equal(roster.length, 2);
    assert.equal(roster[1].label, "Новый браузер");
    assert.notEqual(roster[0].deviceId, roster[1].deviceId);
    assert.equal(
      await fresh.evaluate(
        async () => (await api.currentDevice(userId)).deviceId,
      ),
      roster[1].deviceId,
    );
    assert.equal(await fresh.evaluate(() => api.authority(userId)), undefined);
    assert.equal(
      await trusted.evaluate(async () => !!(await api.authority(userId))),
      true,
    );
    for (const body of transmissions) {
      assert(!body.includes(code));
      assert(!body.includes("meetspace/pair/v1"));
      assert(!body.includes(link.slice(prefix.length)));
    }
    assert.deepEqual(errors, []);
  },
);
