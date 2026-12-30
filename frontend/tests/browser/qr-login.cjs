// Run with Node 24, Chrome and PLAYWRIGHT_MODULE_PATH as in e2ee.cjs.
// Isolated browser profiles use real QR images, WebCrypto, IndexedDB and
// device maintenance. The relay verifies the server-side signed transcripts.
const assert = require("node:assert/strict");
const { randomUUID, verify } = require("node:crypto");
const { mkdtemp, rm } = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium } = require("../../../admin/tests/browser/harness.cjs");

/**
 * Проверяет подпись объединённых полей тестового сообщения.
 *
 * @param key — открытый ключ подписанта.
 * @param signature — подпись сообщения.
 * @param parts — поля сообщения в порядке подписания.
 */
function signed(key, signature, ...parts) {
  return verify(
    null,
    Buffer.from(parts.join("\n")),
    {
      key: {
        kty: "OKP",
        crv: "Ed25519",
        x: Buffer.from(key, "base64").toString("base64url"),
      },
      format: "jwk",
    },
    Buffer.from(signature, "base64"),
  );
}

test(
  "QR login in both directions imports only verified and still-visible history",
  { timeout: 90000 },
  async (t) => {
    const { createServer } = await import("vite");
    const root = path.resolve(__dirname, "../..");
    const cacheDir = await mkdtemp(
      path.join(root, "node_modules/.vite-qr-login-"),
    );
    const fixture = path.join(root, "src", "qr-login-fixture.js");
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
          "react-dom",
          "react-dom/client",
          "react/jsx-runtime",
          "@tanstack/react-query",
        ],
      },
      plugins: [
        {
          name: "qr-login-fixture",
          /**
           * Подставляет виртуальный модуль страницы входа по QR-коду.
           *
           * @param id — имя импортируемого модуля.
           */
          resolveId(id) {
            if (id === "/fixture.js") return fixture;
          },
          /**
           * Возвращает код тестового модуля для сканирования и подтверждения QR-кода.
           *
           * @param id — идентификатор запрошенного модуля.
           */
          load(id) {
            if (id === fixture)
              return `
          import {createElement} from "react";
          import {flushSync} from "react-dom";
          import {createRoot} from "react-dom/client";
          import {QRCodeCanvas} from "qrcode.react";
          import jsQR from "jsqr";
          import {QueryClient} from "@tanstack/react-query";
          const root=createRoot(document.querySelector("main"));
          export const client=new QueryClient();
          export function image(value){
            flushSync(()=>root.render(createElement(QRCodeCanvas,{value,size:512,marginSize:4})));
            return document.querySelector("canvas").toDataURL();
          }
          export async function scan(src){
            const pic=new Image();
            pic.src=src;
            await pic.decode();
            const c=document.createElement("canvas");
            c.width=c.height=512;
            const ctx=c.getContext("2d");
            ctx.drawImage(pic,0,0);
            return jsQR(ctx.getImageData(0,0,512,512).data,512,512).data;
          }`;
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
    const user = {
      id: randomUUID(),
      email: "member@example.invalid",
      authSource: "ldap",
    };
    const conversation = randomUUID();
    const rows = ["1", "2", "3", "4"].map((sequence) => ({
      id: randomUUID(),
      sequence,
      clientRequestId: randomUUID(),
      senderId: user.id,
      ciphertext: randomUUID(),
    }));
    const history = [
      rows[0],
      { ...rows[1], deletedAt: new Date().toISOString() },
      { ...rows[2], ciphertext: randomUUID() },
      rows[3],
    ];
    const roster = [],
      transmissions = [],
      errors = [];
    const chunks = new Map(),
      pending = new Map();
    let tamper = "",
      completed = 0;
    /**
     * Создаёт профиль доверенного или подключаемого браузера.
     *
     * @param trusted — признак уже подтверждённого устройства.
     */
    async function connect(trusted) {
      const context = await browser.newContext({ serviceWorkers: "block" });
      const page = await context.newPage();
      page.setDefaultTimeout(10000);
      page.on("pageerror", (e) => errors.push(e.message));
      const token = randomUUID();
      let loggedIn = trusted;
      await page.route("**/*", (route) => {
        const req = route.request();
        const url = new URL(req.url());
        if (url.origin !== origin) return route.abort();
        if (url.pathname === "/fixture")
          return route.fulfill({
            contentType: "text/html",
            body: "<main></main>",
          });
        if (!url.pathname.startsWith("/api/v1/")) return route.continue();
        const path = url.pathname.slice("/api/v1".length);
        const body = req.postDataJSON() || {};
        if (req.postData()) transmissions.push(req.postData());
        /**
         * Завершает перехваченный запрос API подключения.
         *
         * @param json — данные для ответа в формате JSON.
         * @param status — код HTTP ответа.
         */
        const send = (json = {}, status = 200) =>
          route.fulfill({ json, status });
        /** Регистрирует неожиданный запрос и возвращает отказ в доступе. */
        const fail = () => {
          errors.push(req.method() + " " + path);
          return send({}, 403);
        };
        const action = path.split("/").at(-1);
        const isPublic =
          path.startsWith("/auth/qr/") &&
          ["start", "preview", "finish"].includes(action);
        if (
          isPublic
            ? req.headers().authorization
            : !loggedIn || req.headers().authorization !== "Bearer " + token
        )
          return fail();
        if (path === "/conversations")
          return send({ items: [{ id: conversation, e2eeEnabled: true }] });
        if (path === "/auth/me") return send({ user });
        if (path === "/conversations/" + conversation + "/messages")
          return send({ items: history });
        if (path === "/e2ee/devices") {
          if (req.method() === "POST") {
            const { packages, ...device } = body;
            if (
              !signed(
                device.rootKey,
                device.certificate,
                "meetspace/device/v1",
                user.id,
                device.deviceId,
                device.publicKey,
              )
            )
              return fail();
            roster.push({ ...device, userId: user.id, remaining: 32 });
            return send();
          }
          return send({ rootKey: roster[0]?.rootKey || "", devices: roster });
        }
        if (path.startsWith("/e2ee/sync/transfer/")) {
          const id = action;
          if (req.method() === "GET") {
            const row = chunks.get(id);
            if (!row) return send({}, 404);
            return send(
              tamper === "history"
                ? { ...row, signature: Buffer.alloc(64).toString("base64") }
                : row,
            );
          }
          const sender = roster.find((d) => d.deviceId === body.deviceId);
          if (
            !sender ||
            !signed(
              sender.publicKey,
              body.signature,
              "meetspace/sync/v1",
              user.id,
              "transfer",
              id,
              sender.deviceId,
              body.revision,
              body.data || "",
            )
          )
            return fail();
          if (req.method() === "PUT" && trusted)
            chunks.set(id, { ...body, id });
          else if (req.method() === "DELETE" && !trusted) chunks.delete(id);
          else return fail();
          return send();
        }
        if (!path.startsWith("/auth/qr/")) return fail();
        if (action === "start") {
          if (
            !signed(
              body.publicKey,
              body.signature,
              "meetspace/qr-start/v1",
              origin,
              body.id,
              body.publicKey,
              body.offer,
            )
          )
            return fail();
          const nonce = randomUUID();
          pending.set(body.id, { ...body, nonce });
          return send({ nonce }, 201);
        }
        const q = pending.get(body.id);
        if (!q) return send({}, 404);
        if (action === "request")
          return send(
            tamper === "offer" ? { ...q, offer: q.offer + "AAAA" } : q,
          );
        if (action === "approve") {
          const { id, ...pair } = body;
          const transcript = [
            origin,
            id,
            user.id,
            pair.deviceId,
            q.publicKey,
            q.offer,
            q.nonce,
            pair.data,
          ];
          if (
            !signed(
              roster[0].publicKey,
              pair.signature,
              "meetspace/qr-approve/v1",
              ...transcript,
            ) ||
            !signed(
              roster[0].rootKey,
              pair.rootSignature,
              "meetspace/qr-authorize/v1",
              ...transcript,
            )
          )
            return fail();
          q.pair = pair;
          return route.fulfill({ status: 204 });
        }
        if (
          !signed(
            q.publicKey,
            body.signature,
            "meetspace/qr-" + action + "/v1",
            origin,
            q.id,
            q.publicKey,
            q.offer,
            q.nonce,
          )
        )
          return fail();
        if (!q.pair) return send({ pending: true }, 202);
        if (action === "preview") {
          const pair = { ...q.pair };
          if (["signature", "rootSignature", "data"].includes(tamper))
            pair[tamper] = Buffer.alloc(64).toString("base64");
          return send({
            userId: tamper === "account" ? randomUUID() : user.id,
            pair,
          });
        }
        if (action !== "finish") return fail();
        pending.delete(q.id);
        completed++;
        loggedIn = true;
        return send({
          status: "success",
          accessToken: token,
          tokenType: "Bearer",
          expiresIn: 3600,
          user,
          pair: q.pair,
        });
      });
      await page.goto(origin + "/fixture");
      await page.evaluate(
        async ({ user, token }) => {
          const { configureAuth } = await import("/src/api.ts");
          configureAuth(token);
          Object.assign(window, {
            configureAuth,
            user,
            controller: new AbortController(),
            fixture: await import("/fixture.js"),
            qr: await import("/src/e2ee/qrLogin.ts"),
            devices: await import("/src/e2ee/devices.ts"),
            bootstrap: await import("/src/e2ee/bootstrap.ts"),
            vault: await import("/src/e2ee/vault.ts"),
            chat: await import("/src/e2ee/chat.ts"),
            backup: await import("/src/e2ee/backup.ts"),
          });
          window.signal = controller.signal;
        },
        { user, token: trusted ? token : null },
      );
      return page;
    }
    const trusted = await connect(true);
    const marker = "private-history-" + randomUUID();
    const secret = await trusted.evaluate(
      async ({ conversation, rows, marker }) => {
        await bootstrap.ensureDevice(user.id, signal);
        window.keys = await devices.authority(user.id);
        await vault.withVault(user.id, async (store) => {
          const records = {};
          for (const row of rows) {
            const name = await chat.archiveName(
              conversation,
              user.id,
              row.clientRequestId,
              row.ciphertext,
            );
            records[name] = {
              messageId: row.sequence === "4" ? undefined : row.id,
              sequence: row.sequence,
              body: { text: marker + row.sequence },
            };
          }
          await store.save(records);
        });
        return keys.code;
      },
      { conversation, rows, marker },
    );
    for (const inviting of [false, true]) {
      const fresh = await connect(false);
      const invite = inviting
        ? await trusted.evaluate(() =>
            fixture.image(qr.invitationURL(keys.rootKey)),
          )
        : null;
      const link = await fresh.evaluate(async (image) => {
        const invitation = image ? await fixture.scan(image) : "";
        window.attempt = await qr.beginLogin(invitation, signal);
        return {
          image: fixture.image(invitation || attempt.qr),
          fingerprint: attempt.fingerprint,
        };
      }, invite);
      /** Сканирует код на доверенной стороне и получает запрос для сверки. */
      const compare = () =>
        trusted.evaluate(async (image) => {
          window.scanned = await fixture.scan(image);
          window.incoming = await qr.fetchRequest(scanned, signal);
          return incoming.fingerprint;
        }, invite || link.image);
      tamper = "offer";
      await assert.rejects(compare());
      tamper = "";
      assert.equal(await compare(), link.fingerprint);
      await assert.rejects(
        trusted.evaluate(() =>
          qr.fetchRequest(
            scanned.replace(location.origin, "https://other.invalid"),
            signal,
          ),
        ),
      );
      /** Читает адрес аккаунта из предварительного подтверждения на новом устройстве. */
      const preview = () =>
        fresh.evaluate(async () => {
          window.approved = await qr.previewLogin(attempt, signal);
          return approved?.payload.email;
        });
      const before = completed;
      assert.equal(await preview(), undefined);
      assert.equal(chunks.size, 0);
      await trusted.evaluate(() =>
        qr.approveLogin(user.id, keys.code, incoming, signal),
      );
      assert.equal(chunks.size, 1);
      for (const attack of ["signature", "rootSignature", "account", "data"]) {
        tamper = attack;
        await assert.rejects(preview());
      }
      tamper = "";
      assert.equal(await preview(), user.email);
      assert.equal(completed, before);
      assert.equal(
        await fresh.evaluate(() => devices.currentDevice(user.id)),
        undefined,
      );
      tamper = "history";
      await fresh.evaluate(async () => {
        const login = await qr.finishLogin(approved, signal);
        configureAuth(login.accessToken);
        bootstrap.maintainDevices(fixture.client, user.id, signal);
      });
      assert.equal(completed, before + 1);
      await fresh.waitForFunction(() =>
        fixture.client
          .getQueryData(["e2ee-transfer", user.id])
          ?.includes("прерван"),
      );
      /** Читает тексты подтверждённых сообщений в профиле нового устройства. */
      const records = () =>
        fresh.evaluate(async () =>
          Object.values((await backup.confirmedHistory(user.id)).records).map(
            (x) => x.body.text,
          ),
        );
      assert.deepEqual(await records(), []);
      assert.equal(chunks.size, 1);
      tamper = "";
      await fresh.evaluate(() => window.dispatchEvent(new Event("online")));
      await fresh.waitForFunction(() =>
        fixture.client
          .getQueryData(["e2ee-transfer", user.id])
          ?.includes("синхронизирована"),
      );
      assert.deepEqual(await records(), [marker + "1"]);
      assert.equal(chunks.size, 0);
      assert.equal(
        await fresh.evaluate(() => devices.authority(user.id)),
        undefined,
      );
      assert.equal(
        await fresh.evaluate(
          async () =>
            (await devices.currentDevice(user.id)).deviceId ===
            attempt.details.deviceId,
        ),
        true,
      );
      await fresh.context().close();
    }
    assert.equal(roster.length, 3);
    assert.equal(pending.size, 0);
    assert.deepEqual(errors, []);
    for (const payload of transmissions) {
      assert(
        !payload.includes(secret) &&
          !payload.includes(marker) &&
          !payload.includes(user.email),
      );
    }
  },
);
