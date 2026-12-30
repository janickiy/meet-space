import {
  defaultCredentialTypes,
  generateKeyPackageWithKey,
  getCiphersuiteImpl,
  defaultKeyPackageEqualityConfig,
  defaultLifetimeConfig,
  defaultPaddingConfig,
  getOwnLeafNode,
  getGroupMembers,
  decode,
  mlsMessageDecoder,
  wireformats,
  type Credential,
  type MlsContext,
  type ClientState,
} from "ts-mls";
import { string, bytes, base64, utf8 } from "./vault";
import type { LocalDevice, Device } from "./devices";
/** Возвращает набор алгоритмов, используемый группами MLS. */
export const suite = () =>
  getCiphersuiteImpl("MLS_128_DHKEMX25519_AES128GCM_SHA256_Ed25519");
/**
 * Кодирует идентификаторы владельца и устройства для MLS.
 *
 * @param d — Данные устройства и его ключей.
 */
export function deviceIdentity(d: Pick<Device, "userId" | "deviceId">) {
  return d.userId + "/" + d.deviceId;
}

/**
 * Формирует удостоверение участника из данных устройства.
 *
 * @param device — Данные устройства.
 */
export function credential(device: LocalDevice) {
  return {
    credentialType: defaultCredentialTypes.basic,
    identity: utf8(deviceIdentity(device)),
  };
}

/**
 * Создаёт пакет ключей MLS устройства.
 *
 * @param device — Данные устройства.
 */
export async function generatePackage(device: LocalDevice) {
  const now = BigInt(Math.floor(Date.now() / 1000));
  return generateKeyPackageWithKey({
    credential: credential(device),
    cipherSuite: await suite(),
    lifetime: { notBefore: now - 86400n, notAfter: now + 90n * 86400n },
    signatureKeyPair: {
      publicKey: bytes(device.publicKey),
      signKey: bytes(device.signKey),
    },
  });
}

/**
 * Извлекает данные участника из удостоверения.
 *
 * @param credential — Удостоверение устройства MLS.
 */
export function identity(credential: Credential) {
  if (
    credential.credentialType !== defaultCredentialTypes.basic ||
    !("identity" in credential)
  )
    throw new Error("Неизвестный тип ключа устройства.");
  return string(credential.identity);
}

/**
 * Готовит контекст библиотеки MLS для операций с ключами.
 *
 * @param keys — Ключи устройства для контекста MLS.
 */
export async function makeContext(
  keys: Map<string, string>,
): Promise<MlsContext> {
  return {
    cipherSuite: await suite(),
    authService: {
      batchSize: 100,
      /**
       * Проверяет наборы удостоверений устройств.
       *
       * @param batches — Наборы пакетов ключей участников.
       */
      async validateCredentialBatch(batches) {
        for (const entry of batches.flat()) {
          if (
            keys.get(identity(entry.credential)) !==
            base64(entry.signaturePublicKey)
          )
            return { kind: "error", error: "Этому устройству нет доверия." };
        }
        return { kind: "ok" };
      },
    },
    clientConfig: {
      // Each sender is limited to 512 accepted messages/edits per session.
      // Unused generations allow paginated, out-of-order reads and delivery gaps.
      keyRetentionConfig: {
        retainKeysForGenerations: 1024,
        maximumForwardRatchetSteps: 1024,
        retainKeysForEpochs: 0,
      },
      keyPackageEqualityConfig: defaultKeyPackageEqualityConfig,
      lifetimeConfig: defaultLifetimeConfig,
      paddingConfig: defaultPaddingConfig,
    },
  };
}
/**
 * Связывает идентификатор группы MLS с чатом и сеансом.
 *
 * @param conversation — Идентификатор переписки.
 * @param id — Идентификатор сеанса MLS.
 */
export function groupId(conversation: string, id: string) {
  return "meetspace/v1/" + conversation + "/" + id;
}
/**
 * Декодирует пакет ключей MLS.
 *
 * @param data — Байты пакета ключей.
 */
export function decodePackage(data: string) {
  const frame = decode(mlsMessageDecoder, bytes(data));
  if (frame?.wireformat !== wireformats.mls_key_package)
    throw new Error("Не удалось прочитать пакет ключей.");
  return frame.keyPackage;
}

/**
 * Проверяет соответствие состояния группы ожидаемому составу.
 *
 * @param conversation — Идентификатор переписки.
 * @param id — Идентификатор сеанса MLS.
 * @param state — Состояние подключения к комнате.
 * @param local — Данные локального устройства.
 * @param expected — Ожидаемые данные для сверки.
 */
export function checkState(
  conversation: string,
  id: string,
  state: ClientState,
  local: LocalDevice,
  expected?: Map<string, string>,
) {
  if (
    string(state.groupContext.groupId) !== groupId(conversation, id) ||
    state.groupContext.epoch !== 1n ||
    identity(getOwnLeafNode(state).credential) !== deviceIdentity(local)
  )
    throw new Error("Чат или устройство не совпадает.");
  const members = getGroupMembers(state);
  const keys = new Map(
    members.map((leaf) => [
      identity(leaf.credential),
      base64(leaf.signaturePublicKey),
    ]),
  );
  if (
    keys.size !== members.length ||
    keys.get(deviceIdentity(local)) !== local.publicKey ||
    (expected &&
      (expected.size !== keys.size ||
        [...keys].some(([key, value]) => expected.get(key) !== value)))
  )
    throw new Error("Состав устройств изменился. Обновите чат.");
  return keys;
}
