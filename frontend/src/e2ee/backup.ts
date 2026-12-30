import { serverOrigin } from "./runtime.ts";
import { requireRecovery } from "./devices";
import { base64, bytes, seal, unseal, utf8, withVault } from "./vault";

const limit = 64 * 1024 * 1024;
/**
 * Привязывает архив к серверу и аккаунту.
 *
 * @param userId — Идентификатор пользователя.
 */
const context = (userId: string) =>
  "meetspace/history/v1\n" + serverOrigin() + "\n" + userId;
const namePattern =
  /^history\/[a-f0-9-]{36}\/[a-f0-9-]{36}\/[a-f0-9-]{36}\/[a-zA-Z0-9+/]{43}=$/;

/**
 * Получает ключ архива из данных восстановления.
 *
 * @param userId — Идентификатор пользователя.
 * @param rootKey — Открытый корневой ключ аккаунта.
 * @param code — Резервный код восстановления доступа.
 * @param salt — Случайная соль для выработки ключа.
 */
async function derive(
  userId: string,
  rootKey: string,
  code: string,
  salt: Uint8Array<ArrayBuffer>,
) {
  await requireRecovery(rootKey, code);
  const raw = await crypto.subtle.importKey(
    "raw",
    bytes(code.trim()),
    "HKDF",
    false,
    ["deriveKey"],
  );
  return crypto.subtle.deriveKey(
    { name: "HKDF", hash: "SHA-256", salt, info: utf8(context(userId)) },
    raw,
    { name: "AES-GCM", length: 256 },
    false,
    ["encrypt", "decrypt"],
  );
}

// Only confirmed history. Restoring an old sending ratchet could reuse a generation.
/**
 * Создаёт зашифрованный файл истории.
 *
 * @param userId — Идентификатор пользователя.
 * @param rootKey — Открытый корневой ключ аккаунта.
 * @param code — Резервный код восстановления доступа.
 */
export async function exportHistory(
  userId: string,
  rootKey: string,
  code: string,
) {
  return (await historySnapshot(userId, rootKey, code)).file;
}

/**
 * Формирует снимок подтверждённых сообщений и версию архива.
 *
 * @param userId — Идентификатор пользователя.
 * @param rootKey — Открытый корневой ключ аккаунта.
 * @param code — Резервный код восстановления доступа.
 * @param signal — Сигнал отмены операции.
 */
export async function historySnapshot(
  userId: string,
  rootKey: string,
  code: string,
  signal?: AbortSignal,
) {
  const salt = crypto.getRandomValues(new Uint8Array(32));
  const key = await derive(userId, rootKey, code, salt);
  const { records, version } = await confirmedHistory(userId, signal);
  const { iv, ciphertext } = await seal(key, context(userId), records);
  const blob = new Blob(
    [
      JSON.stringify({
        v: 1,
        salt: base64(salt),
        iv: base64(iv),
        data: base64(new Uint8Array(ciphertext)),
      }),
    ],
    { type: "application/octet-stream" },
  );
  if (blob.size > limit) throw new Error("Архив превышает 64 МиБ.");
  return { file: blob, version };
}

/**
 * Проверяет и импортирует файл истории в профиль.
 *
 * @param userId — Идентификатор пользователя.
 * @param rootKey — Открытый корневой ключ аккаунта.
 * @param code — Резервный код восстановления доступа.
 * @param file — Зашифрованный архив истории.
 * @param signal — Сигнал отмены операции.
 */
export async function importHistory(
  userId: string,
  rootKey: string,
  code: string,
  file: Blob,
  signal?: AbortSignal,
) {
  if (file.size > limit) throw new Error("Архив превышает 64 МиБ.");
  try {
    const archive = JSON.parse(await file.text());
    if (archive.v !== 1) throw new Error();
    const key = await derive(userId, rootKey, code, bytes(archive.salt));
    const records = await unseal<Record<string, unknown>>(
      key,
      context(userId),
      { iv: bytes(archive.iv), ciphertext: bytes(archive.data).buffer },
    );
    return mergeHistory(userId, records, signal);
  } catch {
    signal?.throwIfAborted();
    throw new Error(
      "Не удалось открыть архив. Проверьте ключ, аккаунт и адрес сайта.",
    );
  }
}

/**
 * Отбирает подтверждённые записи истории для экспорта.
 *
 * @param userId — Идентификатор пользователя.
 * @param signal — Сигнал отмены операции.
 */
export async function confirmedHistory(userId: string, signal?: AbortSignal) {
  const records: Record<string, unknown> = {};
  const version = await withVault(userId, async (vault) => {
    const names = (await vault.list("history/")).filter((name) =>
      namePattern.test(name),
    );
    for (let i = 0; i < names.length; i += 64) {
      signal?.throwIfAborted();
      await Promise.all(
        names.slice(i, i + 64).map(async (name) => {
          const record = await vault.get<{ messageId?: string }>(name);
          if (record?.messageId) records[name] = record;
        }),
      );
    }
    return (await vault.get<string>("historyVersion")) ?? "";
  });
  signal?.throwIfAborted();
  return { records, version };
}

/**
 * Объединяет записи истории с содержимым локального хранилища.
 *
 * @param userId — Идентификатор пользователя.
 * @param records — Записи переносимой истории.
 * @param signal — Сигнал отмены операции.
 */
export async function mergeHistory(
  userId: string,
  records: Record<string, unknown>,
  signal?: AbortSignal,
) {
  if (
    !records ||
    typeof records !== "object" ||
    Object.keys(records).some((name) => !namePattern.test(name))
  )
    throw new Error();
  return withVault(userId, async (vault) => {
    signal?.throwIfAborted();
    const entries = Object.entries(records);
    const existing = new Set(await vault.list("history/"));
    const cutoffs = new Map<string, number>();
    const added: [string, unknown][] = [];
    for (const [name, value] of entries) {
      if (existing.has(name)) continue;
      const conversation = name.split("/")[1];
      if (!cutoffs.has(conversation))
        cutoffs.set(
          conversation,
          (await vault.get<number>("cutoff/" + conversation)) || 0,
        );
      const { sequence, messageId } = value as {
        sequence: string;
        messageId: string;
      };
      if (
        messageId &&
        sequence &&
        BigInt(sequence) > BigInt(cutoffs.get(conversation)!)
      )
        added.push([name, value]);
    }
    signal?.throwIfAborted();
    await vault.save(Object.fromEntries(added));
    return added.length;
  });
}
