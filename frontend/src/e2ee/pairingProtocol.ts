import { serverOrigin } from "./runtime.ts";
import {
  Aes256Gcm,
  CipherSuite,
  DhkemX25519HkdfSha256,
  HkdfSha256,
} from "@hpke/core";
import { ApiError } from "../api";
import {
  approveDevice,
  certText,
  currentDevice,
  devices,
  pendingDevice,
  register,
  sign,
  verify,
} from "./devices";
import { getSync, putSync, verifySync } from "./sync";
import { sendHistory, type Transfer } from "./historyTransfer";
import { base64, bytes, digest, utf8, withVault, string } from "./vault";

// The private HPKE key is kept only in the requesting tab for this attempt.
// The QR carries public data. It is never a credential for account recovery.
const protocol = "meetspace/pair/v1";
const lifetime = 5 * 60_000;
export const uuid = /^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/;
export const hpke = new CipherSuite({
  kem: new DhkemX25519HkdfSha256(),
  kdf: new HkdfSha256(),
  aead: new Aes256Gcm(),
});
const info = utf8(protocol).buffer;

/**
 * Проверяет срок действия предложения подключения.
 *
 * @param expires — Время окончания действия.
 */
export function checkTime(expires: number) {
  const now = Date.now();
  if (
    !Number.isSafeInteger(expires) ||
    expires <= now ||
    expires > now + lifetime
  )
    throw new Error(
      "Покажите новый QR-код и проверьте время на обоих устройствах.",
    );
}

/**
 * Проверяет название подключаемого устройства.
 *
 * @param label — Отображаемое название устройства.
 */
export function validLabel(label: string) {
  return (
    label &&
    label.trim() === label &&
    label.length <= 50 &&
    !/[\p{Cc}\p{Cf}\p{Cs}\p{Zl}\p{Zp}]/u.test(label)
  );
}

/**
 * Вычисляет код сверки для предложения подключения.
 *
 * @param qr — Содержимое QR-кода устройства.
 */
export async function fingerprint(qr: string) {
  const hex = Array.from(bytes(await digest(qr)).subarray(0, 4), (b) =>
    b.toString(16).padStart(2, "0"),
  )
    .join("")
    .toUpperCase();
  return hex.slice(0, 4) + " " + hex.slice(4);
}

/**
 * Создаёт запрос для показа на подключаемом устройстве.
 *
 * @param userId — Идентификатор пользователя.
 * @param rootKey — Открытый корневой ключ аккаунта.
 * @param name — Название подключаемого устройства.
 */
export async function makeOffer(userId: string, rootKey: string, name: string) {
  const label = name.trim();
  if (!validLabel(label)) throw new Error("Проверьте название устройства.");
  const pending = await pendingDevice(userId, rootKey);
  const keys = await hpke.kem.generateKeyPair();
  const ephemeral = base64(
    new Uint8Array(await hpke.kem.serializePublicKey(keys.publicKey)),
  );
  const expires = Date.now() + lifetime;
  const id = crypto.randomUUID();
  const { deviceId, publicKey } = pending;
  const message = [
    protocol,
    serverOrigin(),
    userId,
    rootKey,
    deviceId,
    publicKey,
    id,
    expires,
    ephemeral,
    label,
  ].join("\n");
  const qr = message + "\n" + (await sign(pending.signKey, message));
  return {
    userId,
    rootKey,
    deviceId,
    publicKey,
    id,
    expires,
    label,
    qr,
    privateKey: keys.privateKey,
    fingerprint: await fingerprint(qr),
  };
}

/**
 * Проверяет данные запроса из QR-кода.
 *
 * @param userId — Идентификатор пользователя.
 * @param qr — Содержимое QR-кода устройства.
 */
export async function scanOffer(userId: string, qr: string) {
  const invalid = new Error(
    "Откройте QR-код подключения в своём аккаунте MeetSpace на новом устройстве.",
  );
  if (qr.length > 1024) throw invalid;
  const fields = qr.split("\n");
  const [
    version,
    origin,
    account,
    rootKey,
    deviceId,
    publicKey,
    id,
    time,
    ephemeral,
    label,
    signature,
  ] = fields;
  if (
    fields.length !== 11 ||
    version !== protocol ||
    origin !== serverOrigin() ||
    account !== userId ||
    !uuid.test(deviceId) ||
    !uuid.test(id) ||
    !validLabel(label) ||
    !/^\d{13}$/.test(time)
  )
    throw invalid;
  const expires = Number(time);
  checkTime(expires);
  const local = await currentDevice(userId);
  if (
    !local ||
    local.userId !== userId ||
    local.rootKey !== rootKey ||
    local.deviceId === deviceId
  )
    throw invalid;
  try {
    if (
      bytes(publicKey).length !== 32 ||
      bytes(ephemeral).length !== 32 ||
      bytes(signature).length !== 64
    )
      throw invalid;
    await verify(publicKey, fields.slice(0, -1).join("\n"), signature);
  } catch {
    throw invalid;
  }
  return {
    qr,
    id,
    rootKey,
    label,
    expires,
    deviceId,
    publicKey,
    ephemeral,
    fingerprint: await fingerprint(qr),
  };
}

/**
 * Проверяет связь отправителя и получателя с аккаунтом.
 *
 * @param userId — Идентификатор пользователя.
 * @param rootKey — Открытый корневой ключ аккаунта.
 * @param senderId — Идентификатор устройства отправителя.
 * @param targetId — Идентификатор устройства получателя.
 * @param signal — Сигнал отмены операции.
 */
export async function checkSender(
  userId: string,
  rootKey: string,
  senderId: string,
  targetId: string,
  signal: AbortSignal,
) {
  const list = await devices(signal);
  const sender = list.devices.find(
    (d) => d.deviceId === senderId && d.userId === userId && !d.revokedAt,
  );
  if (
    list.rootKey !== rootKey ||
    !sender ||
    list.devices.some((d) => d.deviceId === targetId)
  )
    throw new Error("Список устройств изменился. Повторите подключение.");
  await verify(rootKey, certText(sender), sender.certificate);
  return sender;
}

// Called only after the user compares the fingerprint and confirms on the
// trusted device. The relay receives a signed envelope, no secret or history.
/**
 * Подписывает подтверждение для нового устройства.
 *
 * @param userId — Идентификатор пользователя.
 * @param code — Резервный код восстановления доступа.
 * @param qr — Содержимое QR-кода устройства.
 * @param signal — Сигнал отмены операции.
 */
export async function approveOffer(
  userId: string,
  code: string,
  qr: string,
  signal: AbortSignal,
) {
  const offer = await scanOffer(userId, qr);
  const local = await currentDevice(userId);
  if (!local || local.rootKey !== offer.rootKey)
    throw new Error("Аккаунт изменился.");
  const sender = await checkSender(
    userId,
    local.rootKey,
    local.deviceId,
    offer.deviceId,
    signal,
  );
  if (sender.publicKey !== local.publicKey)
    throw new Error("Ключ устройства изменился.");
  const recipientPublicKey = await hpke.kem.deserializePublicKey(
    bytes(offer.ephemeral).buffer,
  );
  const context = await hpke.createSenderContext({ recipientPublicKey, info });
  signal.throwIfAborted();
  const certificate = await approveDevice(
    userId,
    code,
    offer.deviceId + "." + offer.publicKey,
  );
  const transfer = await sendHistory(local, offer.deviceId, offer.id, signal);
  const sealed = await context.seal(
    transfer
      ? utf8(JSON.stringify({ certificate, transfer })).buffer
      : bytes(certificate).buffer,
    utf8(qr + "\n" + local.deviceId).buffer,
  );
  const data = new Uint8Array(context.enc.byteLength + sealed.byteLength);
  data.set(new Uint8Array(context.enc));
  data.set(new Uint8Array(sealed), context.enc.byteLength);
  checkTime(offer.expires);
  signal.throwIfAborted();
  await putSync(
    userId,
    "pair",
    offer.id,
    local.deviceId,
    local.signKey,
    1,
    base64(data),
    signal,
  );
}

// A missing relay message is the only normal retry. Consumed or invalid replies
// must never be treated as an invitation to register without verification.
/**
 * Получает ответ доверенного устройства и завершает подключение.
 *
 * @param offer — Запрос на подтверждение входа.
 * @param signal — Сигнал отмены операции.
 */
export async function receiveOffer(
  offer: Awaited<ReturnType<typeof makeOffer>>,
  signal: AbortSignal,
) {
  const { userId, rootKey, id, deviceId, qr, expires } = offer;
  checkTime(expires);
  signal.throwIfAborted();
  const record = await getSync("pair", id, signal).catch((error: unknown) => {
    if (error instanceof ApiError && error.status === 404) return null;
    throw error;
  });
  if (!record) return false;
  const frame = bytes(record.data);
  // X25519 encapsulated key, Ed25519 certificate, GCM tag.
  if (
    record.id !== id ||
    record.revision !== 1 ||
    frame.length < 32 + 64 + 16 ||
    frame.length > 8192
  )
    throw new Error("Ответ устройства недействителен.");
  const sender = await checkSender(
    userId,
    rootKey,
    record.deviceId,
    deviceId,
    signal,
  );
  await verifySync(userId, "pair", record, sender.publicKey);
  const context = await hpke.createRecipientContext({
    recipientKey: offer.privateKey,
    enc: frame.slice(0, 32).buffer,
    info,
  });
  const opened = new Uint8Array(
    await context.open(
      frame.slice(32).buffer,
      utf8(qr + "\n" + sender.deviceId).buffer,
    ),
  );
  const {
    certificate,
    transfer,
  }: { certificate: string; transfer?: Transfer } =
    opened.length === 64
      ? { certificate: base64(opened) }
      : JSON.parse(string(opened));
  await verify(rootKey, certText(offer), certificate);
  checkTime(expires);
  signal.throwIfAborted();
  await withVault(userId, async (vault) => {
    if (
      (await vault.get<{ deviceId: string }>("pending"))?.deviceId !== deviceId
    )
      throw new Error("Устройство изменилось.");
    await vault.save(
      {
        pendingLink: { deviceId, source: sender.deviceId, certificate },
        ...(transfer
          ? {
              transfer: {
                transfer,
                target: deviceId,
                source: sender.deviceId,
                id,
              },
            }
          : {}),
      },
      transfer ? [] : ["transfer"],
    );
  });
  await register(userId, rootKey, offer.label, "", certificate, signal);
  return true;
}
