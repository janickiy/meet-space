import { request } from "../api";
import { sign, verify } from "./devices";

export type SyncKind = "pair" | "recovery" | "backup" | "chunk" | "transfer";
export type SyncInfo = {
  id: string;
  deviceId: string;
  revision: number;
  updatedAt: string;
};
export type SyncRecord = SyncInfo & { data: string; signature: string };

/**
 * Строит адрес коллекции или конкретной записи синхронизации.
 *
 * @param kind — Вид синхронизируемого объекта.
 * @param id — Идентификатор объекта синхронизации.
 */
function path(kind: SyncKind, id: string) {
  if (!/^[\da-f]{8}-(?:[\da-f]{4}-){3}[\da-f]{12}$/.test(id))
    throw new Error("Некорректный идентификатор.");
  return `/e2ee/sync/${kind}/${id}`;
}
/**
 * Формирует подписываемое представление версии записи.
 *
 * @param userId — Идентификатор пользователя.
 * @param kind — Вид синхронизируемого объекта.
 * @param id — Идентификатор объекта синхронизации.
 * @param deviceId — Идентификатор устройства.
 * @param revision — Версия сохранённых данных.
 * @param data — Содержимое синхронизируемой записи.
 */
function transcript(
  userId: string,
  kind: SyncKind,
  id: string,
  deviceId: string,
  revision: number,
  data: string,
) {
  path(kind, id);
  path(kind, deviceId);
  if (
    !Number.isSafeInteger(revision) ||
    revision < 1 ||
    typeof data !== "string" ||
    /[\r\n]/.test(data)
  )
    throw new Error("Повреждены данные синхронизации.");
  return ["meetspace/sync/v1", userId, kind, id, deviceId, revision, data].join(
    "\n",
  );
}
/**
 * Получает список доступных версий объектов.
 *
 * @param kind — Вид синхронизируемого объекта.
 * @param signal — Сигнал отмены операции.
 */
export async function listSync(
  kind: Exclude<SyncKind, "pair" | "transfer">,
  signal?: AbortSignal,
) {
  const { items } = await request<{ items: SyncInfo[] }>(`/e2ee/sync/${kind}`, {
    signal,
  });
  return items ?? [];
}
/**
 * Загружает запись синхронизации по идентификатору.
 *
 * @param kind — Вид синхронизируемого объекта.
 * @param id — Идентификатор объекта синхронизации.
 * @param signal — Сигнал отмены операции.
 */
export async function getSync(
  kind: SyncKind,
  id: string,
  signal?: AbortSignal,
): Promise<SyncRecord> {
  const item = await request<SyncRecord>(path(kind, id), { signal });
  if (item.id !== id) throw new Error("Подмена данных синхронизации.");
  return item;
}
/**
 * Проверяет подпись и принадлежность полученной записи.
 *
 * @param userId — Идентификатор пользователя.
 * @param kind — Вид синхронизируемого объекта.
 * @param record — Сохранённая запись.
 * @param publicKey — Открытый ключ для проверки.
 */
export async function verifySync(
  userId: string,
  kind: SyncKind,
  record: SyncRecord,
  publicKey: string,
) {
  await verify(
    publicKey,
    transcript(
      userId,
      kind,
      record.id,
      record.deviceId,
      record.revision,
      record.data,
    ),
    record.signature,
  );
}
/**
 * Подписывает и публикует версию объекта синхронизации.
 *
 * @param userId — Идентификатор пользователя.
 * @param kind — Вид синхронизируемого объекта.
 * @param id — Идентификатор объекта синхронизации.
 * @param deviceId — Идентификатор устройства.
 * @param signKey — Ключ подписи запроса.
 * @param revision — Версия сохранённых данных.
 * @param data — Содержимое синхронизируемой записи.
 * @param signal — Сигнал отмены операции.
 */
export async function putSync(
  userId: string,
  kind: SyncKind,
  id: string,
  deviceId: string,
  signKey: string,
  revision: number,
  data: string,
  signal?: AbortSignal,
): Promise<void> {
  const signature = await sign(
    signKey,
    transcript(userId, kind, id, deviceId, revision, data),
  );
  await request(path(kind, id), {
    method: "PUT",
    body: { deviceId, signature, revision, data },
    signal,
  });
}
/**
 * Подтверждает удаление выбранной версии записи подписью.
 *
 * @param userId — Идентификатор пользователя.
 * @param kind — Вид синхронизируемого объекта.
 * @param info — Сведения о выбранной записи.
 * @param deviceId — Идентификатор устройства.
 * @param signKey — Ключ подписи запроса.
 * @param signal — Сигнал отмены операции.
 */
export async function deleteSync(
  userId: string,
  kind: SyncKind,
  info: SyncInfo,
  deviceId: string,
  signKey: string,
  signal?: AbortSignal,
) {
  const { id, revision } = info;
  const signature = await sign(
    signKey,
    transcript(userId, kind, id, deviceId, revision, ""),
  );
  await request(path(kind, id), {
    method: "DELETE",
    body: { deviceId, signature, revision },
    signal,
  });
}
