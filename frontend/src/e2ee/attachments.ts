import type { ChatTransport } from "../api";
import { validateAttachment } from "../attachmentPolicy.ts";
import type { ChatAttachment } from "../types";
import { base64, bytes, utf8 } from "./vault.ts";

/** Sent only inside an authenticated MLS application message. */
export type EncryptedFile = {
  id: string;
  key: string;
  iv: string;
  filename: string;
  mimeType: string;
  size: number;
};

const binary = "application/octet-stream";
const opaqueName = "encrypted.bin";
const tagBytes = 16;
/** Возвращает ошибку проверки зашифрованного файла. */
const invalidFile = () =>
  new Error("Не удалось проверить зашифрованное вложение.");

/**
 * Подготавливает обезличенные метаданные вложения с учётом размера шифротекста.
 *
 * @param size — Размер исходного файла в байтах до добавления тега аутентификации.
 */
export function opaqueAttachment(size: number) {
  return { filename: opaqueName, mimeType: binary, size: size + tagBytes };
}

/**
 * Проверяет допустимость файла для защищённой загрузки.
 *
 * @param file — Вложение перед шифрованием.
 * @param limit — Максимальный размер файла в байтах.
 */
export function validateEncryptedFile(
  file: Pick<File, "name" | "size">,
  limit?: number,
) {
  const { name, size } = file;
  if (
    typeof name !== "string" ||
    name !== name.trim() ||
    [...name].length > 180 ||
    /[\p{Cc}\p{Cf}\p{Cs}/\\:]|\.\./u.test(name) ||
    !Number.isSafeInteger(size)
  )
    return "Недопустимое имя или размер вложения.";
  return validateAttachment(file, limit);
}

/**
 * Определяет тип изображения по имени файла.
 *
 * @param filename — Имя файла с расширением.
 */
function imageType(filename: string) {
  switch (filename.split(".").pop()?.toLowerCase()) {
    case "jpg":
    case "jpeg":
      return "image/jpeg";
    case "png":
      return "image/png";
    case "webp":
      return "image/webp";
  }
}

// Only these three passive image formats may be previewed as object URLs.
/**
 * Подбирает тип содержимого для вложения.
 *
 * @param filename — Имя файла с расширением.
 * @param type — Заявленный тип содержимого.
 */
function contentType(filename: string, type: string) {
  return (
    imageType(filename) ||
    (/^(?:text|application)\/[a-z0-9.+_-]{1,120}$/.test(type) ? type : binary)
  );
}

/**
 * Сверяет сигнатуру изображения с его описанием.
 *
 * @param data — Байты проверяемого изображения.
 * @param file — Описание зашифрованного файла.
 */
function checkImage(data: ArrayBuffer, file: EncryptedFile) {
  const head = new Uint8Array(data, 0, Math.min(12, data.byteLength));
  /**
   * Сравнивает фрагмент файла с ожидаемой сигнатурой.
   *
   * @param offset — Смещение в байтах.
   * @param signature — Ожидаемые байты заголовка изображения.
   */
  const matches = (offset: number, ...signature: number[]) =>
    signature.every((byte, i) => head[offset + i] === byte);
  if (
    (file.mimeType === "image/png" &&
      !matches(0, 137, 80, 78, 71, 13, 10, 26, 10)) ||
    (file.mimeType === "image/jpeg" && !matches(0, 255, 216, 255)) ||
    (file.mimeType === "image/webp" &&
      !(matches(0, 82, 73, 70, 70) && matches(8, 87, 69, 66, 80)))
  )
    throw invalidFile();
}

/**
 * Проверяет формат служебных данных зашифрованного файла.
 *
 * @param file — Описание зашифрованного файла.
 */
export function checkEncryptedMetadata(file: EncryptedFile) {
  if (
    !file ||
    typeof file.id !== "string" ||
    !file.id ||
    validateEncryptedFile({ name: file.filename, size: file.size }) ||
    typeof file.mimeType !== "string" ||
    file.mimeType !== contentType(file.filename, file.mimeType) ||
    typeof file.key !== "string" ||
    file.key.length !== 44 ||
    bytes(file.key).length !== 32 ||
    typeof file.iv !== "string" ||
    file.iv.length !== 16 ||
    bytes(file.iv).length !== 12
  )
    throw invalidFile();
}

/**
 * Готовит параметры шифрования с привязкой к чату и файлу.
 *
 * @param scopeId — Идентификатор чата или конференции.
 * @param file — Описание зашифрованного файла.
 */
function parameters(scopeId: string, file: EncryptedFile) {
  if (!scopeId) throw invalidFile();
  return {
    name: "AES-GCM",
    iv: bytes(file.iv),
    tagLength: tagBytes * 8,
    additionalData: utf8(
      JSON.stringify([
        "meetspace/attachment/v1",
        scopeId,
        file.id,
        file.filename,
        file.mimeType,
        file.size,
      ]),
    ),
  };
}

/**
 * Шифрует вложение перед отправкой.
 *
 * @param scopeId — Идентификатор чата или конференции.
 * @param id — Идентификатор вложения.
 * @param file — Файл для шифрования.
 * @param signal — Сигнал отмены операции.
 */
export async function sealAttachment(
  scopeId: string,
  id: string,
  file: File,
  signal?: AbortSignal,
) {
  signal?.throwIfAborted();
  const metadata: EncryptedFile = {
    id,
    key: base64(crypto.getRandomValues(new Uint8Array(32))),
    iv: base64(crypto.getRandomValues(new Uint8Array(12))),
    filename: file.name,
    mimeType: contentType(file.name, file.type),
    size: file.size,
  };
  checkEncryptedMetadata(metadata);
  const key = await crypto.subtle.importKey(
    "raw",
    bytes(metadata.key),
    "AES-GCM",
    false,
    ["encrypt"],
  );
  const data = await file.arrayBuffer();
  signal?.throwIfAborted();
  checkImage(data, metadata);
  const ciphertext = await crypto.subtle.encrypt(
    parameters(scopeId, metadata),
    key,
    data,
  );
  signal?.throwIfAborted();
  return {
    file: new File([ciphertext], opaqueName, { type: binary }),
    metadata,
  };
}

/**
 * Проверяет и расшифровывает содержимое вложения.
 *
 * @param scopeId — Идентификатор чата или конференции.
 * @param file — Метаданные вложения.
 * @param ciphertext — Зашифрованные данные.
 * @param signal — Сигнал отмены операции.
 */
export async function decryptAttachment(
  scopeId: string,
  file: EncryptedFile,
  ciphertext: Blob,
  signal?: AbortSignal,
): Promise<Blob> {
  signal?.throwIfAborted();
  checkEncryptedMetadata(file);
  if (ciphertext.size !== file.size + tagBytes) throw invalidFile();
  const key = await crypto.subtle.importKey(
    "raw",
    bytes(file.key),
    "AES-GCM",
    false,
    ["decrypt"],
  );
  const data = await ciphertext.arrayBuffer();
  signal?.throwIfAborted();
  const plaintext = await crypto.subtle.decrypt(
    parameters(scopeId, file),
    key,
    data,
  );
  signal?.throwIfAborted();
  checkImage(plaintext, file);
  return new Blob([plaintext], { type: imageType(file.filename) || binary });
}

/**
 * Сопоставляет вложения по идентификаторам и отклоняет пропуски, дубликаты и подмену записей.
 *
 * @param scopeId — Идентификатор чата или конференции.
 * @param attachments — Список вложений сообщения.
 * @param metadata — Проверенные описания исходных файлов.
 */
export function restoreFiles(
  scopeId: string,
  attachments: ChatAttachment[],
  metadata: EncryptedFile[],
): ChatAttachment[] {
  if (
    !scopeId ||
    !Array.isArray(metadata) ||
    !Array.isArray(attachments) ||
    metadata.length !== attachments.length ||
    metadata.length > 5
  )
    throw invalidFile();
  const byID = new Map<string, EncryptedFile>();
  for (const meta of metadata) {
    checkEncryptedMetadata(meta);
    byID.set(meta.id, meta);
  }
  return attachments.map((item) => {
    const meta = byID.get(item.id);
    if (
      !meta ||
      !byID.delete(item.id) ||
      (item.conversationId !== undefined && item.conversationId !== scopeId) ||
      item.filename !== opaqueName ||
      item.mimeType !== binary ||
      item.size !== meta.size + tagBytes ||
      !["ready", "attached"].includes(item.status)
    )
      throw invalidFile();
    return {
      ...item,
      filename: meta.filename,
      mimeType: meta.mimeType,
      size: meta.size,
      encryptedFile: meta,
    };
  });
}

/**
 * Скачивает зашифрованное вложение и восстанавливает исходный файл.
 *
 * @param scopeId — Идентификатор чата или конференции.
 * @param file — Метаданные вложения.
 * @param transport — Клиент для работы с сообщениями и вложениями.
 * @param signal — Сигнал отмены операции.
 */
export async function downloadEncryptedFile(
  scopeId: string,
  file: ChatAttachment,
  transport: ChatTransport,
  signal?: AbortSignal,
): Promise<Blob> {
  if (
    !file.encryptedFile ||
    file.filename !== file.encryptedFile.filename ||
    (file.conversationId !== undefined && file.conversationId !== scopeId)
  )
    throw invalidFile();
  return transport.encryptedAttachment(scopeId, file, signal);
}
