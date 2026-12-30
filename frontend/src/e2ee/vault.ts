import { vaultScope } from "./runtime.ts";
// Device keys, consumed MLS generations and local history are committed together.
// The wrapping key is a non-extractable CryptoKey, scoped to this origin and account.
const encoder = new TextEncoder();
const decoder = new TextDecoder("utf-8", { fatal: true });
/**
 * Переводит текст в байты UTF-8.
 *
 * @param text — Исходный текст.
 */
export const utf8 = (text: string) => encoder.encode(text);
/**
 * Декодирует строку из байтов UTF-8.
 *
 * @param bytes — Исходная последовательность байтов.
 */
export const string = (bytes: Uint8Array) => decoder.decode(bytes);

/**
 * Кодирует байты в Base64.
 *
 * @param bytes — Исходная последовательность байтов.
 */
export function base64(bytes: Uint8Array): string {
  let binary = "";
  for (let i = 0; i < bytes.length; i += 8192)
    binary += String.fromCharCode(...bytes.subarray(i, i + 8192));
  return btoa(binary);
}

/**
 * Восстанавливает байты из Base64.
 *
 * @param encoded — Закодированная строка.
 */
export function bytes(encoded: string) {
  const decoded = atob(encoded);
  const value = new Uint8Array(decoded.length);
  for (let i = 0; i < decoded.length; i++) value[i] = decoded.charCodeAt(i);
  if (base64(value) !== encoded)
    throw new Error("Некорректная кодировка ключа.");
  return value;
}

/**
 * Вычисляет дайджест строки.
 *
 * @param text — Исходный текст.
 */
export async function digest(text: string) {
  return base64(
    new Uint8Array(await crypto.subtle.digest("SHA-256", utf8(text))),
  );
}

interface RecordData {
  iv: Uint8Array<ArrayBuffer>;
  ciphertext: ArrayBuffer;
}

let database: Promise<IDBDatabase> | undefined;
/** Открывает базу IndexedDB для хранилища ключей. */
function open(): Promise<IDBDatabase> {
  if (!database) {
    database = new Promise((resolve, reject) => {
      const request = indexedDB.open("meetspace-e2ee-v1", 1);
      /** Создаёт хранилище записей при обновлении схемы IndexedDB. */
      request.onupgradeneeded = () => request.result.createObjectStore("vault");
      /** Передаёт ошибку открытия базы вызывающему коду. */
      request.onerror = () => reject(request.error);
      /** Возвращает открытое подключение к IndexedDB. */
      request.onsuccess = () => resolve(request.result);
    });
  }
  return database;
}

/**
 * Выполняет операцию в транзакции IndexedDB.
 *
 * @param mode — Режим доступа транзакции IndexedDB.
 * @param action — Операция в рамках транзакции.
 */
async function transaction<T>(
  mode: IDBTransactionMode,
  action: (store: IDBObjectStore) => IDBRequest<T>,
): Promise<T> {
  const db = await open();
  return new Promise((resolve, reject) => {
    const tx = db.transaction("vault", mode, { durability: "strict" });
    /** Отклоняет операцию при отмене транзакции хранилища. */
    tx.onabort = () => reject(tx.error ?? new Error("Ошибка хранилища E2EE."));
    /** Передаёт ошибку транзакции вызывающему коду. */
    tx.onerror = () => reject(tx.error);
    try {
      const request = action(tx.objectStore("vault"));
      /** Возвращает результат запроса после завершения транзакции. */
      tx.oncomplete = () => resolve(request.result);
    } catch (error) {
      tx.abort();
      reject(error);
    }
  });
}

/**
 * Защищает значение с привязкой к имени записи.
 *
 * @param key — Ключ для обработки данных.
 * @param name — Имя записи в хранилище.
 * @param value — Данные для сохранения.
 */
export async function seal(
  key: CryptoKey,
  name: string,
  value: unknown,
): Promise<RecordData> {
  const iv = crypto.getRandomValues(new Uint8Array(12));
  const ciphertext = await crypto.subtle.encrypt(
    { name: "AES-GCM", iv, additionalData: utf8(name) },
    key,
    utf8(JSON.stringify(value)),
  );
  return { iv, ciphertext };
}

/**
 * Открывает и проверяет значение по имени записи.
 *
 * @param key — Ключ для обработки данных.
 * @param name — Имя записи в хранилище.
 * @param record — Сохранённая запись.
 */
export async function unseal<T>(
  key: CryptoKey,
  name: string,
  record: RecordData,
): Promise<T> {
  const data = await crypto.subtle.decrypt(
    { name: "AES-GCM", iv: record.iv, additionalData: utf8(name) },
    key,
    record.ciphertext,
  );
  return JSON.parse(string(new Uint8Array(data)));
}

export interface Vault {
  /**
   * Читает значение из хранилища по имени.
   *
   * @param name — Имя записи в хранилище.
   */
  get<T>(name: string): Promise<T | undefined>;
  /**
   * Сохраняет изменения и удаляет перечисленные записи.
   *
   * @param entries — Изменённые записи по именам.
   * @param remove — Имена записей для удаления.
   */
  save(entries: Record<string, unknown>, remove?: string[]): Promise<void>;
  /**
   * Перечисляет записи с заданным префиксом.
   *
   * @param prefix — Начало имени искомых записей.
   */
  list(prefix: string): Promise<string[]>;
}

// Personal chats are also used without E2EE. Keep periodic maintenance cheap
// and avoid generating an account wrapping key just to check enrollment.
/**
 * Проверяет наличие устройства в локальном хранилище.
 *
 * @param userId — Идентификатор пользователя.
 */
export async function hasLocalDevice(userId: string) {
  return !!(await transaction("readonly", (store) =>
    store.count(vaultScope(userId) + "/device"),
  ));
}

/**
 * Открывает хранилище аккаунта на время переданной операции.
 *
 * @param userId — Идентификатор пользователя.
 * @param fn — Операция в пределах выбранного хранилища.
 */
export function withVault<T>(
  userId: string,
  fn: (vault: Vault) => Promise<T>,
): Promise<T> {
  if (
    !userId ||
    !globalThis.isSecureContext ||
    !navigator.locks ||
    !globalThis.indexedDB
  )
    throw new Error(
      "Для E2EE нужен современный браузер с HTTPS и локальным хранилищем.",
    );
  const prefix = vaultScope(userId) + "/";
  return navigator.locks.request(
    "meetspace-e2ee-v1/" + vaultScope(userId),
    async () => {
      const keyName = prefix + "key";
      let key: CryptoKey = await transaction("readonly", (store) =>
        store.get(keyName),
      );
      if (!key) {
        key = await crypto.subtle.generateKey(
          { name: "AES-GCM", length: 256 },
          false,
          ["encrypt", "decrypt"],
        );
        await transaction("readwrite", (store) => store.add(key, keyName));
      }
      return fn({
        /**
         * Читает и расшифровывает значение профиля.
         *
         * @param name — Имя записи в хранилище.
         */
        async get<T>(name: string) {
          const record = await transaction("readonly", (store) =>
            store.get(prefix + name),
          );
          return record ? unseal<T>(key, prefix + name, record) : undefined;
        },
        /**
         * Записывает и удаляет значения в пределах аккаунта.
         *
         * @param entries — Изменённые записи по именам.
         * @param remove — Имена записей для удаления.
         */
        async save(entries, remove = []) {
          // Commit the change token in the same transaction as the history
          // records, so a failed write cannot make a backup look up to date.
          // A reserved outgoing generation has no server message ID yet and
          // cannot enter a backup until the send has been acknowledged.
          /**
           * Распознаёт запись локальной истории по имени.
           *
           * @param name — Имя записи в хранилище.
           */
          const history = (name: string) => name.startsWith("history/");
          const acknowledged = Object.entries(entries).some(
            ([name, value]) =>
              history(name) &&
              value &&
              typeof value === "object" &&
              "messageId" in value &&
              value.messageId,
          );
          if (acknowledged || remove.some(history))
            entries = { ...entries, historyVersion: crypto.randomUUID() };
          const records = await Promise.all(
            Object.entries(entries).map(
              async ([name, value]) =>
                [prefix + name, await seal(key, prefix + name, value)] as const,
            ),
          );
          if (!records.length && !remove.length) return;
          await transaction("readwrite", (store) => {
            for (const [name, value] of records) store.put(value, name);
            for (const name of remove) store.delete(prefix + name);
            return store.count(keyName);
          });
        },
        /**
         * Получает значения аккаунта с заданным началом имени.
         *
         * @param start — Начало имени искомых записей.
         */
        async list(start) {
          const range = IDBKeyRange.bound(
            prefix + start,
            prefix + start + "\uffff",
          );
          const names = await transaction("readonly", (store) =>
            store.getAllKeys(range),
          );
          return names.map((name) => String(name).slice(prefix.length));
        },
      });
    },
  );
}

// Installed apps call this only after confirmed account deletion. Delete
// exactly one namespace, including the wrapping key, in a single transaction.
/**
 * Очищает локальное хранилище аккаунта.
 *
 * @param userId — Идентификатор пользователя.
 */
export async function eraseAccountVault(userId: string) {
  if (!userId) throw new Error("Не указан аккаунт.");
  const scope = vaultScope(userId);
  await navigator.locks.request("meetspace-e2ee-v1/" + scope, () =>
    transaction("readwrite", (store) =>
      store.delete(IDBKeyRange.bound(scope + "/", scope + "/\uffff")),
    ),
  );
}

// A stale clear-history event must not remove messages received after its cutoff.
/**
 * Удаляет локальную историю чата до указанной границы.
 *
 * @param user — Идентификатор локального пользователя.
 * @param conversation — Идентификатор переписки.
 * @param cutoff — Граница очистки истории переписки.
 */
export async function clearHistoryThrough(
  user: string,
  conversation: string,
  cutoff: number,
) {
  if (!Number.isSafeInteger(cutoff) || cutoff <= 0) return;
  return withVault(user, async (vault) => {
    const name = "cutoff/" + conversation;
    const known = await vault.get<number>(name);
    if (known && known >= cutoff) return;
    const remove: string[] = [];
    for (const path of await vault.list("history/" + conversation + "/")) {
      const row = await vault.get<{ sequence?: string }>(path);
      if (row?.sequence && BigInt(row.sequence) <= BigInt(cutoff))
        remove.push(path);
    }
    await vault.save({ [name]: cutoff }, remove);
  });
}
