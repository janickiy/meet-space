import { ApiError } from "../api";
import { historySnapshot, importHistory } from "./backup";
import { authority, type Authority } from "./devices";
import {
  deleteSync,
  getSync,
  listSync,
  putSync,
  verifySync,
  type SyncInfo,
  type SyncRecord,
} from "./sync";
import {
  base64,
  bytes,
  hasLocalDevice,
  string,
  utf8,
  withVault,
} from "./vault";

// Leave space for the previous snapshot until the new manifest is committed.
const maxSize = 19 * 1024 * 1024;
const chunkSize = 600 * 1024;
const damaged = "Не удалось проверить целостность резервной копии.";
const trustedOnly = "Подтвердите доступ к резервным копиям на этом устройстве.";

type Manifest = {
  v: 1;
  size: number;
  digest: string;
  chunks: { id: string; size: number }[];
};
type Status = { enabled: boolean; lastBackup?: string; error?: string };
type Settings = Status & {
  deviceId?: string;
  version?: string;
  // A crash or lost response may leave either generation live. Reconcile
  // with the signed manifest before reclaiming anything from this journal.
  pending?: {
    id: string;
    revision: number;
    version: string;
    previous: string[];
    next: string[];
  };
  retired?: string[];
};

/**
 * Последовательно выполняет операции копирования для одного аккаунта.
 *
 * @param userId — Идентификатор пользователя.
 * @param signal — Сигнал отмены операции.
 * @param fn — Операция в пределах выбранного хранилища.
 */
function exclusive<T>(
  userId: string,
  signal: AbortSignal | undefined,
  fn: () => Promise<T>,
) {
  return navigator.locks.request(
    "meetspace-backup-v1/" + userId,
    { signal },
    fn,
  );
}

/**
 * Проверяет полномочия устройства на управление копиями.
 *
 * @param userId — Идентификатор пользователя.
 */
async function trusted(userId: string) {
  const keys = await authority(userId);
  if (!keys) throw new Error(trustedOnly);
  return keys;
}

/**
 * Читает настройки копирования из локального хранилища.
 *
 * @param userId — Идентификатор пользователя.
 */
async function settings(userId: string): Promise<Settings> {
  return withVault(
    userId,
    async (vault) =>
      (await vault.get<Settings>("autoBackup")) ?? { enabled: false },
  );
}

/**
 * Сохраняет параметры копирования для текущего устройства.
 *
 * @param userId — Идентификатор пользователя.
 * @param keys — Полномочия текущего доверенного устройства.
 * @param prefs — Локальные настройки резервного копирования.
 */
async function save(userId: string, keys: Authority, prefs: Settings) {
  return withVault(userId, async (vault) => {
    // Revocation and re-enrollment also remove consent. A delayed response
    // must not restore it after the active device changed.
    if (
      (prefs.deviceId && prefs.deviceId !== keys.deviceId) ||
      (await vault.get<Authority>("authority"))?.deviceId !== keys.deviceId
    )
      throw new Error(trustedOnly);
    await vault.save({ autoBackup: { ...prefs, deviceId: keys.deviceId } });
  });
}

/**
 * Возвращает состояние и время последнего копирования.
 *
 * @param userId — Идентификатор пользователя.
 */
export async function backupStatus(userId: string): Promise<Status> {
  if (!(await hasLocalDevice(userId))) return { enabled: false };
  const { enabled, lastBackup, error } = await settings(userId);
  return { enabled, lastBackup, error };
}

/**
 * Вычисляет контрольную сумму архива.
 *
 * @param file — Зашифрованный архив истории.
 */
async function checksum(file: Blob) {
  return base64(
    new Uint8Array(
      await crypto.subtle.digest("SHA-256", await file.arrayBuffer()),
    ),
  );
}

/**
 * Запрашивает нужную версию копии и проверяет её актуальность.
 *
 * @param userId — Идентификатор пользователя.
 * @param keys — Полномочия текущего доверенного устройства.
 * @param info — Идентификатор и версия копии истории.
 * @param signal — Сигнал отмены операции.
 */
async function selectedCopy(
  userId: string,
  keys: Authority,
  info: SyncInfo,
  signal?: AbortSignal,
): Promise<Manifest> {
  const record = await getSync("backup", info.id, signal);
  if (record.deviceId !== info.deviceId || record.revision !== info.revision)
    throw new Error("Копия изменилась. Обновите список резервных копий.");
  return readManifest(userId, keys, record);
}

/**
 * Проверяет подпись и открывает описание частей архива.
 *
 * @param userId — Идентификатор пользователя.
 * @param keys — Полномочия текущего доверенного устройства.
 * @param record — Сохранённая запись.
 */
async function readManifest(
  userId: string,
  keys: Authority,
  record: SyncRecord,
): Promise<Manifest> {
  await verifySync(userId, "backup", record, keys.rootKey);
  const manifest: Manifest = JSON.parse(string(bytes(record.data)));
  const { v, size, digest, chunks } = manifest;
  if (
    v !== 1 ||
    !Number.isSafeInteger(size) ||
    size <= 0 ||
    size >= maxSize ||
    !/^[a-zA-Z0-9+/]{43}=$/.test(digest) ||
    !Array.isArray(chunks) ||
    chunks.length !== Math.ceil(size / chunkSize) ||
    chunks.some(
      (chunk, i) =>
        !chunk ||
        !/^[a-f0-9-]{36}$/.test(chunk.id) ||
        chunk.size !== Math.min(chunkSize, size - i * chunkSize),
    ) ||
    new Set(chunks.map((c) => c.id)).size !== chunks.length
  )
    throw new Error(damaged);
  return manifest;
}

/**
 * Находит текущую серверную копию устройства.
 *
 * @param keys — Полномочия текущего доверенного устройства.
 * @param prefs — Локальные настройки резервного копирования.
 * @param signal — Сигнал отмены операции.
 */
async function currentCopy(
  keys: Authority,
  prefs: Settings,
  signal?: AbortSignal,
): Promise<SyncRecord | undefined> {
  let id = prefs.pending?.id;
  if (!id) {
    const copies = (await listSync("backup", signal)).filter(
      (item) => item.deviceId === keys.deviceId,
    );
    if (copies.length > 1) throw new Error(damaged);
    id = copies[0]?.id;
  }
  if (!id) return;
  // During recovery, look up the exact journaled ID. A stale list must
  // never turn a published snapshot into orphan chunks.
  try {
    const record = await getSync("backup", id, signal);
    if (record.deviceId !== keys.deviceId) throw new Error(damaged);
    return record;
  } catch (error) {
    if (error instanceof ApiError && error.status === 404 && prefs.pending)
      return;
    throw error;
  }
}

// Only retire IDs from our private upload journal or an authenticated
// manifest that has been replaced/deleted. Never infer ownership from a list.
/**
 * Удаляет части архива, для которых завершена публикация замены.
 *
 * @param userId — Идентификатор пользователя.
 * @param keys — Полномочия текущего доверенного устройства.
 * @param prefs — Локальные настройки резервного копирования.
 * @param signal — Сигнал отмены операции.
 */
async function reclaim(
  userId: string,
  keys: Authority,
  prefs: Settings,
  signal?: AbortSignal,
) {
  if (prefs.retired?.length) {
    const ids = new Set(prefs.retired);
    for (const info of await listSync("chunk", signal)) {
      if (ids.has(info.id) && info.revision === 1)
        await deleteSync(
          userId,
          "chunk",
          info,
          keys.deviceId,
          keys.code,
          signal,
        );
    }
  }
  delete prefs.retired;
  await save(userId, keys, prefs);
}

/**
 * Согласует незавершённую публикацию с состоянием на сервере.
 *
 * @param userId — Идентификатор пользователя.
 * @param keys — Полномочия текущего доверенного устройства.
 * @param prefs — Локальные настройки резервного копирования.
 * @param signal — Сигнал отмены операции.
 */
async function reconcile(
  userId: string,
  keys: Authority,
  prefs: Settings,
  signal?: AbortSignal,
) {
  if (prefs.retired?.length) await reclaim(userId, keys, prefs, signal);
  const current = await currentCopy(keys, prefs, signal);
  const live = current ? await readManifest(userId, keys, current) : undefined;
  const previous = live?.chunks.map((c) => c.id) ?? [];

  if (prefs.pending) {
    const { revision, version, next, previous: old } = prefs.pending;
    if (current?.revision === revision) {
      if (
        previous.length !== next.length ||
        previous.some((item, i) => item !== next[i])
      )
        throw new Error(damaged);
      prefs.lastBackup = new Date().toISOString();
      prefs.version = version;
      prefs.retired = old;
    } else {
      if (
        current &&
        (current.revision !== revision - 1 ||
          previous.length !== old.length ||
          previous.some((item, i) => item !== old[i]))
      )
        throw new Error(damaged);
      prefs.retired = next;
    }
    delete prefs.pending;
    await reclaim(userId, keys, prefs, signal);
  }
  return { current, previous };
}

/**
 * Читает версию локальной истории для проверки изменений.
 *
 * @param userId — Идентификатор пользователя.
 */
function historyVersion(userId: string) {
  return withVault(
    userId,
    async (vault) => (await vault.get<string>("historyVersion")) ?? "",
  );
}

/**
 * Публикует части архива и описание новой копии.
 *
 * @param userId — Идентификатор пользователя.
 * @param keys — Полномочия текущего доверенного устройства.
 * @param prefs — Локальные настройки резервного копирования.
 * @param signal — Сигнал отмены операции.
 */
async function publish(
  userId: string,
  keys: Authority,
  prefs: Settings,
  signal?: AbortSignal,
) {
  const { deviceId, code, rootKey } = keys;
  const { current, previous } = await reconcile(userId, keys, prefs, signal);
  if (current && prefs.version === (await historyVersion(userId))) {
    delete prefs.error;
    return save(userId, keys, prefs);
  }

  const snapshot = await historySnapshot(userId, rootKey, code, signal);
  const file = snapshot.file;
  if (file.size >= maxSize)
    throw new Error(
      "Для автокопирования архив должен быть меньше 19 МиБ. Сохраните его в файл.",
    );
  const manifest: Manifest = {
    v: 1,
    size: file.size,
    digest: await checksum(file),
    chunks: [],
  };
  for (let offset = 0; offset < file.size; offset += chunkSize)
    manifest.chunks.push({
      id: crypto.randomUUID(),
      size: Math.min(chunkSize, file.size - offset),
    });

  const id = current?.id ?? crypto.randomUUID();
  const revision = (current?.revision ?? 0) + 1;
  prefs.pending = {
    id,
    revision,
    version: snapshot.version,
    previous,
    next: manifest.chunks.map((c) => c.id),
  };
  await save(userId, keys, prefs);
  let offset = 0;
  for (const chunk of manifest.chunks) {
    signal?.throwIfAborted();
    const data = new Uint8Array(
      await file.slice(offset, offset + chunk.size).arrayBuffer(),
    );
    await putSync(
      userId,
      "chunk",
      chunk.id,
      deviceId,
      code,
      1,
      base64(data),
      signal,
    );
    offset += chunk.size;
  }
  // The revision check is the single publication point. Never replace
  // a chunk in place or remove any part of the old copy before this PUT.
  await putSync(
    userId,
    "backup",
    id,
    deviceId,
    code,
    revision,
    base64(utf8(JSON.stringify(manifest))),
    signal,
  );
  delete prefs.pending;
  delete prefs.error;
  prefs.version = snapshot.version;
  prefs.lastBackup = new Date().toISOString();
  prefs.retired = previous;
  await save(userId, keys, prefs);
  if (previous.length) await reclaim(userId, keys, prefs, signal);
}

/**
 * Обрабатывает согласие и при необходимости обновляет копию.
 *
 * @param userId — Идентификатор пользователя.
 * @param signal — Сигнал отмены операции.
 * @param consent — Новое согласие на копирование или отсутствие изменения.
 */
async function run(userId: string, signal?: AbortSignal, consent?: boolean) {
  signal?.throwIfAborted();
  const prefs = await settings(userId);
  if (consent === undefined) {
    if (!prefs.enabled) return;
    if (
      !prefs.pending &&
      !prefs.retired?.length &&
      !prefs.error &&
      prefs.version === (await historyVersion(userId))
    )
      return;
  }
  const keys = await trusted(userId);
  if (prefs.deviceId && prefs.deviceId !== keys.deviceId)
    throw new Error(trustedOnly);
  if (consent !== undefined) {
    prefs.enabled = consent;
    delete prefs.error;
    if (!consent) delete prefs.version;
    await save(userId, keys, prefs);
    if (!consent) {
      // Stopping uploads also stops future retries. Clean up any interrupted
      // upload now, without publishing another manifest.
      if (prefs.pending) await reconcile(userId, keys, prefs, signal);
      else if (prefs.retired?.length)
        await reclaim(userId, keys, prefs, signal);
      return;
    }
  }
  try {
    await publish(userId, keys, prefs, signal);
  } catch (error) {
    signal?.throwIfAborted();
    prefs.error =
      error instanceof ApiError && error.status === 409
        ? "Не удалось обновить копию. Проверьте свободное место и список копий."
        : error instanceof Error
          ? error.message
          : "Не удалось создать резервную копию.";
    await save(userId, keys, prefs);
    throw error;
  }
}

/**
 * Сохраняет выбор пользователя для автоматического копирования.
 *
 * @param userId — Идентификатор пользователя.
 * @param enabled — Разрешение пользователя на фоновое копирование.
 * @param signal — Сигнал отмены операции.
 */
export function setAutoBackup(
  userId: string,
  enabled: boolean,
  signal?: AbortSignal,
): Promise<void> {
  return exclusive(userId, signal, () => run(userId, signal, enabled));
}

/**
 * Проверяет необходимость фоновой копии с учётом ранее данного согласия.
 *
 * @param userId — Идентификатор пользователя.
 * @param signal — Сигнал отмены операции.
 */
export async function runAutoBackup(
  userId: string,
  signal?: AbortSignal,
): Promise<void> {
  if (!(await hasLocalDevice(userId))) return;
  return exclusive(userId, signal, () => run(userId, signal));
}

/**
 * Проверяет и объединяет выбранную копию с локальной историей.
 *
 * @param userId — Идентификатор пользователя.
 * @param info — Идентификатор и версия копии истории.
 * @param signal — Сигнал отмены операции.
 */
export function restoreBackup(
  userId: string,
  info: SyncInfo,
  signal?: AbortSignal,
): Promise<number> {
  return exclusive(userId, signal, async () => {
    const keys = await trusted(userId);
    const manifest = await selectedCopy(userId, keys, info, signal);
    const parts: BlobPart[] = [];
    for (const chunk of manifest.chunks) {
      const record = await getSync("chunk", chunk.id, signal);
      if (record.revision !== 1 || record.deviceId !== info.deviceId)
        throw new Error(damaged);
      await verifySync(userId, "chunk", record, keys.rootKey);
      const data = bytes(record.data);
      if (data.length !== chunk.size) throw new Error(damaged);
      parts.push(data);
    }
    const file = new Blob(parts);
    if (
      file.size !== manifest.size ||
      (await checksum(file)) !== manifest.digest
    )
      throw new Error(damaged);
    signal?.throwIfAborted();
    if ((await trusted(userId)).deviceId !== keys.deviceId)
      throw new Error(trustedOnly);
    return importHistory(userId, keys.rootKey, keys.code, file, signal);
  });
}

/**
 * Удаляет выбранный архив и связанные с ним части.
 *
 * @param userId — Идентификатор пользователя.
 * @param info — Идентификатор и версия копии истории.
 * @param signal — Сигнал отмены операции.
 */
export function deleteBackup(
  userId: string,
  info: SyncInfo,
  signal?: AbortSignal,
): Promise<void> {
  return exclusive(userId, signal, async () => {
    const keys = await trusted(userId);
    const manifest = await selectedCopy(userId, keys, info, signal);
    const prefs = await settings(userId);
    await deleteSync(userId, "backup", info, keys.deviceId, keys.code, signal);
    if (keys.deviceId === info.deviceId) {
      if (prefs.pending?.id === info.id) {
        prefs.retired = [
          ...(prefs.retired ?? []),
          ...prefs.pending.previous,
          ...prefs.pending.next,
        ];
        delete prefs.pending;
      }
      prefs.enabled = false;
      delete prefs.version;
      delete prefs.lastBackup;
      delete prefs.error;
    }
    prefs.retired = [
      ...(prefs.retired ?? []),
      ...manifest.chunks.map((c) => c.id),
    ];
    await save(userId, keys, prefs);
    await reclaim(userId, keys, prefs, signal);
  });
}
