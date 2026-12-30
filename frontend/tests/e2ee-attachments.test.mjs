import { afterEach, test } from "node:test";
import assert from "node:assert/strict";
import { configureAuth, personalChatAPI } from "../src/api.ts";
import {
  decryptAttachment,
  downloadEncryptedFile,
  opaqueAttachment,
  restoreFiles,
  sealAttachment,
  validateEncryptedFile,
} from "../src/e2ee/attachments.ts";
import { localConversationMaterials } from "../src/conversationMaterials.ts";

const savedFetch = globalThis.fetch;
const savedWindow = globalThis.window;
afterEach(() => {
  configureAuth(null);
  globalThis.fetch = savedFetch;
  globalThis.window = savedWindow;
});

const scope = crypto.randomUUID();
const id = crypto.randomUUID();
const text = "Конфиденциальный документ";
const source = new File([text], "Список.txt", { type: "text/plain" });
const record = {
  id,
  conversationId: scope,
  status: "attached",
  ...opaqueAttachment(source.size),
};

test("each upload has a fresh file key and IV, and hides private metadata", async () => {
  const first = await sealAttachment(scope, id, source);
  const second = await sealAttachment(scope, id, source);
  assert.notEqual(first.metadata.key, second.metadata.key);
  assert.notEqual(first.metadata.iv, second.metadata.iv);
  assert.equal(first.file.name, "encrypted.bin");
  assert.equal(first.file.type, "application/octet-stream");
  assert.equal(first.file.size, source.size + 16);
  assert.equal((await first.file.text()).includes(text), false);
  assert.deepEqual(opaqueAttachment(source.size), {
    filename: first.file.name,
    mimeType: first.file.type,
    size: first.file.size,
  });
  const [restored] = restoreFiles(scope, [record], [first.metadata]);
  assert.equal(restored.filename, source.name);
  assert.equal(restored.size, source.size);
  assert.equal(restored.mimeType, source.type);
  const result = await decryptAttachment(
    scope,
    restored.encryptedFile,
    first.file,
  );
  assert.equal(await result.text(), text);
  assert.equal(result.type, "application/octet-stream");
});

test("authentication binds scope, attachment ID, name, size, MIME, key and IV", async () => {
  const { metadata, file } = await sealAttachment(scope, id, source);
  /**
   * Генерирует случайную строку Base64 для тестовых данных.
   *
   * @param size — число случайных байтов до кодирования.
   */
  const random = (size) =>
    Buffer.from(crypto.getRandomValues(new Uint8Array(size))).toString(
      "base64",
    );
  for (const override of [
    { filename: "other.txt" },
    { id: crypto.randomUUID() },
    { size: source.size - 1 },
    { mimeType: "text/csv" },
    { key: random(32) },
    { iv: random(12) },
  ])
    await assert.rejects(
      decryptAttachment(scope, { ...metadata, ...override }, file),
    );
  await assert.rejects(decryptAttachment(crypto.randomUUID(), metadata, file));
  const changed = new Uint8Array(await file.arrayBuffer());
  changed[0] ^= 1;
  await assert.rejects(decryptAttachment(scope, metadata, new Blob([changed])));
  await assert.rejects(decryptAttachment(scope, metadata, file.slice(1)));
  await assert.rejects(
    decryptAttachment(scope, metadata, file, AbortSignal.abort()),
    { name: "AbortError" },
  );
});

test("reject malformed metadata, substituted records, unsupported names and active images", async () => {
  const { metadata } = await sealAttachment(scope, id, source);
  for (const override of [
    { id: crypto.randomUUID() },
    { filename: "abc.bin" },
    { mimeType: "text/plain" },
    { size: record.size - 1 },
    { conversationId: crypto.randomUUID() },
    { status: "pending" },
  ])
    assert.throws(() =>
      restoreFiles(scope, [{ ...record, ...override }], [metadata]),
    );
  for (const override of [
    { key: "" },
    { iv: "" },
    { size: 1.5 },
    { mimeType: "image/svg+xml" },
  ])
    assert.throws(() =>
      restoreFiles(scope, [record], [{ ...metadata, ...override }]),
    );
  assert.throws(() => restoreFiles(scope, [record], []));
  assert.throws(() =>
    restoreFiles(scope, [record, record], [metadata, metadata]),
  );
  for (const name of [
    "bad.exe",
    "../notes.txt",
    "a\\b.txt",
    "a\u202eb.txt",
    "web.svg",
    "x".repeat(181) + ".txt",
  ])
    assert.ok(validateEncryptedFile({ name, size: 1 }));
  assert.ok(validateEncryptedFile({ name: "x.txt", size: 1025 }, 1024));
  assert.equal(
    validateEncryptedFile({ name: "x.txt", size: 1024 }, 1024),
    null,
  );
  await assert.rejects(
    sealAttachment(
      scope,
      id,
      new File(["<svg></svg>"], "file.jpg", { type: "image/svg+xml" }),
    ),
  );
});

test("group previews and downloads use authenticated content and enforce ciphertext size", async () => {
  const image = new File(
    [
      Buffer.from(
        "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZsAAAAASUVORK5CYII=",
        "base64",
      ),
    ],
    "image.png",
  );
  const { metadata, file } = await sealAttachment(scope, id, image);
  const [restored] = restoreFiles(
    scope,
    [{ ...record, size: file.size }],
    [metadata],
  );
  configureAuth("test-token");
  /**
   * Проверяет авторизацию чтения вложения и возвращает зашифрованное изображение.
   *
   * @param url — адрес перехваченного запроса.
   * @param options — параметры запроса fetch.
   */
  globalThis.fetch = async (url, options) => {
    assert.equal(
      url,
      `/api/v1/conversations/${scope}/attachments/${id}/content`,
    );
    assert.equal(options.headers.get("Authorization"), "Bearer test-token");
    return new Response(file);
  };
  const preview = await personalChatAPI.attachmentPreview(
    scope,
    restored,
    true,
    new AbortController().signal,
  );
  const result = await downloadEncryptedFile(scope, restored, personalChatAPI);
  assert.equal(preview.type, "image/png");
  assert.deepEqual(await preview.arrayBuffer(), await image.arrayBuffer());
  assert.deepEqual(await result.arrayBuffer(), await image.arrayBuffer());
  /** Возвращает вложение с лишним байтом для проверки контроля размера. */
  globalThis.fetch = async () => new Response(new Blob([file, "x"]));
  await assert.rejects(
    downloadEncryptedFile(scope, restored, personalChatAPI),
    { status: 413 },
  );
});

test("direct ciphertext uses authenticated API and never passes keys to the server", async () => {
  const { metadata, file } = await sealAttachment(scope, id, source);
  const [restored] = restoreFiles(scope, [record], [metadata]);
  configureAuth("test-token");
  /**
   * Сверяет адрес и заголовки запроса зашифрованного файла без передачи ключей.
   *
   * @param url — адрес перехваченного запроса.
   * @param options — параметры запроса fetch.
   */
  globalThis.fetch = async (url, options) => {
    assert.equal(
      url,
      `/api/v1/conversations/${scope}/attachments/${id}/content`,
    );
    assert.equal(options.body, undefined);
    assert.equal(options.headers.get("Authorization"), "Bearer test-token");
    return new Response(file);
  };
  const result = await downloadEncryptedFile(scope, restored, personalChatAPI);
  assert.equal(await result.text(), text);
  /** Подставляет постороннюю ссылку вместо содержимого зашифрованного файла. */
  globalThis.fetch = async () =>
    Response.json({ url: "https://other.invalid/file" });
  await assert.rejects(downloadEncryptedFile(scope, restored, personalChatAPI));
});

test("local material tabs respect visibility and hide credentials and unsupported links", () => {
  const image = { ...record, mimeType: "image/png" };
  const file = { ...record, mimeType: "text/plain" };
  const message = {
    text: "https://example.com/doc! https://user:pw@example.com/ javascript:fake",
    sequence: "1",
    attachments: [image, file],
  };
  const messages = [
    message,
    { ...message, deletedAt: "now" },
    { ...message, e2eeLocked: true },
  ];
  assert.deepEqual(localConversationMaterials(messages, "media"), [
    { message, attachment: image },
  ]);
  assert.deepEqual(localConversationMaterials(messages, "file"), [
    { message, attachment: file },
  ]);
  assert.deepEqual(localConversationMaterials(messages, "link"), [
    { message, url: "https://example.com/doc" },
  ]);
});
