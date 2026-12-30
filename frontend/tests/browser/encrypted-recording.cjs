// Run with Node 24, Chrome and PLAYWRIGHT_MODULE_PATH (see e2ee.cjs).
const assert = require("node:assert/strict");
const { test } = require("node:test");
const path = require("node:path");
const { mkdtemp, rm } = require("node:fs/promises");
const { chromium } = require("../../../admin/tests/browser/harness.cjs");

test(
  "client recording, per-device envelopes, authenticated playback, missing and corrupt parts",
  { timeout: 60000 },
  async (t) => {
    const { createServer } = await import("vite");
    const root = path.resolve(__dirname, "../..");
    const cacheDir = await mkdtemp(
      path.join(root, "node_modules/.vite-recording-"),
    );
    const server = await createServer({
      root,
      cacheDir,
      configFile: false,
      appType: "custom",
      server: { host: "127.0.0.1", port: 0, hmr: false },
      optimizeDeps: { include: ["ts-mls", "@hpke/core"] },
      logLevel: "error",
    });
    t.after(async () => {
      await server.close();
      await rm(cacheDir, { recursive: true, force: true });
    });
    await server.listen();
    const url = "http://127.0.0.1:" + server.httpServer.address().port + "/";
    const browser = await chromium.launch({
      channel: "chrome",
      args: [
        "--use-fake-device-for-media-stream",
        "--use-fake-ui-for-media-stream",
        "--autoplay-policy=no-user-gesture-required",
      ],
    });
    t.after(() => browser.close());
    const page = await browser.newPage();
    await page.route(url, (r) =>
      r.fulfill({ contentType: "text/html", body: "<!doctype html><body>" }),
    );
    await page.goto(url);
    const result = await page.evaluate(async () => {
      const { certText, newRecoveryKey, sign } =
        await import("/src/e2ee/devices.ts");
      const { withVault } = await import("/src/e2ee/vault.ts");
      const { recordingPublicKey } = await import("/src/e2ee/recordingKeys.ts");
      const { beginRecording, openRecording } =
        await import("/src/e2ee/encryptedRecordings.ts");
      const { recordingMixer } = await import("/src/e2ee/recordingMixer.ts");
      /** Создаёт локальные ключи и данные участника для теста зашифрованной записи. */
      const local = async () => {
        const root = await newRecoveryKey(),
          key = await newRecoveryKey();
        const device = {
          userId: crypto.randomUUID(),
          deviceId: crypto.randomUUID(),
          rootKey: root.rootKey,
          publicKey: key.rootKey,
          signKey: key.code,
        };
        await withVault(device.userId, (v) => v.save({ device }));
        return {
          ...device,
          certificate: await sign(root.code, certText(device)),
          recordingKey: await recordingPublicKey(
            device.userId,
            device.deviceId,
          ),
        };
      };
      const owner = await local(),
        peer = await local(),
        other = await local();
      for (const device of [owner, peer, other])
        await withVault(device.userId, (v) =>
          v.save({ ["pin/" + owner.userId]: owner.rootKey }),
        );
      const conferenceId = crypto.randomUUID();
      let item,
        frames = [];
      const controller = new AbortController();
      let retry;
      /**
       * Подменяет передачу метаданных и фрагментов зашифрованной записи.
       *
       * @param url — адрес запроса записи.
       * @param options — HTTP-метод и тело запроса.
       */
      window.fetch = async (url, { method, body }) => {
        if (
          !url.startsWith(
            "/api/v1/conferences/" + conferenceId + "/e2ee/recordings",
          )
        )
          throw Error("unexpected server");
        if (method === "POST") {
          if (body.includes(owner.signKey) || body.includes(peer.signKey))
            throw Error("private key sent");
          const header = JSON.parse(body);
          if (!item)
            item = {
              id: header.id,
              certificate: owner.certificate,
              publicKey: owner.publicKey,
              userId: owner.userId,
              rootKey: owner.rootKey,
              conferenceId,
            };
          Object.assign(item, header, {
            status: header.parts ? "ready" : "recording",
            size: frames.reduce((n, f) => n + f.length, 0),
          });
          return Response.json({ item });
        }
        const index = Number(url.split("/").pop());
        if (method === "PUT") {
          if (!retry) {
            retry = body;
            return new Response(null, { status: 503 });
          }
          if (index === 0 && retry !== body)
            throw Error("encrypted part changed during retry");
          if (
            index !== frames.length ||
            body.size > 900 * 1024 ||
            body.type !== "application/octet-stream"
          )
            throw Error("bad upload");
          frames.push(new Uint8Array(await body.arrayBuffer()));
          return new Response(null, { status: 204 });
        }
        if (method === "GET")
          return frames[index]
            ? new Response(frames[index])
            : new Response(null, { status: 404 });
        throw Error("unexpected verb");
      };
      const stream = await navigator.mediaDevices.getUserMedia({
        video: true,
        audio: true,
      });
      const mixer = recordingMixer(() => ({
        active: true,
        e2ee: true,
        encryptionReady: true,
        cameraEnabled: true,
        microphoneEnabled: true,
        localStream: stream,
        remoteStreams: [],
      }));
      await mixer.resume();
      const upload = await beginRecording(
        conferenceId,
        owner,
        mixer.mime,
        [owner, peer],
        "participants",
        controller.signal,
      );
      const data = [];
      await new Promise((resolve, reject) => {
        /**
         * Сохраняет очередной фрагмент записи для последующей проверки.
         *
         * @param event — событие MediaRecorder с данными.
         */
        mixer.recorder.ondataavailable = (event) => data.push(event.data);
        mixer.recorder.onstop = resolve;
        mixer.start(reject);
        setTimeout(() => mixer.recorder.stop(), 1300);
      });
      mixer.close();
      if (stream.getTracks().some((t) => t.readyState !== "live"))
        throw Error("call stopped");
      stream.getTracks().forEach((t) => t.stop());
      const raw = new Blob(data);
      if (raw.size < 500) throw Error("recording empty");
      await upload.append(raw.slice(0, 200));
      await upload.append(raw.slice(200));
      const record = await upload.finish();
      /**
       * Открывает зашифрованную запись от имени выбранного участника.
       *
       * @param device — локальное устройство участника.
       * @param meta — метаданные открываемой записи.
       */
      const play = (device, meta = record) =>
        openRecording(device.userId, meta, controller.signal, () => {});
      /**
       * Проверяет, завершается ли переданная операция исключением.
       *
       * @param fn — асинхронная операция, ожидаемая с ошибкой.
       */
      const fails = async (fn) => {
        try {
          await fn();
          return false;
        } catch {
          return true;
        }
      };
      /**
       * Вычисляет SHA-256 содержимого Blob для сравнения записей.
       *
       * @param b — проверяемый фрагмент записи.
       */
      const hash = async (b) =>
        String(
          new Uint8Array(
            await crypto.subtle.digest("SHA-256", await b.arrayBuffer()),
          ),
        );
      const opened = await play(peer);
      const player = document.createElement("video");
      player.src = URL.createObjectURL(opened);
      await player.play();
      const width = player.videoWidth;
      player.pause();
      URL.revokeObjectURL(player.src);
      const denied = await fails(() => play(other));
      const truncated = await fails(() => play(peer, { ...record, parts: 1 }));
      const modified = await fails(() =>
        play(peer, { ...record, data: record.data.substring(4) }),
      );
      frames[0][13] ^= 1;
      const corrupt = await fails(() => play(peer));
      frames[0][13] ^= 1;
      frames.reverse();
      const reordered = await fails(() => play(owner));
      frames.reverse();
      const same =
        (await hash(raw)) === (await hash(await play(owner))) &&
        (await hash(raw)) === (await hash(opened));
      const opaque = (await hash(raw)) !== (await hash(new Blob(frames)));
      frames.pop();
      const missing = await fails(() => play(owner));
      // Local storage must only announce a signed status. Reject any other
      // request, including a key, a recording part or a playback download.
      const { listLocalRecordings, removeRecording } =
        await import("/src/e2ee/encryptedRecordings.ts");
      const relay = window.fetch;
      let notices = 0;
      item = undefined;
      frames = [];
      /**
       * Проверяет, что при локальной записи сервер получает только разрешённые
       * уведомления.
       *
       * @param url — адрес запроса.
       * @param options — метод и тело отправленного запроса.
       */
      window.fetch = async (url, options) => {
        const h = JSON.parse(options.body);
        if (
          options.method !== "POST" ||
          h.parts !== 0 ||
          atob(h.data) !== "meetspace/local-recording/v1"
        )
          throw Error("unexpected local upload");
        notices++;
        return relay(url, options);
      };
      const personal = await beginRecording(
        conferenceId,
        owner,
        mixer.mime,
        [owner],
        "local",
        controller.signal,
      );
      await personal.append(raw);
      await personal.renew();
      await personal.finish();
      const [saved] = await listLocalRecordings(owner.userId);
      const localOnly =
        notices === 2 &&
        !!saved?.local &&
        saved.status === "ready" &&
        (await hash(raw)) === (await hash(await play(owner, saved))) &&
        (await fails(() => play(peer, saved))) &&
        !(await listLocalRecordings(peer.userId)).length;
      await removeRecording(saved);
      const erased =
        !(await listLocalRecordings(owner.userId)).length &&
        (await fails(() => play(owner, saved)));

      return {
        width,
        same,
        opaque,
        denied,
        truncated,
        corrupt,
        modified,
        reordered,
        missing,
        localOnly,
        erased,
      };
    });
    assert.deepEqual(result, {
      width: 1280,
      same: true,
      opaque: true,
      denied: true,
      truncated: true,
      corrupt: true,
      modified: true,
      reordered: true,
      missing: true,
      localOnly: true,
      erased: true,
    });
  },
);
