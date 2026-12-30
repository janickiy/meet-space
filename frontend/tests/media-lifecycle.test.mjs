import assert from "node:assert/strict";
import { registerHooks } from "node:module";
import { beforeEach, afterEach, test } from "node:test";

// The application resolves extensionless TS imports through Vite; keep the test
// loader local to these modules, without adding a second compiler dependency.
registerHooks({
  /**
   * Разрешает относительные импорты TypeScript при тестировании медиаклиента.
   *
   * @param specifier — имя импортируемого модуля.
   * @param context — контекст разрешения импорта Node.js.
   * @param nextResolve — следующий обработчик разрешения импортов.
   */
  resolve(specifier, context, nextResolve) {
    if (/^\.\.?\//.test(specifier) && !/\.[a-z]+$/i.test(specifier))
      return nextResolve(`${specifier}.ts`, context);
    return nextResolve(specifier, context);
  },
});
const { ConferenceMediaClient } = await import("../src/media.ts");
const original = new Map();
const tracks = [];
const peers = [];

class Track extends EventTarget {
  kind = "video";
  id = crypto.randomUUID();
  readyState = "live";
  enabled = true;
  onended = null;
  /** Регистрирует созданную дорожку в списке тестовых ресурсов. */
  constructor() {
    super();
    tracks.push(this);
  }
  /** Переводит дорожку в состояние завершённой. */
  stop() {
    this.readyState = "ended";
  }
  /** Имитирует применение ограничений медиадорожки. */
  async applyConstraints() {}
}
class Stream {
  /**
   * Создаёт тестовый медиапоток с копией списка дорожек.
   *
   * @param tracks — исходные медиадорожки.
   */
  constructor(tracks = []) {
    this.tracks = [...tracks];
  }
  /** Возвращает копию списка дорожек потока. */
  getTracks() {
    return [...this.tracks];
  }
  /** Выбирает звуковые дорожки потока. */
  getAudioTracks() {
    return this.tracks.filter((track) => track.kind === "audio");
  }
  /** Выбирает видеодорожки потока. */
  getVideoTracks() {
    return this.tracks.filter((track) => track.kind === "video");
  }
  /**
   * Добавляет дорожку в поток без повторов.
   *
   * @param track — подключаемая дорожка.
   */
  addTrack(track) {
    if (!this.tracks.includes(track)) this.tracks.push(track);
  }
  /**
   * Исключает выбранную дорожку из потока.
   *
   * @param track — отключаемая дорожка.
   */
  removeTrack(track) {
    this.tracks = this.tracks.filter((item) => item !== track);
  }
}
class Peer {
  signalingState = "stable";
  connectionState = "new";
  transceivers = [];
  closed = false;
  /** Учитывает создание соединения WebRTC для последующей проверки его закрытия. */
  constructor() {
    peers.push(this);
  }
  /**
   * Создаёт тестовый приёмопередатчик с выбранным направлением передачи.
   *
   * @param track — публикуемая дорожка.
   * @param options — параметры направления передачи.
   */
  addTransceiver(track, options) {
    const item = {
      mid: String(this.transceivers.length),
      direction: options.direction,
      sender: {
        /** Имитирует успешную замену исходящей дорожки. */
        replaceTrack: async () => {},
      },
      receiver: {
        track: { kind: typeof track === "string" ? track : track.kind },
      },
    };
    this.transceivers.push(item);
    return item;
  }
  /** Возвращает созданные приёмопередатчики. */
  getTransceivers() {
    return this.transceivers;
  }
  /** Формирует синтетическое предложение SDP. */
  async createOffer() {
    return { type: "offer", sdp: "synthetic SDP" };
  }
  /**
   * Сохраняет локальное описание сеанса.
   *
   * @param description — предложение или ответ SDP.
   */
  async setLocalDescription(description) {
    this.localDescription = description;
  }
  /** Фиксирует закрытие тестового соединения WebRTC. */
  close() {
    this.closed = true;
    this.connectionState = "closed";
  }
}
/**
 * Временно подменяет глобальное свойство с сохранением исходного дескриптора.
 *
 * @param name — имя свойства.
 * @param value — подставляемое значение.
 */
function replaceGlobal(name, value) {
  original.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
  Object.defineProperty(globalThis, name, { configurable: true, value });
}
beforeEach(() => {
  tracks.length = 0;
  peers.length = 0;
  replaceGlobal("MediaStream", Stream);
  replaceGlobal("RTCPeerConnection", Peer);
  replaceGlobal("RTCRtpReceiver", {});
  replaceGlobal("navigator", {
    mediaDevices: {
      /** Возвращает поток с одной тестовой дорожкой. */
      getUserMedia: async () => new Stream([new Track()]),
    },
  });
});
afterEach(() => {
  for (const [name, descriptor] of original) {
    if (descriptor) Object.defineProperty(globalThis, name, descriptor);
    else delete globalThis[name];
  }
  original.clear();
});

/** Создаёт медиаклиент с журналом отправленных команд. */
function client() {
  const sent = [];
  return {
    media: new ConferenceMediaClient(
      (type, data) => {
        const id = crypto.randomUUID();
        sent.push({ id, type, data });
        return id;
      },
      () => {},
    ),
    sent,
  };
}
/**
 * Имитирует подтверждение подключения клиента к медиасерверу.
 *
 * @param media — проверяемый медиаклиент.
 * @param sent — журнал команд для сопоставления ответа.
 */
async function join(media, sent) {
  media.handle({
    version: 1,
    id: crypto.randomUUID(),
    type: "media.joined",
    replyTo: sent.find((item) => item.type === "media.join").id,
    data: {
      mediaPeerId: crypto.randomUUID(),
      workerId: "synthetic-worker",
      maxPeers: 2,
      tracks: [],
      iceServers: [],
    },
  });
  await media.queue;
}

test("100 camera join/leave cycles release all owned tracks and peers", async () => {
  const peerEvents = [
    "onicecandidate",
    "ontrack",
    "onconnectionstatechange",
    "oniceconnectionstatechange",
    "onsignalingstatechange",
  ];
  for (let cycle = 0; cycle < 100; cycle++) {
    const { media, sent } = client();
    try {
      await media.start(true, { microphoneEnabled: false });
      await join(media, sent);
      assert.equal(media.snapshot().cameraEnabled, true);
    } finally {
      media.stop();
    }
    assert.equal(media.snapshot().active, false);
    assert.equal(media.snapshot().localStream, null);
    assert.deepEqual(media.snapshot().remoteStreams, []);
    assert.equal(
      tracks.filter((track) => track.readyState === "live").length,
      0,
    );
    assert.equal(peers.filter((peer) => !peer.closed).length, 0);
  }
  assert.equal(tracks.length, 100);
  assert.equal(peers.length, 100);
  assert.deepEqual(
    {
      track: tracks.filter((track) => track.onended !== null).length,
      peer: peers.reduce(
        (count, peer) =>
          count + peerEvents.filter((name) => peer[name] !== null).length,
        0,
      ),
    },
    { track: 0, peer: 0 },
  );
});

test("replaced, ended, and released remote tracks drop their handlers", async () => {
  const { media, sent } = client();
  await media.start(false);
  await join(media, sent);
  const previous = new Track();
  const incoming = new Track();
  const last = new Track();
  const streams = [{ id: "synthetic-remote" }];
  try {
    peers[0].ontrack({ track: previous, streams });
    peers[0].ontrack({ track: incoming, streams });
    assert.equal(typeof incoming.onended, "function");
    incoming.onended();
    peers[0].ontrack({ track: last, streams });
    assert.equal(typeof last.onended, "function");
  } finally {
    media.stop();
  }
  assert.deepEqual(
    tracks.map((track) => track.onended),
    [null, null, null],
  );
});

test("capture that resolves after stop does not leave the camera running", async () => {
  let resolveCapture;
  /** Откладывает завершение захвата устройства до явного разрешения теста. */
  navigator.mediaDevices.getUserMedia = () =>
    new Promise((resolve) => {
      resolveCapture = resolve;
    });
  const { media, sent } = client();
  const start = media.start(true, { microphoneEnabled: false });
  media.stop();
  const track = new Track();
  resolveCapture(new Stream([track]));
  await start;
  assert.equal(track.readyState, "ended");
  assert.equal(sent.filter((item) => item.type === "media.join").length, 0);
  assert.equal(media.snapshot().localStream, null);
});

test("late camera constraints cannot recreate a stopped PeerConnection", async () => {
  const { media, sent } = client();
  await media.start(true, { microphoneEnabled: false });
  let release;
  /** Задерживает применение параметров захвата до вызова сохранённого обработчика. */
  tracks[0].applyConstraints = () =>
    new Promise((resolve) => {
      release = resolve;
    });
  const joined = join(media, sent);
  await Promise.resolve();
  media.stop();
  release();
  await joined;
  assert.equal(peers.length, 0);
  assert.equal(tracks[0].readyState, "ended");
  assert.equal(media.snapshot().active, false);
});

test("screen capture resolving after leave is stopped without publication", async () => {
  const { media, sent } = client();
  await media.start(false);
  await join(media, sent);
  let resolveScreen;
  /** Откладывает возврат потока демонстрации экрана. */
  navigator.mediaDevices.getDisplayMedia = () =>
    new Promise((resolve) => {
      resolveScreen = resolve;
    });
  const pending = media.startScreen();
  media.stop();
  const screen = new Track();
  resolveScreen(new Stream([screen]));
  await pending;
  assert.equal(screen.readyState, "ended");
  assert.equal(media.snapshot().localScreen, null);
  assert.equal(peers[0].closed, true);
});

test("joining without devices never asks for camera or microphone access", async () => {
  let captures = 0;
  /** Учитывает неожиданный запрос захвата и завершает его ошибкой. */
  navigator.mediaDevices.getUserMedia = async () => {
    captures++;
    throw new Error("unexpected capture");
  };
  const { media, sent } = client();
  try {
    await media.start(false);
    await join(media, sent);
    assert.equal(media.snapshot().active, true);
    assert.equal(captures, 0);
    assert.equal(media.snapshot().localStream, null);
  } finally {
    media.stop();
  }
});
