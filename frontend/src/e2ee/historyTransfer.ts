import { api, ApiError, personalChatAPI } from "../api";
import { mergeHistory } from "./backup";
import { archiveName, decryptRows } from "./chat";
import {
  currentDevice,
  devices,
  verify,
  certText,
  type LocalDevice,
} from "./devices";
import { deleteSync, getSync, putSync, verifySync } from "./sync";
import { base64, bytes, seal, unseal, withVault } from "./vault";

export type Transfer = { ids: string[]; key: string; iv: string; size: number };
export type Incoming = {
  transfer: Transfer;
  target: string;
  source: string;
  id: string;
};
const partSize = 600 * 1024;
const maximum = 64 * 1024 * 1024;
/**
 * Привязывает передачу истории к аккаунту и паре устройств.
 *
 * @param userId — Идентификатор пользователя.
 * @param id — Идентификатор передачи истории.
 * @param source — Идентификатор устройства отправителя.
 * @param target — Получатель истории на новом устройстве.
 */
const aad = (userId: string, id: string, source: string, target: string) =>
  ["meetspace/history-transfer/v1", userId, id, source, target].join("\n");

// Revalidate locally cached rows against the user's live view. Skip inaccessible
// conversations, deleted messages and superseded ciphertext on edited messages.
/**
 * Отбирает доступные пользователю записи истории.
 *
 * @param userId — Идентификатор пользователя.
 * @param signal — Сигнал отмены операции.
 */
async function visibleRecords(userId: string, signal: AbortSignal) {
  const visible: Record<string, unknown> = {};
  const conversations = new Set<string>();
  const pages = new Set<string>();
  let before: string | undefined;
  do {
    const page = await api.personalConversations(before, signal);
    for (const chat of page.items)
      if (chat.e2eeEnabled) conversations.add(chat.id);
    before = page.nextCursor || undefined;
    if (before && pages.has(before)) throw new Error("Повтор списка чатов.");
    if (before) pages.add(before);
  } while (before);
  for (const id of conversations) {
    const cursors = new Set<string>();
    let cursor: string | undefined;
    do {
      signal.throwIfAborted();
      const page = await personalChatAPI
        .messages(id, cursor, signal)
        .catch((err) => {
          if (
            err instanceof ApiError &&
            (err.status === 403 || err.status === 404)
          )
            return null;
          throw err;
        });
      if (!page) break;
      // Include unopened but decryptable messages. Reading pages does not
      // advance read receipts. Never export the sending/receiving ratchets.
      await decryptRows(userId, id, page.items);
      await withVault(userId, async (vault) => {
        await Promise.all(
          page.items.map(async (row) => {
            if (
              !row.ciphertext ||
              !row.senderId ||
              !row.clientRequestId ||
              row.deletedAt
            )
              return;
            const name = await archiveName(
              id,
              row.senderId,
              row.clientRequestId,
              row.ciphertext,
            );
            const entry = await vault.get<{
              messageId: string;
              sequence: string;
            }>(name);
            if (entry?.messageId === row.id && entry.sequence === row.sequence)
              visible[name] = entry;
          }),
        );
      });
      cursor = page.nextCursor || undefined;
      if (cursor && cursors.has(cursor))
        throw new Error("Повтор страницы чата.");
      if (cursor) cursors.add(cursor);
    } while (cursor);
  }
  return visible;
}

/**
 * Готовит и передаёт историю подключаемому устройству.
 *
 * @param device — Данные устройства.
 * @param target — Получатель истории на новом устройстве.
 * @param id — Идентификатор передачи истории.
 * @param signal — Сигнал отмены операции.
 */
export async function sendHistory(
  device: LocalDevice,
  target: string,
  id: string,
  signal: AbortSignal,
): Promise<Transfer | undefined> {
  const { userId, deviceId, signKey } = device;
  const records = await visibleRecords(userId, signal);
  if (!Object.keys(records).length) return;
  const raw = crypto.getRandomValues(new Uint8Array(32));
  const key = await crypto.subtle.importKey("raw", raw, "AES-GCM", false, [
    "encrypt",
  ]);
  const { iv, ciphertext } = await seal(
    key,
    aad(userId, id, deviceId, target),
    records,
  );
  if (ciphertext.byteLength > maximum)
    throw new Error("История превышает 64 МиБ.");
  const ids: string[] = [];
  for (let offset = 0; offset < ciphertext.byteLength; offset += partSize) {
    const part = crypto.randomUUID();
    await putSync(
      userId,
      "transfer",
      part,
      deviceId,
      signKey,
      1,
      base64(new Uint8Array(ciphertext.slice(offset, offset + partSize))),
      signal,
    );
    ids.push(part);
  }
  return { ids, key: base64(raw), iv: base64(iv), size: ciphertext.byteLength };
}

/**
 * Принимает историю и объединяет её с сообщениями этого устройства.
 *
 * @param userId — Идентификатор пользователя.
 * @param signal — Сигнал отмены операции.
 */
export async function receiveHistory(userId: string, signal: AbortSignal) {
  return navigator.locks.request(
    "meetspace-transfer/" + userId,
    { signal },
    async () => {
      const incoming = await withVault(userId, (vault) =>
        vault.get<Incoming>("transfer"),
      );
      if (!incoming) return;
      const {
        source,
        target,
        id,
        transfer: { ids, size, key, iv },
      } = incoming;
      const device = await currentDevice(userId);
      if (!device || device.deviceId !== target) return;
      if (
        !Number.isSafeInteger(size) ||
        size <= 16 ||
        size > maximum ||
        !Array.isArray(ids) ||
        ids.length !== Math.ceil(size / partSize) ||
        new Set(ids).size !== ids.length
      )
        throw new Error("Некорректный архив.");
      const list = await devices(signal);
      const sender = list.devices.find(
        (d) => d.userId === userId && d.deviceId === source && !d.revokedAt,
      );
      if (
        list.rootKey !== device.rootKey ||
        !sender ||
        !list.devices.some(
          (d) =>
            d.deviceId === target &&
            d.publicKey === device.publicKey &&
            !d.revokedAt,
        )
      )
        throw new Error("Устройство отключено.");
      await verify(device.rootKey, certText(sender), sender.certificate);
      const data = new Uint8Array(size);
      for (const [index, part] of ids.entries()) {
        const record = await getSync("transfer", part, signal);
        if (record.deviceId !== source || record.revision !== 1)
          throw new Error("Устройство изменилось.");
        await verifySync(userId, "transfer", record, sender.publicKey);
        const content = bytes(record.data);
        if (content.length !== Math.min(partSize, size - index * partSize))
          throw new Error("Размер архива изменился.");
        data.set(content, index * partSize);
      }
      const secret = await crypto.subtle.importKey(
        "raw",
        bytes(key),
        "AES-GCM",
        false,
        ["decrypt"],
      );
      const records = await unseal<Record<string, unknown>>(
        secret,
        aad(userId, id, source, target),
        { iv: bytes(iv), ciphertext: data.buffer },
      );
      const added = await mergeHistory(userId, records, signal);
      await withVault(userId, async (vault) => {
        if ((await vault.get<Incoming>("transfer"))?.id === id)
          await vault.save({}, ["transfer"]);
      });
      for (const part of ids) {
        if (signal.aborted) break;
        // Server TTL is the fallback when the network drops during cleanup.
        await deleteSync(
          userId,
          "transfer",
          { id: part, deviceId: source, revision: 1, updatedAt: "" },
          target,
          device.signKey,
          signal,
        ).catch(() => {});
      }
      return added;
    },
  );
}
