import {
  Aes256Gcm,
  CipherSuite,
  DhkemX25519HkdfSha256,
  HkdfSha256,
} from "@hpke/core";
import { base64, bytes, utf8, withVault } from "./vault";
import type { LocalDevice } from "./devices";

const hpke = new CipherSuite({
  kem: new DhkemX25519HkdfSha256(),
  kdf: new HkdfSha256(),
  aead: new Aes256Gcm(),
});
const info = utf8("meetspace/recording-key/v1").buffer;
type RecordingKeys = { secret: string; publicKey: string };
type Target = { userId: string; deviceId: string; recordingKey: string };
export type WrappedKey = { userId: string; deviceId: string; data: string };

// The meeting's ephemeral MLS state is destroyed on leave. Use a separate
// device-bound encryption key for playback after the meeting.
/**
 * Загружает открытый ключ устройства для получения записей.
 *
 * @param userId — Идентификатор пользователя.
 * @param deviceId — Идентификатор устройства.
 */
export async function recordingPublicKey(userId: string, deviceId: string) {
  return withVault(userId, async (vault) => {
    if ((await vault.get<LocalDevice>("device"))?.deviceId !== deviceId)
      throw new Error("Устройство отключено.");
    const path = "recording/" + deviceId;
    const saved = await vault.get<RecordingKeys>(path);
    if (saved) return saved.publicKey;
    const pair = await hpke.kem.generateKeyPair();
    const publicKey = base64(
      new Uint8Array(await hpke.kem.serializePublicKey(pair.publicKey)),
    );
    const secret = base64(
      new Uint8Array(await hpke.kem.serializePrivateKey(pair.privateKey)),
    );
    await vault.save({ [path]: { publicKey, secret } });
    return publicKey;
  });
}

/**
 * Связывает передачу ключа с записью и получателем.
 *
 * @param id — Идентификатор защищённой записи.
 * @param target — Идентификаторы пользователя и устройства получателя.
 */
function binding(id: string, target: Pick<Target, "userId" | "deviceId">) {
  return utf8(JSON.stringify([id, target.userId, target.deviceId])).buffer;
}
/**
 * Защищает ключ записи для конкретного устройства.
 *
 * @param id — Идентификатор защищённой записи.
 * @param key — Ключ защищённой записи.
 * @param target — Устройство-получатель и его ключевые данные.
 */
export async function wrapRecordingKey(
  id: string,
  key: Uint8Array<ArrayBuffer>,
  target: Target,
): Promise<WrappedKey> {
  const recipientPublicKey = await hpke.kem.deserializePublicKey(
    bytes(target.recordingKey).buffer,
  );
  const context = await hpke.createSenderContext({ recipientPublicKey, info });
  const encrypted = await context.seal(key.buffer, binding(id, target));
  const result = new Uint8Array(context.enc.byteLength + encrypted.byteLength);
  result.set(new Uint8Array(context.enc));
  result.set(new Uint8Array(encrypted), context.enc.byteLength);
  return {
    userId: target.userId,
    deviceId: target.deviceId,
    data: base64(result),
  };
}
/**
 * Открывает ключ записи на устройстве получателя.
 *
 * @param id — Идентификатор защищённой записи.
 * @param target — Устройство-получатель и его ключевые данные.
 */
export async function unwrapRecordingKey(id: string, target: WrappedKey) {
  const keys = await withVault(target.userId, async (vault) => {
    if ((await vault.get<LocalDevice>("device"))?.deviceId === target.deviceId)
      return vault.get<RecordingKeys>("recording/" + target.deviceId);
  });
  const frame = bytes(target.data);
  if (!keys || frame.length !== 80)
    throw new Error("На этом устройстве нет ключа записи.");
  const recipientKey = await hpke.kem.deserializePrivateKey(
    bytes(keys.secret).buffer,
  );
  const context = await hpke.createRecipientContext({
    recipientKey,
    enc: frame.slice(0, 32).buffer,
    info,
  });
  const raw = await context.open(frame.slice(32).buffer, binding(id, target));
  return crypto.subtle.importKey("raw", raw, "AES-GCM", false, ["decrypt"]);
}
