// PLAYWRIGHT_MODULE_PATH may point to a standalone Playwright installation.
// Run with Node 24, Chrome, and the dependencies from frontend/package-lock.json.
const assert = require("node:assert/strict");
const { randomUUID } = require("node:crypto");
const path = require("node:path");
const { test } = require("node:test");
const { chromium } = require("../../../admin/tests/browser/harness.cjs");

const { fixture } = require("./fixtures/e2ee.cjs");

test(
  "MLS on isolated browsers protects messages, edits, search and exported history",
  { timeout: 90_000 },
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
    const aliceId = randomUUID(),
      bobId = randomUUID(),
      conversation = randomUUID();
    let api = fixture([aliceId, bobId], conversation);
    const errors = [];

    /**
     * Подключает тестовый профиль пользователя к зашифрованному чату.
     *
     * @param userId — идентификатор пользователя.
     * @param key — данные восстановления при подключении дополнительного устройства.
     */
    async function connect(userId, key) {
      const context = await browser.newContext({ serviceWorkers: "block" });
      const page = await context.newPage();
      page.on("pageerror", (error) => errors.push(error));
      await page.route("**/*", async (route) => {
        const request = route.request();
        const url = new URL(request.url());
        if (url.origin !== origin) return route.abort();
        if (url.pathname === "/fixture")
          return route.fulfill({
            contentType: "text/html",
            body: "<main></main>",
          });
        if (!url.pathname.startsWith("/api/")) return route.continue();
        try {
          const data = api.respond(request, userId);
          return data === null
            ? route.fulfill({ status: 403, json: {} })
            : route.fulfill({ json: data });
        } catch (error) {
          errors.push(error);
          return route.fulfill({ status: 500, json: {} });
        }
      });
      await page.goto(origin + "/fixture");
      const recovery = await page.evaluate(
        async ({ userId, conversation, key }) => {
          const { configureAuth } = await import("/src/api.ts");
          const devices = await import("/src/e2ee/devices.ts");
          const chat = await import("/src/e2ee/chat.ts");
          configureAuth(userId);
          const recovery = key || (await devices.newRecoveryKey());
          await devices.register(
            userId,
            recovery.rootKey,
            "Browser test",
            recovery.code,
          );
          Object.assign(window, { chat, userId, conversation, recovery });
          return recovery;
        },
        { userId, conversation, key },
      );
      return { page, recovery };
    }

    /**
     * Отправляет новое сообщение либо его зашифрованную правку.
     *
     * @param sender — профиль со страницей отправителя.
     * @param text — открытый текст для шифрования.
     * @param editing — данные редактируемого сообщения, если есть.
     */
    const send = ({ page }, text, editing) =>
      page.evaluate(
        async ({ text, editing }) => {
          const draft = {
            clientRequestId: editing?.clientRequestId || crypto.randomUUID(),
            text,
            attachmentIds: [],
          };
          return (
            await chat.sendEncrypted(userId, conversation, draft, [], editing)
          ).item;
        },
        { text, editing },
      );
    /**
     * Возвращает последнее сообщение локальной истории профиля.
     *
     * @param profile — профиль со страницей получателя.
     */
    const last = ({ page }) =>
      page.evaluate(async () =>
        (await chat.readHistoryPage(userId, conversation)).items.at(-1),
      );

    const alice = await connect(aliceId);
    const bob = await connect(bobId);
    await alice.page.evaluate(async () => {
      const { activateChat } = await import("/src/e2ee/mls.ts");
      await activateChat(userId, conversation);
    });
    const marker = "private-" + randomUUID();
    const first = await send(alice, marker + "-alice");
    assert.equal(first.text, marker + "-alice");
    // Reject a modified frame before the receiver has any cached copy. A
    // genuine delivery of the same generation must still be readable.
    const changed = Buffer.from(first.ciphertext, "base64");
    changed[changed.length - 1] ^= 1;
    api.items[0].ciphertext = changed.toString("base64");
    const damaged = await last(bob);
    assert.equal(damaged.e2eeLocked, true);
    assert.ok(!damaged.text.includes(marker));
    api.items[0].ciphertext = first.ciphertext;
    assert.equal((await last(bob)).text, first.text);
    const reply = await send(bob, marker + "-bob");
    assert.equal((await last(alice)).text, reply.text);
    const edit = await send(bob, marker + "-edited", reply);
    assert.equal(edit.id, reply.id);
    assert.equal(edit.version, 2);
    assert.notEqual(edit.ciphertext, reply.ciphertext);
    assert.equal((await last(alice)).text, edit.text);

    // A cached message is still bound to the authenticated reply target.
    const record = api.items.at(-1);
    record.replyTo = first.id;
    assert.equal((await last(alice)).e2eeLocked, true);
    record.replyTo = null;
    assert.equal((await last(alice)).text, edit.text);

    const results = await alice.page.evaluate(async (text) => {
      const { searchHistory } = await import("/src/e2ee/search.ts");
      const page = await searchHistory(
        userId,
        conversation,
        text,
        undefined,
        new AbortController().signal,
      );
      return page.items.map((row) => row.id);
    }, edit.text);
    assert.deepEqual(results, [edit.id]);
    const archive = await alice.page.evaluate(async () => {
      const { exportHistory } = await import("/src/e2ee/backup.ts");
      return (
        await exportHistory(userId, recovery.rootKey, recovery.code)
      ).text();
    });
    assert.ok(!archive.includes(marker));
    const second = await connect(aliceId, alice.recovery);
    assert.equal((await last(second)).e2eeLocked, true);
    const restored = await second.page.evaluate(async (archive) => {
      const { importHistory } = await import("/src/e2ee/backup.ts");
      return importHistory(
        userId,
        recovery.rootKey,
        recovery.code,
        new Blob([archive]),
      );
    }, archive);
    assert.equal(restored, 2);
    assert.equal((await last(second)).text, edit.text);

    const rotated = await send(bob, marker + "-new-device");
    assert.equal(api.sessions.size, 2);
    assert.notEqual(rotated.e2eeSessionId, edit.e2eeSessionId);
    for (const device of [alice, second])
      assert.equal((await last(device)).text, rotated.text);
    for (const secret of [marker, alice.recovery.code, bob.recovery.code])
      assert.ok(
        !api.requests.some((request) => request.includes(secret)),
        "Private data escaped to the API",
      );
    // No manual activation and no extra device are needed in a new group.
    // The first send after new members enroll starts a fresh session.
    const participants = [randomUUID()];
    api = fixture(participants, conversation, true);
    const owner = await connect(participants[0]);
    const note = await send(owner, marker + "-note");
    assert.equal((await last(owner)).text, note.text);
    assert.deepEqual(api.sessions.get(note.e2eeSessionId).recipients, []);
    participants.push(randomUUID(), randomUUID());
    for (const id of participants.slice(1)) api.devices.set(id, []);
    const member = await connect(participants[1]);
    await assert.rejects(send(owner, marker + "-blocked"), /Каждому участнику/);
    assert.equal(api.items.length, 1);
    const invited = await connect(participants[2]);
    const groupMessage = await send(member, marker + "-group");
    assert.notEqual(groupMessage.e2eeSessionId, note.e2eeSessionId);
    for (const device of [owner, invited])
      assert.equal((await last(device)).text, groupMessage.text);
    assert.ok(!api.requests.some((r) => r.includes(marker)));
    assert.deepEqual(errors, []);
  },
);
