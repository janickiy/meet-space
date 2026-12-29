import {
  clientStateDecoder,
  clientStateEncoder,
  contentTypes,
  createApplicationMessage,
  decode,
  encode,
  getLeafNodeAt,
  joinGroup,
  mlsMessageDecoder,
  mlsMessageEncoder,
  privateKeyPackageDecoder,
  processMessage,
  wireformats,
  zeroOutUint8Array,
  type ClientState,
  type MlsContext,
} from "ts-mls";
import {
  makeContext,
  identity,
  checkState,
  deviceIdentity,
  decodePackage,
} from "./protocol";
import { prepare } from "./background";
import { api, ApiError, request } from "../api";
import {
  checkMembers,
  directory,
  sign,
  verify,
  type Directory,
  type LocalDevice,
  type Member,
} from "./devices";
import { base64, bytes, withVault, type Vault } from "./vault";

type Recipient = { deviceId: string; packageId: string };
type Session = {
  sessionId: string;
  deviceId: string;
  welcome: string;
  signature: string;
  recipients: Recipient[];
  members: Member[];
};
export type Group = {
  state: ClientState;
  context: MlsContext;
  id: string;
  name: string;
};

function sessionPath(conversation: string, id: string) {
  return "session/" + conversation + "/" + id;
}
function signatureText(
  conversation: string,
  s: Pick<Session, "sessionId" | "deviceId" | "welcome">,
) {
  return `meetspace/session/v1\n${conversation}\n${s.sessionId}\n${s.deviceId}\n${s.welcome}`;
}
export const encodeState = (state: ClientState) =>
  base64(encode(clientStateEncoder, state));
export async function localDevice(vault: Vault) {
  const device = await vault.get<LocalDevice>("device");
  if (!device)
    throw new Error("Подключите этот браузер в настройках шифрования.");
  return device;
}

async function newGroup(
  vault: Vault,
  conversation: string,
  local: LocalDevice,
  members: Member[],
  keys: Map<string, string>,
) {
  const id = crypto.randomUUID();
  const { body, encoded } = await prepare({
    kind: "group",
    local,
    conversation,
    id,
    keys,
    members,
  });
  const state = decode(clientStateDecoder, bytes(encoded));
  if (!state) throw new Error("Не удалось создать ключи.");
  checkState(conversation, id, state, local, keys);
  const signature = await sign(
    local.signKey,
    signatureText(conversation, body),
  );
  const name = sessionPath(conversation, id);
  // Save before publishing: the creator cannot join again from its own Welcome.
  await vault.save({ [name]: encoded });
  await request(`/conversations/${conversation}/e2ee/sessions`, {
    method: "POST",
    body: { ...body, signature },
  });
  return { context: await makeContext(keys), state, id, name };
}

// A new device cannot join past sessions. Cache misses briefly so polling the
// same history does not keep requesting every inaccessible Welcome. An imported
// archive is checked independently, before the session lookup.
const unavailable = new Map<string, number>();

export async function loadGroup(
  vault: Vault,
  conversation: string,
  id: string,
  local: LocalDevice,
  expected?: Map<string, string>,
): Promise<Group> {
  const name = sessionPath(conversation, id);
  const stored = await vault.get<string>(name);
  if (stored) {
    const state = decode(clientStateDecoder, bytes(stored));
    if (!state) throw new Error("Не удалось загрузить ключи чата.");
    const keys = checkState(conversation, id, state, local, expected);
    return { id, name, state, context: await makeContext(keys) };
  }
  const refKey = local.deviceId + "/" + name;
  if ((unavailable.get(refKey) || 0) > Date.now())
    throw new Error("Для этого устройства нет ключей переписки.");
  let session: Session;
  try {
    session = await request<Session>(
      `/conversations/${encodeURIComponent(conversation)}/e2ee/sessions/${encodeURIComponent(id)}?deviceId=${local.deviceId}`,
    );
  } catch (error) {
    if (error instanceof ApiError && error.status === 404) {
      if (unavailable.size >= 512) unavailable.clear();
      unavailable.set(refKey, Date.now() + 300_000);
    }
    throw error;
  }
  const creator = session.members
    .flatMap((m) => m.devices)
    .find((d) => d.deviceId === session.deviceId);
  const ref = session.recipients.find((r) => r.deviceId === local.deviceId);
  if (session.sessionId !== id || !ref || !creator)
    throw new Error("Для этого устройства нет ключей переписки.");
  await verify(
    creator.publicKey,
    signatureText(conversation, session),
    session.signature,
  );
  const keys = await checkMembers(vault, session.members, local);
  const context = await makeContext(keys);
  const kpName = "kp/" + ref.packageId;
  const kp = await vault.get<{ data: string; secret: string }>(kpName);
  if (!kp) throw new Error("Не найден одноразовый ключ устройства.");
  const privateKeys = decode(privateKeyPackageDecoder, bytes(kp.secret));
  const msg = decode(mlsMessageDecoder, bytes(session.welcome));
  if (!privateKeys || msg?.wireformat !== wireformats.mls_welcome)
    throw new Error("Ошибка приглашения MLS.");
  const state = await joinGroup({
    context,
    welcome: msg.welcome,
    keyPackage: decodePackage(kp.data),
    privateKeys,
  });
  checkState(conversation, id, state, local, keys);
  if (identity(getLeafNodeAt(state, 0).credential) !== deviceIdentity(creator))
    throw new Error("Подпись создателя не совпадает.");
  if (expected) checkState(conversation, id, state, local, expected);
  await vault.save({ [name]: encodeState(state) }, [kpName]);
  return { id, name, state, context };
}

async function confirmRoster(
  conversation: string,
  user: string,
  roster: Directory,
) {
  const { item } = await api.personalConversation(conversation);
  const members =
    item.type === "direct"
      ? [user, item.peer.id]
      : (await api.groupMembers(conversation)).items.map((m) => m.id);
  const expected = new Set(members);
  if (
    expected.size !== roster.members.length ||
    roster.members.some((m) => !expected.delete(m.userId)) ||
    expected.size
  )
    throw new Error("Состав чата изменился. Проверьте участников.");
}

export async function sendingGroup(
  vault: Vault,
  userId: string,
  conversation: string,
  local: LocalDevice,
  activate = false,
  verified?: Map<string, string>,
) {
  const roster = await directory(conversation);
  if (!roster.enabled && !activate)
    throw new Error("Сервер не подтвердил шифрование чата.");
  if (
    verified &&
    (verified.size !== roster.members.length ||
      roster.members.some((m) => verified.get(m.userId) !== m.rootKey))
  )
    throw new Error(
      "Состав или отпечатки участников изменились. Обновите список и проверьте его снова.",
    );
  if (!roster.sessionId) await confirmRoster(conversation, userId, roster);
  const keys = await checkMembers(vault, roster.members, local);
  if (roster.sessionId)
    return loadGroup(vault, conversation, roster.sessionId, local, keys);
  return newGroup(vault, conversation, local, roster.members, keys);
}

export async function activateChat(
  userId: string,
  conversation: string,
  verified?: Map<string, string>,
) {
  return withVault(userId, async (vault) => {
    await sendingGroup(
      vault,
      userId,
      conversation,
      await localDevice(vault),
      true,
      verified,
    );
  });
}

export async function encrypt(group: Group, content: Uint8Array) {
  const result = await createApplicationMessage({
    context: group.context,
    state: group.state,
    message: content,
  });
  result.consumed.forEach(zeroOutUint8Array);
  group.state = result.newState;
  return base64(encode(mlsMessageEncoder, result.message));
}

export async function decrypt(
  group: Group,
  ciphertext: string,
  sender: string,
) {
  const message = decode(mlsMessageDecoder, bytes(ciphertext));
  if (
    message?.wireformat !== wireformats.mls_private_message ||
    message.privateMessage.contentType !== contentTypes.application
  )
    throw new Error("Недопустимый формат сообщения.");
  const result = await processMessage({
    context: group.context,
    state: group.state,
    message,
  });
  if (
    result.kind !== "applicationMessage" ||
    identity(getLeafNodeAt(group.state, result.senderLeafIndex).credential) !==
      sender
  )
    throw new Error("Не удалось проверить отправителя.");
  return result;
}
