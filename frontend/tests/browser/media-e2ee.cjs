const assert = require("node:assert/strict");
const path = require("node:path");
const { test } = require("node:test");
const { chromium } = require("../../../admin/tests/browser/harness.cjs");

test(
  "Chrome sends Opus and VP8 through MLS/SFrame transforms, rotates on join and rejects downgrade",
  { timeout: 60_000 },
  async (t) => {
    const { createServer } = await import("vite");
    const server = await createServer({
      root: path.resolve(__dirname, "../.."),
      configFile: false,
      appType: "custom",
      server: { host: "127.0.0.1", port: 0, hmr: false },
      optimizeDeps: { include: ["ts-mls", "@hpke/core"] },
      logLevel: "error",
    });
    t.after(() => server.close());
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
    const errors = [];
    page.on("pageerror", (error) => errors.push(error.message));
    const result = await page.evaluate(async () => {
      const { certText, newRecoveryKey, sign } =
        await import("/src/e2ee/devices.ts");
      const { withVault } = await import("/src/e2ee/vault.ts");
      const { connectMediaKeys, getMediaDevices } =
        await import("/src/e2ee/mediaKeys.ts");
      const conferenceId = crypto.randomUUID();
      const relay = {
        enabled: true,
        version: crypto.randomUUID(),
        roster: [],
        envelopes: [],
      };
      const devices = new Map();
      const original = window.fetch;
      /** Обновляет версию состава комнаты и очищает ранее переданные конверты. */
      const change = () => {
        relay.version = crypto.randomUUID();
        relay.envelopes = [];
      };
      /**
       * Перехватывает обмен ключами конференции и передаёт остальные запросы браузеру.
       *
       * @param url — адрес перехваченного запроса.
       * @param options — параметры запроса fetch.
       */
      window.fetch = async (url, options) => {
        if (!url.startsWith("/api/v1/conferences/"))
          return original(url, options);
        const body = options.body && JSON.parse(options.body);
        if (options.method === "GET") return Response.json(relay);
        if (options.method === "DELETE") {
          relay.roster = relay.roster.filter(
            (peer) => !url.endsWith("/" + peer.peerId),
          );
          change();
        } else if (url.endsWith("/peers")) {
          if (!relay.roster.some((p) => p.peerId === body.peerId)) {
            relay.roster.push({ ...devices.get(body.deviceId), ...body });
            change();
          }
        } else if (url.endsWith("/envelopes")) {
          if (body.version !== relay.version)
            return Response.json({ message: "conflict" }, { status: 409 });
          relay.envelopes.push(body);
        } else throw Error("Unexpected relay request");
        return new Response(null, { status: 204 });
      };
      const failures = [];
      /**
       * Ожидает готовности участников с проверкой накопленных ошибок.
       *
       * @param fn — асинхронная проверка готовности.
       */
      async function waitFor(fn) {
        for (let i = 0; i < 140; i++) {
          if (failures.length) throw Error(failures.join(" / "));
          if (await fn()) return;
          await new Promise((resolve) => setTimeout(resolve, 100));
        }
        throw Error("Timed out: " + fn);
      }
      const clients = [];
      /** Регистрирует локальное устройство и подключает его к обмену ключами комнаты. */
      async function join() {
        const userId = crypto.randomUUID(),
          deviceId = crypto.randomUUID();
        const root = await newRecoveryKey(),
          key = await newRecoveryKey();
        const identity = {
          userId,
          deviceId,
          publicKey: key.rootKey,
          rootKey: root.rootKey,
        };
        devices.set(deviceId, {
          ...identity,
          certificate: await sign(root.code, certText(identity)),
        });
        await withVault(userId, (v) =>
          v.save({ device: { ...identity, signKey: key.code } }),
        );
        const abort = new AbortController();
        let generation = "";
        const connection = await connectMediaKeys(
          conferenceId,
          {
            userId,
            required: true,
            /** Имитирует допуск участника в комнату. */
            admitted: () => true,
          },
          abort.signal,
          (ready) => {
            generation = ready ? relay.version : "";
          },
          (message) => failures.push(message),
        );
        const client = {
          ...connection,
          abort,
          /** Проверяет получение актуальной версии ключей комнаты. */
          ready: () => generation === relay.version,
        };
        clients.push(client);
        await waitFor(() => clients.every((c) => c.ready()));
        return client;
      }
      const a = await join(),
        b = await join();
      const stream = await navigator.mediaDevices.getUserMedia({
        video: true,
        audio: true,
      });
      const sender = new RTCPeerConnection(),
        receiver = new RTCPeerConnection();
      const audio = document.createElement("audio"),
        video = document.createElement("video");
      document.body.append(audio, video);
      /**
       * Настраивает передачу ICE-кандидатов между тестовыми соединениями.
       *
       * @param source — отправитель кандидатов.
       * @param destination — получатель кандидатов.
       */
      const ice = (source, destination) => {
        /**
         * Добавляет ICE-кандидата после применения удалённого описания сеанса.
         *
         * @param event — событие с очередным кандидатом.
         */
        source.onicecandidate = async ({ candidate }) => {
          if (!candidate) return;
          await waitFor(() => destination.remoteDescription);
          await destination.addIceCandidate(candidate);
        };
      };
      ice(sender, receiver);
      ice(receiver, sender);
      for (const track of stream.getTracks()) {
        const kind = track.kind;
        const tx = sender.addTransceiver(track, { direction: "sendonly" });
        tx.setCodecPreferences(
          RTCRtpReceiver.getCapabilities(kind).codecs.filter(
            (c) =>
              c.mimeType.toLowerCase() ===
              (kind === "audio" ? "audio/opus" : "video/vp8"),
          ),
        );
        a.transform.send(tx.sender, kind === "audio" ? "microphone" : "camera");
      }
      /**
       * Подключает расшифровку и направляет принятую дорожку в аудио- или видеоэлемент.
       *
       * @param event — событие с приёмником RTP и медиадорожкой.
       */
      receiver.ontrack = ({ receiver: rx, track }) => {
        b.transform.receive(rx);
        const element = track.kind === "audio" ? audio : video;
        element.srcObject = new MediaStream([track]);
        void element.play();
      };
      await sender.setLocalDescription(await sender.createOffer());
      await receiver.setRemoteDescription(sender.localDescription);
      await receiver.setLocalDescription(await receiver.createAnswer());
      await sender.setRemoteDescription(receiver.localDescription);
      /** Собирает энергию входящего звука и число декодированных кадров WebRTC. */
      const stats = async () => {
        const values = Array.from((await receiver.getStats()).values()).filter(
          (s) => s.type === "inbound-rtp",
        );
        return [
          values.find((s) => s.kind === "audio")?.totalAudioEnergy || 0,
          values.find((s) => s.kind === "video")?.framesDecoded || 0,
        ];
      };
      /** Проверяет поступление новых аудиоданных и видеокадров между замерами. */
      const verifyDelivery = async () => {
        const [sound, frames] = await stats();
        await waitFor(async () => {
          const [energy, decoded] = await stats();
          return energy > sound && decoded > frames + 2;
        });
      };
      await verifyDelivery();
      const c = await join();
      const verified = (await getMediaDevices(conferenceId)).length;
      await verifyDelivery();
      clients.pop();
      c.abort.abort();
      await waitFor(
        () => relay.roster.length === 2 && clients.every((c) => c.ready()),
      );
      await verifyDelivery();
      relay.roster[0].publicKey = "tampered";
      for (let i = 0; i < 60 && !failures.length; i++)
        await new Promise((resolve) => setTimeout(resolve, 100));
      const tamperDetected = failures.length > 0;
      for (const client of clients) client.abort.abort();
      sender.close();
      receiver.close();
      stream.getTracks().forEach((track) => track.stop());
      relay.enabled = false;
      const downgrade = await connectMediaKeys(
        conferenceId,
        { required: true },
        new AbortController().signal,
        () => {},
        () => {},
      ).then(
        () => false,
        () => true,
      );
      return { verified, downgrade, tamperDetected };
    });
    assert.deepEqual(errors, []);
    assert.deepEqual(result, {
      verified: 3,
      downgrade: true,
      tamperDetected: true,
    });
  },
);
