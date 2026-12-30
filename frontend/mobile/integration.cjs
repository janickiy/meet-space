// Started by TestAuditMobileE2EE. Only a disposable loopback API is allowed.
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { randomUUID } = require("node:crypto");
const { chromium } = require("../../admin/tests/browser/harness.cjs");
const { server, origin, alice, bob } = JSON.parse(readFileSync(0, "utf8"));
assert.match(server, /^http:\/\/127\.0\.0\.1:\d+$/);
assert.equal(origin, "https://chat.example.invalid");
const marker = "private-" + randomUUID();
const asset = readFileSync(
  "node_modules/.meetspace-mobile/meetspace-e2ee.js",
  "utf8",
);
const errors = [];
const wire = [];
/**
 * Выполняет запрос тестового клиента и проверяет отсутствие открытого текста сообщения.
 *
 * @param path — путь API.
 * @param token — токен доступа или пустое значение для публичного запроса.
 * @param method — HTTP-метод.
 * @param body — тело запроса, если требуется.
 */
async function http(path, token, method = "GET", body) {
  const json = body === undefined ? undefined : JSON.stringify(body);
  if (json?.includes(marker)) throw Error("plaintext in wire payload");
  wire.push(path);
  const response = await fetch(server + "/api/v1" + path, {
    method,
    headers: {
      Origin: origin,
      "Content-Type": "application/json",
      ...(token ? { Authorization: "Bearer " + token } : {}),
    },
    body: json,
    redirect: "error",
  });
  const raw = await response.text();
  return { status: response.status, body: raw ? JSON.parse(raw) : undefined };
}
/** Проверяет совместимость веб-клиента с мобильными клиентами через локальный стенд. */
async function run() {
  const { createServer } = await import("vite");
  const vite = await createServer({
    configFile: false,
    server: { host: "127.0.0.1", port: 0, hmr: false },
    appType: "custom",
    logLevel: "error",
    optimizeDeps: {
      include: ["ts-mls", "@hpke/core", "@noble/hashes/sha2.js"],
    },
  });
  await vite.listen();
  const browser = await chromium.launch({ channel: "chrome", headless: true });
  try {
    /**
     * Открывает отдельный профиль браузера для тестового клиента.
     *
     * @param mobile — выбрать ли страницу мобильного модуля.
     */
    async function page(mobile) {
      const ctx = await browser.newContext({ serviceWorkers: "block" });
      const p = await ctx.newPage();
      p.setDefaultTimeout(10000);
      p.on("pageerror", (e) => errors.push(e.message));
      const site = mobile ? "https://local.mobile.invalid" : origin;
      await ctx.route("**/*", async (route) => {
        const req = route.request(),
          url = new URL(req.url());
        if (url.origin !== site) return route.abort();
        if (url.pathname === "/")
          return route.fulfill({
            contentType: "text/html",
            body: "<meta charset=utf-8>",
          });
        if (mobile) {
          errors.push("unexpected network from mobile");
          return route.abort();
        }
        const api = url.pathname.startsWith("/api/v1/");
        if (req.postData()?.includes(marker)) errors.push("web sent plaintext");
        const target =
          (api ? server : vite.resolvedUrls.local[0].slice(0, -1)) +
          url.pathname +
          url.search;
        const r = await route.fetch({
          url: target,
          headers: { ...req.headers(), origin, host: new URL(target).host },
          maxRedirects: 0,
        });
        return route.fulfill({ response: r });
      });
      await p.goto(site);
      return p;
    }
    /**
     * Создаёт тестовый клиент с имитацией нативного транспорта Android или iOS.
     *
     * @param login — состояние входа пользователя.
     * @param ios — использовать ли интерфейс iOS.
     */
    async function mobile(login, ios = false) {
      const p = await page(true);
      /**
       * Проверяет сервер и пользователя исходящего запроса и передаёт его в тестовое API.
       *
       * @param frame — запрос мобильного модуля.
       */
      const bridge = async (frame) => {
        assert.equal(frame.origin, origin);
        assert.equal(frame.userId, login?.user.id ?? "");
        const reply = await http(
          frame.path,
          frame.public ? null : login?.accessToken,
          frame.method,
          frame.body,
        );
        if (reply.status >= 400 && reply.status !== 404)
          errors.push([frame.path, reply.status]);
        return { ...reply, id: frame.id, type: "response" };
      };
      await p.exposeFunction("requestNative", bridge);
      /** Подключает имитацию нативного интерфейса к загруженной странице. */
      async function load() {
        await p.evaluate((apple) => {
          const results = new Map();
          /**
           * Кодирует сообщение приложения и передаёт его мобильному модулю.
           *
           * @param data — команда или ответ API.
           */
          const send = (data) =>
            window.MeetSpaceE2EE.receive(
              btoa(unescape(encodeURIComponent(JSON.stringify(data)))),
            );
          const hook = {
            /**
             * Обрабатывает сигналы готовности, HTTP-запросы и результаты команд модуля.
             *
             * @param raw — сообщение модуля в формате JSON.
             */
            postMessage: async (raw) => {
              const m = JSON.parse(raw);
              if (m.type === "ready") {
                window.ready = true;
                return;
              }
              if (m.type === "http") {
                send(await window.requestNative(m));
                return;
              }
              results.get(m.id)(m);
              results.delete(m.id);
            },
          };
          if (apple) {
            window.webkit = { messageHandlers: { MeetSpaceNative: hook } };
            // Exercise the standalone providers used on older WebViews.
            const generate = crypto.subtle.generateKey.bind(crypto.subtle);
            /**
             * Имитирует отсутствие встроенных алгоритмов X25519 и Ed25519 в WebCrypto.
             *
             * @param alg — описание алгоритма.
             * @param args — остальные параметры генерации ключа.
             */
            crypto.subtle.generateKey = (alg, ...args) =>
              ["X25519", "Ed25519"].includes(alg?.name || alg)
                ? Promise.reject(new Error("not supported"))
                : generate(alg, ...args);
          } else window.MeetSpaceNative = hook;
          /**
           * Регистрирует обработчик результата и отправляет команду в мобильный модуль.
           *
           * @param message — команда с уникальным идентификатором.
           */
          window.invoke = (message) =>
            new Promise((resolve) => {
              results.set(message.id, resolve);
              send(message);
            });
        }, ios);
        await p.addScriptTag({ content: asset });
        assert(await p.evaluate(() => window.ready));
      }
      await load();
      /**
       * Вызывает операцию мобильного клиента и ждёт результат с тем же идентификатором.
       *
       * @param op — название операции.
       * @param args — параметры операции.
       * @param source — адрес сервера для вызова.
       */
      async function call(op, args = {}, source = origin) {
        const result = await p.evaluate((m) => window.invoke(m), {
          type: "call",
          id: randomUUID(),
          op,
          args,
          origin: source,
          userId: login?.user.id ?? "",
        });
        if (!result.ok)
          throw Error(op + " " + result.status + " " + result.error);
        if (op === "finish") login = result.value;
        return result.value;
      }
      return {
        call,
        /** Перезагружает страницу и заново подключает имитацию нативного интерфейса. */
        reload: async () => {
          await p.reload();
          await load();
        },
      };
    }
    const a = await mobile(alice);
    const web = await page(false);
    await web.evaluate(async (login) => {
      const { configureAuth } = await import("/src/api.ts");
      configureAuth(login.accessToken);
      const { ensureDevice } = await import("/src/e2ee/bootstrap.ts");
      if (!(await ensureDevice(login.user.id)).connected)
        throw Error("web registration");
    }, bob);
    const primary = await a.call("bootstrap");
    assert(primary.connected && primary.canApprove);
    const { code } = await a.call("recoveryKey");
    await a.reload();
    assert.equal((await a.call("bootstrap")).deviceId, primary.deviceId);
    const before = wire.length;
    await assert.rejects(a.call("recoveryKey", {}, "https://other.invalid"));
    assert.equal(wire.length, before);
    /**
     * Создаёт переписку тестовых пользователей.
     *
     * @param group — создать ли группу вместо личной переписки.
     */
    const create = async (group = false) => {
      const response = await http(
        group ? "/conversations/group" : "/conversations/direct",
        alice.accessToken,
        "POST",
        group
          ? {
              memberIds: [bob.user.id],
              name: "Mobile group",
              description: "",
              clientRequestId: randomUUID(),
            }
          : { userId: bob.user.id },
      );
      assert(
        response.body.item?.e2eeEnabled,
        "encrypted conversation " + response.status,
      );
      return response.body.item.id;
    };
    const conversation = await create(),
      group = await create(true);
    /**
     * Получает до 50 последних сообщений от имени отправителя.
     *
     * @param id — идентификатор переписки.
     */
    const history = async (id = conversation) =>
      (
        await http(
          "/conversations/" + id + "/messages?limit=50",
          alice.accessToken,
        )
      ).body.items;
    /**
     * Расшифровывает полученную историю на выбранном устройстве.
     *
     * @param device — тестовый мобильный клиент.
     * @param id — идентификатор переписки.
     */
    const read = async (device, id = conversation) =>
      (
        await device.call("decrypt", {
          conversation: id,
          items: await history(id),
        })
      ).items;
    /**
     * Отправляет или изменяет сообщение через мобильный модуль.
     *
     * @param device — тестовый мобильный клиент.
     * @param id — идентификатор переписки.
     * @param value — текст сообщения.
     * @param editing — параметры редактирования существующего сообщения.
     */
    const send = (device, id, value, editing) =>
      device.call("send", {
        conversation: id,
        text: value,
        clientRequestId: randomUUID(),
        editing,
      });
    const row = (await send(a, conversation, marker + "original")).item;
    assert.equal(row.text, marker + "original");
    await send(a, conversation, marker + "edited", row);
    await send(a, group, marker + "group");
    /**
     * Читает тексты сообщений через веб-клиент для проверки совместимости.
     *
     * @param id — идентификатор переписки.
     */
    const verifyWeb = (id) =>
      web.evaluate(
        async ({ uid, id }) => {
          const { readHistoryPage } = await import("/src/e2ee/chat.ts");
          return (await readHistoryPage(uid, id)).items.map((m) => m.text);
        },
        { uid: bob.user.id, id },
      );
    assert.deepEqual(await verifyWeb(conversation), [marker + "edited"]);
    assert.deepEqual(await verifyWeb(group), [marker + "group"]);
    const reply = marker + "web";
    await web.evaluate(
      async ({ uid, id, reply }) => {
        const { sendEncrypted } = await import("/src/e2ee/chat.ts");
        await sendEncrypted(
          uid,
          id,
          {
            text: reply,
            clientRequestId: crypto.randomUUID(),
            attachmentIds: [],
          },
          [],
        );
      },
      { uid: bob.user.id, id: conversation, reply },
    );
    assert((await read(a)).some((r) => r.text === reply));
    console.log(
      "MLS mobile ↔ web, direct, group, editing, local persistence OK",
    );
    for (const inviting of [false, true]) {
      const b = await mobile(undefined, inviting);
      const invite = inviting ? await a.call("invite") : null;
      const start = await b.call("begin", { qr: invite?.qr });
      const fingerprint = start.fingerprint;
      const qr = invite?.qr ?? start.qr;
      const count = wire.length;
      await assert.rejects(
        a.call("request", {
          qr: qr.replace(origin, "https://foreign.invalid"),
        }),
      );
      assert.equal(wire.length, count);
      const req = await a.call("request", { qr });
      assert.equal(req.fingerprint, fingerprint);
      assert((await b.call("preview")).pending);
      await assert.rejects(a.call("approve", { fingerprint: "MISMATCH" }));
      await a.call("approve", { fingerprint });
      const preview = await b.call("preview");
      assert.equal(preview.email, alice.user.email);
      await assert.rejects(b.call("finish", { fingerprint: "MISMATCH" }));
      const login = await b.call("finish", { fingerprint });
      assert.equal(login.user.id, alice.user.id);
      await b.reload();
      const linked = await b.call("bootstrap");
      assert(linked.connected && !linked.canApprove && linked.imported >= 3);
      await assert.rejects(b.call("recoveryKey"));
      assert((await read(b)).some((m) => m.text === reply));
      assert((await read(b, group)).some((m) => m.text === marker + "group"));
      await b.reload();
      assert.equal((await b.call("bootstrap")).imported, 0);
      assert((await read(b)).some((m) => m.text === marker + "edited"));
      const message = marker + String(inviting);
      await send(b, conversation, message);
      assert((await verifyWeb(conversation)).includes(message));
      assert((await read(a)).some((r) => r.text === message));
      assert((await b.call("recover", { code })).canApprove);
      console.log(
        inviting ? "Trusted QR" : "New QR",
        "history, post-link MLS, recovery OK",
      );
    }
    const raw = Buffer.from(marker).toString("base64");
    const filePath = "/conversations/" + conversation + "/attachments/";
    const init = await http(filePath + "init", alice.accessToken, "POST", {
      filename: "encrypted.bin",
      mimeType: "application/octet-stream",
      size: Buffer.byteLength(marker) + 16,
      clientRequestId: randomUUID(),
    });
    const id = init.body.item.id;
    const file = await a.call("sealFile", {
      conversation,
      id,
      filename: "note.txt",
      mimeType: "text/plain",
      data: raw,
    });
    assert.notEqual(file.data, raw);
    assert.equal(
      (await a.call("openFile", { conversation, ...file })).data,
      raw,
    );
    await assert.rejects(a.call("openFile", { conversation: group, ...file }));
    assert.equal(init.body.uploadUrl, "/api/v1" + filePath + id + "/content");
    const upload = await fetch(server + init.body.uploadUrl, {
      method: "PUT",
      headers: {
        Origin: origin,
        Authorization: "Bearer " + alice.accessToken,
        "Content-Type": "application/octet-stream",
      },
      body: Buffer.from(file.data, "base64"),
      redirect: "error",
    });
    assert(upload.ok, "upload " + upload.status);
    const ready = await http(
      filePath + id + "/finalize",
      alice.accessToken,
      "POST",
      {},
    );
    assert.equal(ready.body.item.status, "ready");
    await a.reload();
    const sent = await a.call("send", {
      conversation,
      text: marker + "file",
      clientRequestId: randomUUID(),
      attachments: [{ id }],
    });
    assert.equal(sent.item.attachments[0].filename, "note.txt");
    await send(a, conversation, marker + "edited-file", sent.item);
    const opened = await web.evaluate(
      async ({ id, uid, ciphertext }) => {
        const { readHistoryPage } = await import("/src/e2ee/chat.ts");
        const { decryptAttachment } = await import("/src/e2ee/attachments.ts");
        const rows = await readHistoryPage(uid, id);
        const file = rows.items.find((m) => m.attachments.length)
          .attachments[0];
        const plain = await decryptAttachment(
          id,
          file.encryptedFile,
          new Blob([Uint8Array.from(atob(ciphertext), (c) => c.charCodeAt(0))]),
        );
        return [file.filename, await plain.text()];
      },
      { id: conversation, uid: bob.user.id, ciphertext: file.data },
    );
    assert.deepEqual(opened, ["note.txt", marker]);
    console.log("encrypted file upload, draft restart and web decryption OK");
    // Interop in both directions with the production web QR implementation.
    const extra = await mobile(undefined, true);
    const link = await web.evaluate(async (uid) => {
      const { authority } = await import("/src/e2ee/devices.ts");
      const { invitationURL } = await import("/src/e2ee/qrLogin.ts");
      return invitationURL((await authority(uid)).rootKey);
    }, bob.user.id);
    const start = await extra.call("begin", { qr: link });
    const cmp = await web.evaluate(
      async ({ uid, link }) => {
        const { authority } = await import("/src/e2ee/devices.ts");
        const { approveLogin, fetchRequest } =
          await import("/src/e2ee/qrLogin.ts");
        const signal = new AbortController().signal;
        const req = await fetchRequest(link, signal);
        await approveLogin(uid, (await authority(uid)).code, req, signal);
        return req.fingerprint;
      },
      { uid: bob.user.id, link },
    );
    assert.equal(start.fingerprint, cmp);
    assert.equal((await extra.call("preview")).email, bob.user.email);
    await extra.call("finish", { fingerprint: cmp });
    assert((await extra.call("bootstrap")).imported >= 3);
    await extra.reload();
    const transferred = (await read(extra)).find((m) => m.attachments?.length)
      ?.attachments[0];
    assert.equal(transferred?.filename, "note.txt");
    const openedAfterLink = await extra.call("openFile", {
      conversation,
      encryptedFile: transferred.encryptedFile,
      data: file.data,
    });
    assert.equal(openedAfterLink.data, raw);
    console.log("imported attachment key survives restart OK");
    const other = await page(false);
    const offer = await other.evaluate(async () => {
      const { beginLogin } = await import("/src/e2ee/qrLogin.ts");
      window.pending = await beginLogin("", new AbortController().signal);
      return { qr: window.pending.qr, fingerprint: window.pending.fingerprint };
    });
    const request = await a.call("request", { qr: offer.qr });
    assert.equal(request.fingerprint, offer.fingerprint);
    await a.call("approve", { fingerprint: offer.fingerprint });
    const imported = await other.evaluate(async () => {
      const { previewLogin, finishLogin } =
        await import("/src/e2ee/qrLogin.ts");
      const signal = new AbortController().signal;
      const approved = await previewLogin(window.pending, signal);
      const response = await finishLogin(approved, signal);
      const { configureAuth } = await import("/src/api.ts");
      configureAuth(response.accessToken);
      const { ensureDevice } = await import("/src/e2ee/bootstrap.ts");
      const { receiveHistory } = await import("/src/e2ee/historyTransfer.ts");
      await ensureDevice(response.user.id, signal);
      return receiveHistory(response.user.id, signal);
    });
    assert(imported >= 3);
    console.log("browser invitation → mobile and mobile approval → browser OK");
    await a.call("eraseAccount");
    assert.equal((await a.call("bootstrap")).connected, false);
    await assert.rejects(a.call("recoveryKey"));
    assert((await extra.call("bootstrap")).connected);
    assert.deepEqual(errors, []);
    console.log(
      "attachment authentication OK,",
      wire.length,
      "mobile and fixture API requests",
    );
  } finally {
    await browser.close();
    await vite.close();
  }
}
run().catch((e) => {
  console.error(e.message, e.stack?.split("\n").slice(1, 7).join("\n"));
  process.exitCode = 1;
});
