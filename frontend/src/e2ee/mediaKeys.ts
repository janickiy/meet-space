import {
  clientStateDecoder,
  decode,
  encode,
  getGroupMembers,
  joinGroup,
  mlsExporter,
  mlsMessageDecoder,
  mlsMessageEncoder,
  protocolVersions,
  wireformats,
  type ClientState,
} from "ts-mls";
import { ApiError, request } from "../api";
import { prepare } from "./background";
import {
  checkMembers,
  currentDevice,
  sign,
  verify,
  type Device,
  type LocalDevice,
  type Member,
} from "./devices";
import {
  checkState,
  decodePackage,
  deviceIdentity,
  generatePackage,
  identity,
  makeContext,
  suite,
} from "./protocol";
import { base64, bytes, digest, string, utf8, withVault } from "./vault";
import { recordingPublicKey } from "./recordingKeys";
import { MediaTransform } from "./mediaTransform";

type RegisteredPeer = Device & {
  rootKey: string;
  peerId: string;
  ephemeral: string;
  signature: string;
};
type Envelope = {
  peerId: string;
  version: string;
  data: string;
  signature: string;
};
type Directory = {
  enabled: boolean;
  version: string;
  roster: RegisteredPeer[];
  envelopes: Envelope[];
};
type RecordingDevice = Device & { rootKey: string; recordingKey: string };
type ActiveRoster = {
  peerId: string;
  revalidate: () => Promise<RecordingDevice[]>;
};
const rosters = new Map<string, ActiveRoster>();

/**
 * Возвращает известные устройства медиасеанса.
 *
 * @param conferenceId — Идентификатор конференции.
 */
export async function getMediaDevices(conferenceId: string) {
  const roster = rosters.get(conferenceId);
  if (!roster) throw new Error("Дождитесь проверки устройств участников.");
  return roster.revalidate();
}

export type MediaPolicyOptions = {
  userId: string;
  required: boolean;
  clientId?: string;
  admitted: (userId: string) => boolean;
};

/**
 * Формирует подписываемое описание подключения к конференции.
 *
 * @param conferenceId — Идентификатор конференции.
 * @param peer — Подключение участника к медиасеансу.
 */
function peerText(
  conferenceId: string,
  peer: Pick<RegisteredPeer, "userId" | "deviceId" | "peerId" | "ephemeral">,
) {
  return [
    "meetspace/media-peer/v1",
    conferenceId,
    peer.userId,
    peer.deviceId,
    peer.peerId,
    peer.ephemeral,
  ].join("\n");
}

/**
 * Формирует данные для подписи сообщения с ключами конференции.
 *
 * @param conferenceId — Идентификатор конференции.
 * @param sender — Отправитель сообщения.
 * @param version — Версия состава участников.
 * @param data — Подписываемые данные обмена.
 */
function envelopeText(
  conferenceId: string,
  sender: RegisteredPeer,
  version: string,
  data: string,
) {
  return [
    "meetspace/media-envelope/v1",
    conferenceId,
    sender.userId,
    sender.deviceId,
    sender.peerId,
    version,
    data,
  ].join("\n");
}

// A tab has its own signing identity and short-lived MLS last-resort
// KeyPackage (RFC 9420 §16.8). Its trusted device certifies the entire binding.
// The private package is never persisted or shared with a second call.
/**
 * Регистрирует локальное устройство для обмена медиаключами.
 *
 * @param conferenceId — Идентификатор конференции.
 * @param local — Данные локального устройства.
 */
async function register(conferenceId: string, local: LocalDevice) {
  const peerId = crypto.randomUUID();
  const signing = await (await suite()).signature.keygen();
  const own = {
    ...local,
    deviceId: peerId,
    signKey: base64(signing.signKey),
    publicKey: base64(signing.publicKey),
  };
  signing.signKey.fill(0);
  const pair = await generatePackage(own);
  const keyPackage = base64(
    encode(mlsMessageEncoder, {
      keyPackage: pair.publicPackage,
      wireformat: wireformats.mls_key_package,
      version: protocolVersions.mls10,
    }),
  );
  const recordingKey = await recordingPublicKey(local.userId, local.deviceId);
  const ephemeral = base64(utf8(JSON.stringify({ keyPackage, recordingKey })));
  const signature = await sign(
    local.signKey,
    peerText(conferenceId, { ...local, peerId, ephemeral }),
  );
  const leave = await sign(
    local.signKey,
    [
      "meetspace/media-leave/v1",
      conferenceId,
      local.userId,
      local.deviceId,
      peerId,
    ].join("\n"),
  );
  return {
    own,
    pair,
    leave,
    registration: { deviceId: local.deviceId, peerId, ephemeral, signature },
  };
}
type Registration = Awaited<ReturnType<typeof register>>;

/** Создаёт ошибку проверки ключей участников. */
const invalid = () =>
  new Error("Не удалось подтвердить ключи участников. Медиасвязь остановлена.");

/**
 * Проверяет устройства и подписи текущего состава комнаты.
 *
 * @param conferenceId — Идентификатор конференции.
 * @param local — Данные локального устройства.
 * @param roster — Реестр участников и их устройств.
 */
async function authenticate(
  conferenceId: string,
  local: LocalDevice,
  roster: RegisteredPeer[],
) {
  const members = new Map<string, Member>();
  const devices = new Map<string, RecordingDevice>();
  const keys = new Map<string, string>();
  const ephemeralMembers: Member[] = [];
  for (const p of roster) {
    await verify(p.publicKey, peerText(conferenceId, p), p.signature);
    const { keyPackage, recordingKey } = JSON.parse(string(bytes(p.ephemeral)));
    if (
      typeof recordingKey !== "string" ||
      bytes(recordingKey).length !== 32 ||
      typeof keyPackage !== "string"
    )
      throw invalid();
    const kp = decodePackage(keyPackage);
    const { userId, deviceId, rootKey, publicKey, certificate } = p;
    const id = deviceIdentity(p);
    const previous = devices.get(id);
    if (
      p.revokedAt ||
      (previous &&
        (previous.publicKey !== publicKey ||
          previous.recordingKey !== recordingKey ||
          previous.certificate !== certificate))
    )
      throw invalid();
    const member = members.get(userId) ?? {
      userId,
      rootKey,
      devices: [] as Device[],
    };
    if (member.rootKey !== rootKey) throw invalid();
    if (!previous) {
      const device = {
        userId,
        deviceId,
        publicKey,
        certificate,
        rootKey,
        recordingKey,
      };
      devices.set(id, device);
      member.devices.push(device);
      members.set(userId, member);
    }
    const leaf = {
      userId,
      deviceId: p.peerId,
      publicKey: base64(kp.leafNode.signaturePublicKey),
      certificate,
      package: { id: p.peerId, data: keyPackage },
    };
    if (identity(kp.leafNode.credential) !== deviceIdentity(leaf))
      throw invalid();
    keys.set(deviceIdentity(leaf), leaf.publicKey);
    ephemeralMembers.push({ userId, rootKey, devices: [leaf] });
  }
  await withVault(local.userId, (vault) =>
    checkMembers(vault, Array.from(members.values()), local),
  );
  return { keys, ephemeralMembers, devices: Array.from(devices.values()) };
}

/**
 * Получает ключевой материал текущей версии состава.
 *
 * @param conferenceId — Идентификатор конференции.
 * @param local — Данные локального устройства.
 * @param registration — Регистрация устройства в медиасеансе.
 * @param directory — Актуальный реестр устройств.
 * @param rosterDigest — Контрольная сумма состава участников.
 */
async function derive(
  conferenceId: string,
  local: LocalDevice,
  registration: Registration,
  directory: Directory,
  rosterDigest: string,
) {
  const { version, roster, envelopes } = directory;
  const leader = roster[0];
  const { own, pair } = registration;
  const { keys, ephemeralMembers, devices } = await authenticate(
    conferenceId,
    local,
    roster,
  );
  const conversation = "media/" + conferenceId + "/" + rosterDigest;
  let state: ClientState | undefined;
  let publish: Envelope | undefined;
  if (leader.peerId === own.deviceId) {
    if (envelopes.length) throw invalid();
    const result = await prepare({
      kind: "group",
      local: own,
      conversation,
      id: version,
      keys,
      members: ephemeralMembers,
    });
    state = decode(clientStateDecoder, bytes(result.encoded));
    const data = base64(
      utf8(JSON.stringify({ rosterDigest, welcome: result.body.welcome })),
    );
    const signature = await sign(
      local.signKey,
      envelopeText(conferenceId, leader, version, data),
    );
    publish = { peerId: leader.peerId, version, data, signature };
  } else {
    const envelope = envelopes[0];
    if (
      envelopes.length !== 1 ||
      envelope.version !== version ||
      envelope.peerId !== leader.peerId
    )
      throw invalid();
    await verify(
      leader.publicKey,
      envelopeText(conferenceId, leader, version, envelope.data),
      envelope.signature,
    );
    const body = JSON.parse(string(bytes(envelope.data)));
    if (body.rosterDigest !== rosterDigest) throw invalid();
    const message = decode(mlsMessageDecoder, bytes(body.welcome));
    if (message?.wireformat !== wireformats.mls_welcome) throw invalid();
    state = await joinGroup({
      context: await makeContext(keys),
      welcome: message.welcome,
      keyPackage: pair.publicPackage,
      privateKeys: structuredClone(pair.privatePackage),
    });
  }
  if (!state) throw invalid();
  checkState(conversation, version, state, own, keys);
  const members = getGroupMembers(state);
  if (
    identity(members[0].credential) !==
    deviceIdentity({ userId: leader.userId, deviceId: leader.peerId })
  )
    throw invalid();
  const self = members.findIndex(
    (leaf) => identity(leaf.credential) === deviceIdentity(own),
  );
  const base = await mlsExporter(
    state.keySchedule.exporterSecret,
    "SFrame 1.0 Base Key",
    new Uint8Array(),
    16,
    await suite(),
  );
  state.keySchedule.exporterSecret.fill(0);
  const transferable = new Uint8Array(base);
  base.fill(0);
  return {
    base: transferable,
    members: members.length,
    self,
    publish,
    devices,
  };
}

// The worker enforces this lease independently of the React event loop.
const LEASE = 12_000;
const RELAY_TIMEOUT = 8_000;
/**
 * Подключает обмен медиаключами и следит за изменениями участников.
 *
 * @param conferenceId — Идентификатор конференции.
 * @param options — Параметры подключения текущего устройства.
 * @param signal — Сигнал отмены операции.
 * @param onReady — Обработчик готовности ключей конференции.
 * @param onFailure — Обработчик сбоя обмена медиаключами.
 */
export async function connectMediaKeys(
  conferenceId: string,
  options: MediaPolicyOptions,
  signal: AbortSignal,
  onReady: (ready: boolean) => void,
  onFailure: (message: string) => void,
) {
  const path = "/conferences/" + encodeURIComponent(conferenceId) + "/e2ee";
  /** Ограничивает время сетевого запроса. */
  const timeout = () =>
    AbortSignal.any([signal, AbortSignal.timeout(RELAY_TIMEOUT)]);
  /** Загружает актуальный реестр медиасеанса. */
  const read = () => request<Directory>(path, { signal: timeout() });
  const policy = await read();
  if (policy.enabled !== true) {
    if (options.required || policy.enabled !== false) throw invalid();
    return;
  }
  if (options.userId && !(await currentDevice(options.userId))) {
    // A user can answer an incoming call before first-login enrollment finishes.
    const { ensureDevice } = await import("./bootstrap");
    await ensureDevice(options.userId, signal);
  }
  const local = options.userId
    ? await currentDevice(options.userId)
    : undefined;
  if (!local)
    throw new Error(
      "Подключите это устройство в настройках шифрования, чтобы участвовать в защищённом звонке.",
    );
  const account = local;
  const session = await register(conferenceId, account);
  signal.throwIfAborted();
  const { peerId } = session.registration;
  const transform = new MediaTransform(() =>
    onFailure("Ошибка шифрования медиапотока. Подключитесь снова."),
  );
  let timer: ReturnType<typeof setTimeout>;
  let heartbeat = 0;
  let waitingSince = Date.now();
  let active:
    | {
        version: string;
        digest: string;
        envelope: string;
        devices: RecordingDevice[];
      }
    | undefined;
  const retired = new Set<string>();
  /** Убирает из кэша состав закрываемого подключения. */
  const unpublish = () => {
    if (rosters.get(conferenceId)?.peerId === peerId)
      rosters.delete(conferenceId);
  };
  signal.addEventListener(
    "abort",
    () => {
      clearTimeout(timer);
      unpublish();
      transform.stop();
      for (const value of Object.values(session.pair.privatePackage))
        if (value instanceof Uint8Array) value.fill(0);
      void request(path + "/peers/" + peerId, {
        method: "DELETE",
        body: { signature: session.leave },
        signal: AbortSignal.timeout(5000),
      }).catch(() => {});
    },
    { once: true },
  );
  /** Обновляет регистрацию локального подключения. */
  async function enroll() {
    await request(path + "/peers", {
      method: "POST",
      body: { ...session.registration, clientId: options.clientId },
      signal: timeout(),
    });
    heartbeat = Date.now();
  }
  await enroll();
  /** Сверяет состав и обновляет медиаключи. */
  async function sync() {
    if (Date.now() - heartbeat >= 10_000) await enroll();
    const started = Date.now();
    const directory = await read();
    signal.throwIfAborted();
    const { roster, version, envelopes } = directory;
    if (
      !directory.enabled ||
      !version ||
      !roster.length ||
      roster.length > 100 ||
      retired.has(version)
    )
      throw invalid();
    roster.sort((a, b) =>
      a.peerId < b.peerId ? -1 : a.peerId > b.peerId ? 1 : 0,
    );
    const own = roster.find((p) => p.peerId === peerId);
    if (
      !own ||
      own.signature !== session.registration.signature ||
      own.ephemeral !== session.registration.ephemeral ||
      own.userId !== options.userId ||
      own.deviceId !== session.registration.deviceId ||
      roster.some((p, i) => !p.peerId || p.peerId === roster[i - 1]?.peerId)
    )
      throw invalid();
    const fingerprint = await digest(
      JSON.stringify(
        roster.map((p) => [
          p.userId,
          p.deviceId,
          p.rootKey,
          p.publicKey,
          p.certificate,
          p.peerId,
          p.ephemeral,
          p.signature,
        ]),
      ),
    );
    const expires = started + LEASE;
    if (active && active.version !== version) {
      retired.add(active.version);
      active = undefined;
      waitingSince = Date.now();
      transform.suspend();
      unpublish();
      onReady(false);
    }
    // A just-admitted participant may appear in the relay before WS presence.
    // Wait for that event before sending any key to the new device.
    if (roster.some((p) => !options.admitted(p.userId))) {
      if (active) {
        // Do not reinstall the same key with a reset nonce counter if
        // presence catches up before the relay rotates to another group.
        transform.refresh(0);
        unpublish();
        onReady(false);
      }
      if (!waitingSince) waitingSince = Date.now();
      return;
    }
    if (active) {
      if (
        fingerprint !== active.digest ||
        envelopes.length !== 1 ||
        envelopes[0].signature !== active.envelope ||
        envelopes[0].version !== version ||
        envelopes[0].peerId !== roster[0].peerId
      )
        throw invalid();
      transform.refresh(expires);
    } else {
      if (roster[0].peerId !== peerId && !envelopes.length) return;
      const key = await derive(
        conferenceId,
        account,
        session,
        directory,
        fingerprint,
      );
      signal.throwIfAborted();
      if (key.publish) {
        try {
          await request(path + "/envelopes", {
            method: "POST",
            body: key.publish,
            signal: timeout(),
          });
        } catch (error) {
          key.base.fill(0);
          if (error instanceof ApiError && error.status === 409) return;
          throw error;
        }
      }
      signal.throwIfAborted();
      if (Date.now() >= expires) throw invalid();
      transform.install(key.base, key.members, key.self, expires);
      active = {
        version,
        digest: fingerprint,
        envelope: (key.publish ?? envelopes[0]).signature,
        devices: key.devices,
      };
    }
    waitingSince = 0;
    rosters.set(conferenceId, { peerId, revalidate });
    onReady(true);
  }
  // Serialize speaker changes with the explicit directory read immediately
  // before a recording. A participant may join in between periodic polls.
  let pending = Promise.resolve();
  /** Ставит синхронизацию в очередь за предыдущей проверкой. */
  function synchronize() {
    pending = pending.then(sync);
    return pending;
  }
  /** Запрашивает повторную проверку действительности ключей. */
  async function revalidate() {
    const until = Date.now() + RELAY_TIMEOUT;
    do {
      signal.throwIfAborted();
      await synchronize();
      signal.throwIfAborted();
      if (
        active &&
        !waitingSince &&
        rosters.get(conferenceId)?.peerId === peerId
      )
        return active.devices.map((device) => ({ ...device }));
      await new Promise((resolve) => setTimeout(resolve, 500));
    } while (Date.now() < until);
    throw invalid();
  }
  /** Запускает периодическую синхронизацию ключей. */
  async function poll() {
    try {
      await synchronize();
      if (waitingSince && Date.now() - waitingSince > 35_000)
        throw new Error(
          "Не удалось согласовать ключи медиасвязи. Подключитесь снова.",
        );
      if (!signal.aborted)
        timer = setTimeout(() => void poll(), active ? 2000 : 900);
    } catch (error) {
      if (!signal.aborted)
        onFailure(
          error instanceof Error && !(error instanceof TypeError)
            ? error.message
            : "Не удалось обновить ключи медиасвязи.",
        );
    }
  }
  void poll();
  return { transform, peerId };
}
