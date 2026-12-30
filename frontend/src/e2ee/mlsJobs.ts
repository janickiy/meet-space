import {
  encode,
  mlsMessageEncoder,
  protocolVersions,
  wireformats,
  privateKeyPackageEncoder,
  createGroup,
  createCommit,
  processKeyPackage,
  zeroOutUint8Array,
  clientStateEncoder,
} from "ts-mls";
import { base64, utf8 } from "./vault";
import {
  identity,
  makeContext,
  deviceIdentity,
  generatePackage,
  groupId,
  decodePackage,
  checkState,
} from "./protocol";
import type { LocalDevice, Member, Prekey } from "./devices";
import type { Job } from "./background";
/**
 * Подготавливает пакеты ключей устройства в рабочем потоке.
 *
 * @param device — Данные устройства.
 */
async function makeBatch(device: LocalDevice) {
  const packages: Prekey[] = [];
  const secrets: Record<string, unknown> = {};
  for (let i = 0; i < 24; i++) {
    const pair = await generatePackage(device);
    const id = crypto.randomUUID();
    const data = base64(
      encode(mlsMessageEncoder, {
        keyPackage: pair.publicPackage,
        wireformat: wireformats.mls_key_package,
        version: protocolVersions.mls10,
      }),
    );
    packages.push({ id, data });
    secrets["kp/" + id] = {
      data,
      secret: base64(encode(privateKeyPackageEncoder, pair.privatePackage)),
    };
  }

  return { packages, secrets };
}

/**
 * Формирует состояние новой группы для заданных участников.
 *
 * @param local — Данные локального устройства.
 * @param conversation — Идентификатор переписки.
 * @param id — Идентификатор сеанса MLS.
 * @param keys — Пакеты ключей участников группы.
 * @param members — Проверенный состав участников.
 */
async function newGroup({
  local,
  conversation,
  id,
  keys,
  members,
}: {
  local: LocalDevice;
  conversation: string;
  id: string;
  keys: Map<string, string>;
  members: Member[];
}) {
  const context = await makeContext(keys);
  const own = await generatePackage(local);
  const state = await createGroup({
    context,
    groupId: utf8(groupId(conversation, id)),
    keyPackage: own.publicPackage,
    privateKeyPackage: own.privatePackage,
  });
  const recipients: { deviceId: string; packageId: string }[] = [];
  const proposals = [];
  for (const d of members.flatMap((m) => m.devices)) {
    if (d.deviceId === local.deviceId) continue;
    if (!d.package)
      throw new Error(
        "На одном из устройств закончились ключи. Откройте на нём MeetSpace и повторите.",
      );
    const kp = decodePackage(d.package.data);
    if (
      identity(kp.leafNode.credential) !== deviceIdentity(d) ||
      base64(kp.leafNode.signaturePublicKey) !== d.publicKey
    )
      throw new Error("Пакет ключей подменён.");
    proposals.push(await processKeyPackage({ context, state, keyPackage: kp }));
    recipients.push({ deviceId: d.deviceId, packageId: d.package.id });
  }
  if (!recipients.length && (keys.size !== 1 || members.length !== 1))
    throw new Error("Не удалось подтвердить состав группы.");
  const result = await createCommit({
    context,
    state,
    extraProposals: proposals,
    ratchetTreeExtension: true,
  });
  // A group with just its owner's browser has no joiners. Keep the signed
  // encrypted MLS Commit in the session envelope until membership changes.
  const envelope = recipients.length ? result.welcome : result.commit;
  if (
    !envelope ||
    (!recipients.length &&
      envelope.wireformat !== wireformats.mls_private_message)
  )
    throw new Error("Не удалось создать приглашения MLS.");
  result.consumed.forEach(zeroOutUint8Array);
  checkState(conversation, id, result.newState, local, keys);
  const body = {
    sessionId: id,
    deviceId: local.deviceId,
    welcome: base64(encode(mlsMessageEncoder, envelope)),
    recipients,
  };

  return { body, encoded: base64(encode(clientStateEncoder, result.newState)) };
}

// A dedicated Web Worker in the browser or the app's local JS context.
/**
 * Выбирает обработчик фоновой задачи MLS.
 *
 * @param data — Задание рабочего потока и его параметры.
 */
export async function executeJob(data: Job) {
  return data.kind === "packages" ? makeBatch(data.local) : newGroup(data);
}
