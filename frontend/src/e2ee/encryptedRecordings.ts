import { ApiError, binaryRequest, request } from "../api";
import {
  certText,
  currentDevice,
  sign,
  verify,
  type Device,
  type LocalDevice,
} from "./devices";
import { base64, bytes, string, utf8, withVault } from "./vault";
import {
  unwrapRecordingKey,
  wrapRecordingKey,
  type WrappedKey,
} from "./recordingKeys";

type Target = Device & { recordingKey: string; rootKey: string };
export type Audience = "local" | "owner" | "hosts" | "participants";
export type EncryptedRecording = Device & {
  rootKey: string;
  id: string;
  conferenceId: string;
  title: string;
  local?: boolean;
  createdAt: string;
  status: "recording" | "ready" | "interrupted";
  parts: number;
  size: number;
  data: string;
  signature: string;
};
type Manifest = {
  v: 1;
  mime: string;
  keys: WrappedKey[];
  audience: Audience;
  size: number;
  chain: string;
};
const partSize = 880 * 1024;
const maxParts = 20000;
const uuid = /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
/**
 * Строит адрес API записей комнаты.
 *
 * @param room — Идентификатор конференции.
 * @param id — Идентификатор защищённой записи.
 */
const path = (room: string, id?: string) => {
  if (!uuid.test(room) || (id !== undefined && !uuid.test(id))) throw invalid();
  return "/conferences/" + room + "/e2ee/recordings" + (id ? "/" + id : "");
};
/** Создаёт ошибку проверки защищённой записи. */
const invalid = () =>
  new Error("Не удалось проверить целостность зашифрованной записи.");
/**
 * Формирует привязку записи к конференции.
 *
 * @param room — Идентификатор конференции.
 * @param id — Идентификатор защищённой записи.
 */
const identity = (room: string, id: string) => room + "/" + id;
/**
 * Формирует аутентифицируемые данные части записи.
 *
 * @param room — Идентификатор конференции.
 * @param id — Идентификатор защищённой записи.
 * @param index — Порядковый номер части записи.
 */
const aad = (room: string, id: string, index: number) =>
  utf8(["meetspace/recording-part/v1", room, id, index].join("\n"));
/**
 * Собирает подписываемый заголовок записи из метаданных и количества частей.
 *
 * @param room — Идентификатор конференции.
 * @param id — Идентификатор защищённой записи.
 * @param device — Идентификаторы автора и устройства, создавшего запись.
 * @param parts — Число частей записи.
 * @param data — Защищённые данные описания записи.
 */
const header = (
  room: string,
  id: string,
  device: Pick<Device, "userId" | "deviceId">,
  parts: number,
  data: string,
) =>
  [
    "meetspace/media-recording/v1",
    room,
    id,
    device.userId,
    device.deviceId,
    parts ? "finish" : "start",
    parts,
    data,
  ].join("\n");

/**
 * Загружает доступные записи с возможностью фильтрации по комнате.
 *
 * @param signal — Сигнал отмены операции.
 * @param room — Идентификатор конференции.
 */
export async function listRecordings(signal: AbortSignal, room?: string) {
  const list = await request<{ items: EncryptedRecording[] }>(
    room ? path(room) : "/e2ee/recordings",
    { signal },
  );
  return (list.items ?? []).map((item) => ({ ...item, local: false }));
}
/**
 * Формирует ключ локального заголовка записи.
 *
 * @param id — Идентификатор защищённой записи.
 */
const localHeader = (id: string) => "local-recordings/" + id;
/**
 * Возвращает префикс локальных частей записи.
 *
 * @param id — Идентификатор защищённой записи.
 */
const localPart = (id: string) => "local-recording-parts/" + id + "/";
const localMarker = "meetspace/local-recording/v1";
/**
 * Перечисляет записи в хранилище браузера.
 *
 * @param userId — Идентификатор пользователя.
 */
export async function listLocalRecordings(userId: string) {
  return withVault(userId, async (vault) => {
    const ids = await vault.list("local-recordings/");
    const all = await Promise.all(
      ids.map((id) => vault.get<EncryptedRecording>(id)),
    );
    return all
      .filter(
        (item): item is EncryptedRecording =>
          !!item?.local && item.userId === userId,
      )
      .sort((a, b) => b.createdAt.localeCompare(a.createdAt));
  });
}

/**
 * Загружает локальную часть записи по порядковому номеру.
 *
 * @param userId — Идентификатор пользователя.
 * @param id — Идентификатор защищённой записи.
 * @param index — Порядковый номер части записи.
 */
async function loadLocalPart(userId: string, id: string, index: number) {
  const value = await withVault(userId, (vault) =>
    vault.get<string>(localPart(id) + index),
  );
  if (!value) throw invalid();
  return bytes(value);
}

/**
 * Удаляет запись из соответствующего хранилища.
 *
 * @param item — Сведения о зашифрованной записи.
 */
export function removeRecording(item: EncryptedRecording) {
  if (item.local) {
    if (!uuid.test(item.id)) throw invalid();
    return withVault(item.userId, async (vault) =>
      vault.save({}, [
        localHeader(item.id),
        ...(await vault.list(localPart(item.id))),
      ]),
    );
  }
  return request(path(item.conferenceId, item.id), { method: "DELETE" });
}
/**
 * Включает очередной фрагмент в цепочку контрольных сумм.
 *
 * @param previous — Контрольная сумма предыдущего шага.
 * @param part — Байты очередной части записи.
 */
async function chainHash(previous: string, part: Uint8Array) {
  const data = new Uint8Array(previous.length + part.length);
  data.set(utf8(previous));
  data.set(part, previous.length);
  return base64(new Uint8Array(await crypto.subtle.digest("SHA-256", data)));
}

// Part indexes are immutable. Retry with the identical encrypted File, even
// when the server accepted the first upload but the acknowledgement was lost.
/**
 * Повторяет операцию с фрагментом после временной ошибки.
 *
 * @param signal — Сигнал отмены операции.
 * @param operation — Операция для выполнения.
 */
async function retryPart<T>(signal: AbortSignal, operation: () => Promise<T>) {
  for (let n = 0; ; n++) {
    signal.throwIfAborted();
    try {
      return await operation();
    } catch (error) {
      signal.throwIfAborted();
      const limited = error instanceof ApiError && error.status === 429;
      if (
        n >= (limited ? 5 : 3) ||
        !(
          limited ||
          error instanceof TypeError ||
          (error instanceof ApiError && error.status >= 500)
        )
      )
        throw error;
      await new Promise<void>((resolve, reject) => {
        /** Прерывает ожидание перед повтором. */
        const cancel = () => {
          clearTimeout(timer);
          reject(signal.reason);
        };
        const timer = window.setTimeout(
          () => {
            signal.removeEventListener("abort", cancel);
            resolve();
          },
          limited ? Math.min(30000, 5000 * 2 ** n) : 500 * 2 ** n,
        );
        signal.addEventListener("abort", cancel, { once: true });
      });
    }
  }
}

/**
 * Создаёт сеанс защищённой записи для выбранных получателей.
 *
 * @param room — Идентификатор конференции.
 * @param device — Данные устройства.
 * @param mime — Тип и формат медиаданных.
 * @param targets — Устройства, для которых защищается ключ записи.
 * @param audience — Состав участников, которым предназначена запись.
 * @param signal — Сигнал отмены операции.
 */
export async function beginRecording(
  room: string,
  device: LocalDevice,
  mime: string,
  targets: Target[],
  audience: Audience,
  signal: AbortSignal,
) {
  if (
    !targets.some(
      (t) =>
        t.deviceId === device.deviceId &&
        t.userId === device.userId &&
        t.publicKey === device.publicKey,
    )
  )
    throw invalid();
  const local = audience === "local";
  if (
    local &&
    (targets.length !== 1 || targets[0].deviceId !== device.deviceId)
  )
    throw invalid();
  const id = crypto.randomUUID();
  const raw = crypto.getRandomValues(new Uint8Array(32));
  const key = await crypto.subtle.importKey("raw", raw, "AES-GCM", false, [
    "encrypt",
  ]);
  const keys = await Promise.all(
    targets.map((target) => wrapRecordingKey(identity(room, id), raw, target)),
  );
  raw.fill(0);
  let parts = 0,
    size = 0,
    chain = "";
  /**
   * Сохраняет текущую или окончательную версию описания записи.
   *
   * @param finish — Является ли сохраняемая версия записи последней.
   */
  async function commit(finish: boolean): Promise<EncryptedRecording> {
    const manifest: Manifest = { v: 1, mime, keys, audience, size, chain };
    const data = base64(
      utf8(local && !finish ? localMarker : JSON.stringify(manifest)),
    );
    const signature = await sign(
      device.signKey,
      header(room, id, device, finish ? parts : 0, data),
    );
    if (local && finish) {
      const saved: EncryptedRecording = {
        ...notice,
        local: true,
        parts,
        size,
        data,
        signature,
        status: "ready",
      };
      await withVault(device.userId, (vault) =>
        vault.save({ [localHeader(id)]: saved }),
      );
      return saved;
    }
    const { item } = await request<{ item: EncryptedRecording }>(
      finish ? path(room, id) + "/finish" : path(room),
      {
        method: "POST",
        body: {
          ...(!finish ? { id } : {}),
          deviceId: device.deviceId,
          parts: finish ? parts : 0,
          data,
          signature,
        },
        signal,
      },
    );
    if (
      item.id !== id ||
      item.conferenceId !== room ||
      item.userId !== device.userId ||
      item.deviceId !== device.deviceId ||
      item.publicKey !== device.publicKey ||
      item.rootKey !== device.rootKey ||
      item.signature !== signature ||
      item.data !== data
    )
      throw invalid();
    return { ...item, local: false };
  }
  const notice: EncryptedRecording = await commit(false);
  if (local) {
    try {
      await withVault(device.userId, (vault) =>
        vault.save({
          [localHeader(id)]: { ...notice, local: true, status: "interrupted" },
        }),
      );
    } catch (error) {
      await removeRecording(notice).catch(() => {});
      throw error;
    }
  }
  return {
    item: notice,
    // Renew only the public indicator. Its signed marker never contains a
    // chunk, key envelope, content digest or recording manifest.
    renew: local ? () => commit(false) : undefined,
    /** Отменяет запись и удаляет незавершённые данные. */
    async cancel() {
      if (local) await removeRecording({ ...notice, local: true });
      await removeRecording(notice);
    },
    /**
     * Добавляет зашифрованный фрагмент в запись.
     *
     * @param blob — Очередной фрагмент записи от браузера.
     */
    async append(blob: Blob) {
      for (let offset = 0; offset < blob.size; offset += partSize) {
        if (parts >= maxParts)
          throw new Error("Достигнут предел размера записи.");
        signal.throwIfAborted();
        const plain = await blob.slice(offset, offset + partSize).arrayBuffer();
        const iv = crypto.getRandomValues(new Uint8Array(12));
        const cipher = await crypto.subtle.encrypt(
          { name: "AES-GCM", iv, additionalData: aad(room, id, parts) },
          key,
          plain,
        );
        const frame = new Uint8Array(iv.length + cipher.byteLength);
        frame.set(iv);
        frame.set(new Uint8Array(cipher), iv.length);
        if (local) {
          await withVault(device.userId, async (vault) => {
            if (!(await vault.get(localHeader(id)))) throw invalid();
            await vault.save({ [localPart(id) + parts]: base64(frame) });
          });
        } else {
          const body = new File([frame], "part", {
            type: "application/octet-stream",
          });
          await retryPart(signal, () =>
            binaryRequest(path(room, id) + "/parts/" + parts, {
              method: "PUT",
              body,
              signal,
            }),
          );
        }
        chain = await chainHash(chain, frame);
        size += frame.length;
        parts++;
      }
    },
    /** Завершает публикацию записи. */
    finish() {
      if (!parts) throw new Error("Нет данных для записи.");
      return retryPart(signal, () => commit(true));
    },
  };
}

/**
 * Проверяет и расшифровывает части записи для воспроизведения.
 *
 * @param userId — Идентификатор пользователя.
 * @param item — Сведения о зашифрованной записи.
 * @param signal — Сигнал отмены операции.
 * @param progress — Обработчик прогресса загрузки записи.
 */
export async function openRecording(
  userId: string,
  item: EncryptedRecording,
  signal: AbortSignal,
  progress: (percent: number) => void,
) {
  const { conferenceId: room, id, parts, size, data, signature } = item;
  const url = path(room, id);
  if (
    item.status !== "ready" ||
    !Number.isSafeInteger(parts) ||
    parts < 1 ||
    parts > maxParts ||
    data.length > 180000 ||
    !uuid.test(item.userId) ||
    !uuid.test(item.deviceId)
  )
    throw invalid();
  const local = await currentDevice(userId);
  const pin = await withVault(userId, (vault) =>
    vault.get<string>("pin/" + item.userId),
  );
  if (!local || pin !== item.rootKey)
    throw new Error(
      "Это устройство не участвовало во встрече или ключ организатора изменился.",
    );
  await verify(item.rootKey, certText(item), item.certificate);
  await verify(item.publicKey, header(room, id, item, parts, data), signature);
  const meta: Manifest = JSON.parse(string(bytes(data)));
  if (
    meta.v !== 1 ||
    !Array.isArray(meta.keys) ||
    meta.size !== size ||
    !/^video\/(webm|mp4)(;.*)?$/i.test(meta.mime)
  )
    throw invalid();
  const wrapped = meta.keys.find(
    (k) => k.userId === userId && k.deviceId === local.deviceId,
  );
  if (!wrapped)
    throw new Error(
      "Для просмотра нужно устройство, которому организатор открыл запись.",
    );
  const key = await unwrapRecordingKey(identity(room, id), wrapped);
  let total = 0,
    chain = "";
  const result: Blob[] = [];
  for (let i = 0; i < parts; i++) {
    signal.throwIfAborted();
    const frame = item.local
      ? await loadLocalPart(userId, id, i)
      : await retryPart(signal, async () => {
          const response = await binaryRequest(url + "/parts/" + i, { signal });
          if (Number(response.headers.get("content-length")) > partSize + 28) {
            await response.body?.cancel();
            throw invalid();
          }
          return new Uint8Array(await response.arrayBuffer());
        });
    if (frame.byteLength <= 28 || frame.byteLength > partSize + 28)
      throw invalid();
    const plain = await crypto.subtle.decrypt(
      {
        name: "AES-GCM",
        iv: frame.slice(0, 12),
        additionalData: aad(room, id, i),
      },
      key,
      frame.slice(12),
    );
    total += frame.length;
    chain = await chainHash(chain, frame);
    result.push(new Blob([plain]));
    progress(Math.round((100 * (i + 1)) / parts));
  }
  if (total !== size || chain !== meta.chain) throw invalid();
  signal.throwIfAborted();
  return new Blob(result, { type: meta.mime });
}
