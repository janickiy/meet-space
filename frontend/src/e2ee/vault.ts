import { vaultScope } from "./runtime.ts";
// Device keys, consumed MLS generations and local history are committed together.
// The wrapping key is a non-extractable CryptoKey, scoped to this origin and account.
const encoder = new TextEncoder();
const decoder = new TextDecoder("utf-8", { fatal: true });
export const utf8 = (text: string) => encoder.encode(text);
export const string = (bytes: Uint8Array) => decoder.decode(bytes);

export function base64(bytes: Uint8Array): string {
  let binary = "";
  for (let i = 0; i < bytes.length; i += 8192)
    binary += String.fromCharCode(...bytes.subarray(i, i + 8192));
  return btoa(binary);
}

export function bytes(encoded: string) {
  const decoded = atob(encoded);
  const value = new Uint8Array(decoded.length);
  for (let i = 0; i < decoded.length; i++) value[i] = decoded.charCodeAt(i);
  if (base64(value) !== encoded)
    throw new Error("Некорректная кодировка ключа.");
  return value;
}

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
function open(): Promise<IDBDatabase> {
  if (!database) {
    database = new Promise((resolve, reject) => {
      const request = indexedDB.open("meetspace-e2ee-v1", 1);
      request.onupgradeneeded = () => request.result.createObjectStore("vault");
      request.onerror = () => reject(request.error);
      request.onsuccess = () => resolve(request.result);
    });
  }
  return database;
}

async function transaction<T>(
  mode: IDBTransactionMode,
  action: (store: IDBObjectStore) => IDBRequest<T>,
): Promise<T> {
  const db = await open();
  return new Promise((resolve, reject) => {
    const tx = db.transaction("vault", mode, { durability: "strict" });
    tx.onabort = () => reject(tx.error ?? new Error("Ошибка хранилища E2EE."));
    tx.onerror = () => reject(tx.error);
    try {
      const request = action(tx.objectStore("vault"));
      tx.oncomplete = () => resolve(request.result);
    } catch (error) {
      tx.abort();
      reject(error);
    }
  });
}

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
  get<T>(name: string): Promise<T | undefined>;
  save(entries: Record<string, unknown>, remove?: string[]): Promise<void>;
  list(prefix: string): Promise<string[]>;
}

// Personal chats are also used without E2EE. Keep periodic maintenance cheap
// and avoid generating an account wrapping key just to check enrollment.
export async function hasLocalDevice(userId: string) {
  return !!(await transaction("readonly", (store) =>
    store.count(vaultScope(userId) + "/device"),
  ));
}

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
        async get<T>(name: string) {
          const record = await transaction("readonly", (store) =>
            store.get(prefix + name),
          );
          return record ? unseal<T>(key, prefix + name, record) : undefined;
        },
        async save(entries, remove = []) {
          // Commit the change token in the same transaction as the history
          // records, so a failed write cannot make a backup look up to date.
          // A reserved outgoing generation has no server message ID yet and
          // cannot enter a backup until the send has been acknowledged.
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
