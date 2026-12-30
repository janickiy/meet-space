import { zeroOutUint8Array } from "ts-mls";
import { ApiError, personalChatAPI, request } from "../api";
import type { ChatMessage, ChatPage, ChatAttachment } from "../types";
import {
  restoreFiles,
  checkEncryptedMetadata,
  type EncryptedFile,
} from "./attachments";
import {
  decrypt,
  encrypt,
  encodeState,
  localDevice,
  loadGroup,
  sendingGroup,
  type Group,
} from "./mls";
import { digest, string, utf8, withVault, type Vault } from "./vault";

type Content = {
  v: 1;
  conversation: string;
  sessionId: string;
  deviceId: string;
  senderId: string;
  clientRequestId: string;
  version: number;
  replyTo: string | null;
  text: string;
  files: EncryptedFile[];
};
type Draft = {
  text: string;
  clientRequestId: string;
  replyTo?: string;
  attachmentIds: string[];
};
type Archived = { body: Content; messageId?: string; sequence?: string };
type Envelope = {
  e2eeSessionId: string;
  e2eeDeviceId: string;
  ciphertext: string;
};

/**
 * Формирует префикс хранения сообщения по автору и чату.
 *
 * @param conversation — Идентификатор переписки.
 * @param sender — Идентификатор отправителя.
 * @param id — Идентификатор сообщения или запроса отправки.
 */
const prefix = (conversation: string, sender: string, id: string) =>
  `history/${conversation}/${sender}/${id}/`;
/**
 * Вычисляет имя архивной записи для конкретной версии сообщения.
 *
 * @param conversation — Идентификатор переписки.
 * @param sender — Идентификатор отправителя.
 * @param id — Идентификатор сообщения или запроса отправки.
 * @param ciphertext — Зашифрованные данные.
 */
export const archiveName = async (
  conversation: string,
  sender: string,
  id: string,
  ciphertext: string,
) => prefix(conversation, sender, id) + (await digest(ciphertext));

/**
 * Восстанавливает содержимое сообщения из локальной записи.
 *
 * @param conversation — Идентификатор переписки.
 * @param row — Сообщение, полученное от сервера.
 * @param record — Сохранённая запись.
 */
function restore(
  conversation: string,
  row: ChatMessage,
  record: Archived,
): ChatMessage {
  const b = record.body;
  if (
    b.v !== 1 ||
    b.conversation !== conversation ||
    (row.conversationId && row.conversationId !== conversation) ||
    b.sessionId !== row.e2eeSessionId ||
    b.deviceId !== row.e2eeDeviceId ||
    b.senderId !== row.senderId ||
    !b.clientRequestId ||
    b.clientRequestId !== row.clientRequestId ||
    b.version !== row.version ||
    (record.messageId && record.messageId !== row.id) ||
    b.replyTo !== (row.replyTo || null) ||
    typeof b.text !== "string" ||
    Array.from(b.text).length > 4000 ||
    (!b.text.trim() && !b.files.length) ||
    row.call ||
    row.forwardedFrom ||
    row.deletedAt
  )
    throw new Error("Содержимое сообщения не прошло проверку.");
  return {
    ...row,
    text: b.text,
    attachments: restoreFiles(conversation, row.attachments || [], b.files),
  };
}

/**
 * Возвращает представление недоступного зашифрованного сообщения.
 *
 * @param row — Сообщение, полученное от сервера.
 */
function locked(row: ChatMessage): ChatMessage {
  return {
    ...row,
    text: "Зашифрованное сообщение недоступно на этом устройстве",
    e2eeLocked: true,
    attachments: [],
    replyPreview: null,
    forwardedFrom: undefined,
    call: undefined,
  };
}

/**
 * Удаляет устаревшие версии локальной записи сообщения.
 *
 * @param vault — Локальное хранилище аккаунта.
 * @param conversation — Идентификатор переписки.
 * @param sender — Идентификатор отправителя.
 * @param requestId — Идентификатор запроса отправки сообщения.
 * @param keep — Имя версии сообщения, которую нужно сохранить.
 */
async function prune(
  vault: Vault,
  conversation: string,
  sender: string,
  requestId: string,
  keep?: string,
) {
  return (await vault.list(prefix(conversation, sender, requestId))).filter(
    (name) => name !== keep,
  );
}

/**
 * Расшифровывает сообщения и сопоставляет их с локальной историей.
 *
 * @param userId — Идентификатор пользователя.
 * @param conversation — Идентификатор переписки.
 * @param rows — Полученные сообщения, включая зашифрованные.
 */
export async function decryptRows(
  userId: string,
  conversation: string,
  rows: ChatMessage[],
): Promise<ChatMessage[]> {
  if (!rows.some((row) => row.ciphertext || row.e2eeSessionId || row.deletedAt))
    return rows;
  try {
    return await withVault(userId, async (vault) => {
      const groups = new Map<string, Promise<Group>>();
      const updates: Record<string, unknown> = {};
      const remove: string[] = [];
      const result: ChatMessage[] = [];
      for (const row of rows) {
        if (row.deletedAt && row.clientRequestId)
          remove.push(
            ...(await prune(
              vault,
              conversation,
              row.senderId,
              row.clientRequestId,
            )),
          );
        if (!row.ciphertext && !row.e2eeSessionId) {
          result.push(row);
          continue;
        }
        try {
          const {
            ciphertext,
            e2eeSessionId: id,
            e2eeDeviceId,
            clientRequestId,
          } = row;
          if (!ciphertext || !id || !e2eeDeviceId || !clientRequestId)
            throw new Error();
          const key = await archiveName(
            conversation,
            row.senderId,
            clientRequestId,
            ciphertext,
          );
          const cached = await vault.get<Archived>(key);
          if (cached) {
            result.push(restore(conversation, row, cached));
            if (!cached.messageId)
              updates[key] = {
                ...cached,
                messageId: row.id,
                sequence: row.sequence,
              };
            continue;
          }
          if (!groups.has(id))
            groups.set(
              id,
              localDevice(vault).then((local) =>
                loadGroup(vault, conversation, id, local),
              ),
            );
          const group = await groups.get(id)!;
          const opened = await decrypt(
            group,
            ciphertext,
            row.senderId + "/" + e2eeDeviceId,
          );
          const record: Archived = {
            body: JSON.parse(string(opened.message)),
            messageId: row.id,
            sequence: row.sequence,
          };
          const restored = restore(conversation, row, record);
          if (row.version > 1)
            remove.push(
              ...(await prune(
                vault,
                conversation,
                row.senderId,
                clientRequestId,
                key,
              )),
            );
          group.state = opened.newState;
          opened.consumed.forEach(zeroOutUint8Array);
          updates[key] = record;
          result.push(restored);
        } catch {
          result.push(locked(row));
        }
      }
      for (const pending of groups.values()) {
        const group = await pending.catch(() => null);
        if (group) updates[group.name] = encodeState(group.state);
      }
      await vault.save(updates, remove);
      const byId = new Map(result.map((item) => [item.id, item]));
      for (const row of result) {
        const parent = row.replyPreview && byId.get(row.replyPreview.id);
        if (parent?.ciphertext && row.replyPreview)
          row.replyPreview = {
            ...row.replyPreview,
            text: parent.text || "Вложение",
          };
      }
      return result;
    });
  } catch {
    return rows.map((row) =>
      row.ciphertext || row.e2eeSessionId ? locked(row) : row,
    );
  }
}

/**
 * Загружает и расшифровывает страницу переписки.
 *
 * @param userId — Идентификатор пользователя.
 * @param conversation — Идентификатор переписки.
 * @param before — Курсор для загрузки более ранних элементов.
 * @param signal — Сигнал отмены операции.
 */
export async function readHistoryPage(
  userId: string,
  conversation: string,
  before?: string,
  signal?: AbortSignal,
): Promise<ChatPage> {
  const page = await personalChatAPI.messages(conversation, before, signal);
  return {
    ...page,
    items: await decryptRows(userId, conversation, page.items),
  };
}

/**
 * Шифрует и отправляет сообщение или его новую редакцию.
 *
 * @param userId — Идентификатор пользователя.
 * @param conversation — Идентификатор переписки.
 * @param draft — Черновик отправляемого сообщения.
 * @param attachments — Список вложений сообщения.
 * @param editing — Сообщение, для которого сохраняется правка.
 */
export async function sendEncrypted(
  userId: string,
  conversation: string,
  draft: Draft,
  attachments: ChatAttachment[],
  editing?: ChatMessage,
) {
  try {
    return await withVault(userId, async (vault) => {
      const local = await localDevice(vault);
      const group = await sendingGroup(vault, userId, conversation, local);
      const files = attachments.map((file, i) => {
        if (
          !file.encryptedFile ||
          file.encryptedFile.id !== file.id ||
          file.id !== draft.attachmentIds[i]
        )
          throw new Error("Добавьте вложения заново с включённым шифрованием.");
        checkEncryptedMetadata(file.encryptedFile);
        return file.encryptedFile;
      });
      if (
        !draft.clientRequestId ||
        files.length !== draft.attachmentIds.length ||
        (editing &&
          (!editing.ciphertext ||
            editing.e2eeLocked ||
            editing.senderId !== userId))
      )
        throw new Error("Нельзя изменить это сообщение.");
      const body: Content = {
        v: 1,
        conversation,
        sessionId: group.id,
        deviceId: local.deviceId,
        senderId: userId,
        version: editing ? editing.version + 1 : 1,
        replyTo: draft.replyTo || null,
        clientRequestId: draft.clientRequestId,
        text: draft.text,
        files,
      };
      const serialized = JSON.stringify(body);
      const retryKey =
        "retry/" +
        conversation +
        "/" +
        draft.clientRequestId +
        "/" +
        body.version;
      const previous = await vault.get<{ serialized: string; frame: Envelope }>(
        retryKey,
      );
      let frame: Envelope;
      if (previous?.serialized === serialized) {
        frame = previous.frame;
      } else {
        frame = {
          ciphertext: await encrypt(group, utf8(serialized)),
          e2eeSessionId: group.id,
          e2eeDeviceId: local.deviceId,
        };
        const key = await archiveName(
          conversation,
          userId,
          draft.clientRequestId,
          frame.ciphertext,
        );
        // Reserve the generation durably before any bytes can leave this device.
        await vault.save({
          [group.name]: encodeState(group.state),
          [key]: { body },
          [retryKey]: { serialized, frame },
        });
      }
      const path =
        "/conversations/" + encodeURIComponent(conversation) + "/messages";
      const { item } = await request<{ item: ChatMessage }>(
        editing ? path + "/" + encodeURIComponent(editing.id) : path,
        {
          method: editing ? "PATCH" : "POST",
          body: {
            text: "",
            ...frame,
            ...(editing
              ? { expectedVersion: editing.version }
              : {
                  clientRequestId: draft.clientRequestId,
                  attachmentIds: draft.attachmentIds,
                  replyTo: draft.replyTo,
                }),
          },
        },
      );
      if (!item.ciphertext) throw new Error("Сервер не подтвердил шифрование.");
      // A previous attempt might already have succeeded on a different session.
      const key = await archiveName(
        conversation,
        userId,
        draft.clientRequestId,
        item.ciphertext,
      );
      const record = await vault.get<Archived>(key);
      if (!record) throw new Error("Обновите историю чата.");
      const restored = restore(conversation, item, record);
      await vault.save(
        { [key]: { ...record, messageId: item.id, sequence: item.sequence } },
        [
          retryKey,
          ...(await prune(
            vault,
            conversation,
            userId,
            draft.clientRequestId,
            key,
          )),
        ],
      );
      return { item: restored };
    });
  } catch (e) {
    if (e instanceof ApiError) throw e;
    throw new ApiError(
      409,
      e instanceof Error && /^[А-ЯЁ]/.test(e.message)
        ? e.message
        : "Не удалось зашифровать сообщение. Проверьте устройства чата.",
    );
  }
}
