import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import {
  DEFAULT_AVATAR_CROP,
  avatarCropBounds,
  avatarSourceError,
  encodeAvatar,
  prepareAvatar,
} from "../src/avatarImage.ts";

const bitmap = globalThis.createImageBitmap;
const documentValue = globalThis.document;
afterEach(() => {
  if (bitmap === undefined) delete globalThis.createImageBitmap;
  else globalThis.createImageBitmap = bitmap;
  if (documentValue === undefined) delete globalThis.document;
  else globalThis.document = documentValue;
});

test("avatar source allows photos but excludes active and oversized formats", () => {
  for (const type of ["image/png", "image/jpeg", "image/webp"])
    assert.equal(avatarSourceError({ size: 1024, type }), undefined);
  for (const file of [
    { size: 0, type: "image/png" },
    { size: 11 * 1024 * 1024, type: "image/png" },
    { size: 100, type: "image/svg+xml" },
    { size: 100, type: "image/gif" },
  ])
    assert.equal(typeof avatarSourceError(file), "string");
});

test("avatar preparation closes late decoded images after cancellation", async () => {
  const controller = new AbortController();
  let close = 0;
  /** Прерывает операцию во время декодирования и возвращает тестовый растр. */
  globalThis.createImageBitmap = async () => {
    controller.abort();
    return {
      /** Учитывает освобождение растра после отмены операции. */
      close() {
        close++;
      },
    };
  };
  await assert.rejects(
    prepareAvatar(
      new File(["synthetic"], "photo.png", { type: "image/png" }),
      controller.signal,
    ),
    { name: "AbortError" },
  );
  assert.equal(close, 1);
});

test("avatar preparation crops phone photos to a small metadata-free JPEG", async () => {
  let closed = 0;
  let args;
  /** Возвращает крупный растр для проверки уменьшения аватара. */
  globalThis.createImageBitmap = async () => ({
    width: 4000,
    height: 3000,
    /** Подсчитывает вызовы освобождения исходного изображения. */
    close() {
      closed++;
    },
  });
  const canvas = {
    width: 0,
    height: 0,
    /** Создаёт контекст холста для проверки координат кадрирования. */
    getContext: () => ({
      /** Имитирует заливку фона аватара. */
      fillRect() {},
      /**
       * Запоминает аргументы отрисовки для проверки масштаба и границ.
       *
       * @param values — изображение и координаты исходного и целевого прямоугольников.
       */
      drawImage(...values) {
        args = values;
      },
    }),
    /**
     * Возвращает тестовый Blob с заданным форматом изображения.
     *
     * @param callback — обработчик результата кодирования.
     * @param type — запрошенный MIME-тип.
     */
    toBlob(callback, type) {
      callback(new Blob(["synthetic-jpeg"], { type }));
    },
  };
  globalThis.document = {
    /** Возвращает тестовый холст для подготовки аватара. */
    createElement: () => canvas,
  };
  const file = await prepareAvatar(
    new File(["synthetic"], "photo.png", { type: "image/png" }),
    new AbortController().signal,
  );
  assert.equal(canvas.width, 512);
  assert.equal(canvas.height, 512);
  assert.deepEqual(args.slice(1), [500, 0, 3000, 3000, 0, 0, 512, 512]);
  assert.equal(file.type, "image/jpeg");
  assert.equal(closed, 1);
});

test("profile avatar crop moves the photo and stays inside both source dimensions", () => {
  assert.deepEqual(avatarCropBounds(800, 1200, DEFAULT_AVATAR_CROP), {
    x: 0,
    y: 200,
    size: 800,
  });
  assert.deepEqual(
    avatarCropBounds(800, 1200, { zoom: 200, x: 100, y: -100 }),
    {
      x: 0,
      y: 800,
      size: 400,
    },
  );
  assert.deepEqual(
    avatarCropBounds(800, 1200, { zoom: 200, x: -120, y: 120 }),
    {
      x: 400,
      y: 0,
      size: 400,
    },
  );
});

test("profile avatar export draws the selected crop and keeps the editor bitmap open", async () => {
  const image = {
    width: 1200,
    height: 900,
    /** Завершает тест с ошибкой при преждевременном освобождении растра редактора. */
    close() {
      assert.fail("The editor still owns this bitmap");
    },
  };
  let drawn;
  globalThis.document = {
    /** Подменяет создание холста при экспорте из редактора аватара. */
    createElement: () => ({
      /** Создаёт тестовый контекст рисования для проверки экспорта. */
      getContext: () => ({
        /** Имитирует заливку фона перед отрисовкой аватара. */
        fillRect() {},
        /**
         * Сохраняет параметры рисования для сравнения с выбранной областью.
         *
         * @param args — растр и координаты прямоугольников при кадрировании.
         */
        drawImage(...args) {
          drawn = args;
        },
      }),
      /**
       * Вызывает обработчик с тестовым изображением после экспорта.
       *
       * @param callback — обработчик готового файла.
       * @param type — запрошенный MIME-тип.
       */
      toBlob(callback, type) {
        callback(new Blob(["synthetic-jpeg"], { type }));
      },
    }),
  };
  const file = await encodeAvatar(
    image,
    { zoom: 300, x: 50, y: -100 },
    new AbortController().signal,
  );
  assert.deepEqual(drawn, [image, 225, 600, 300, 300, 0, 0, 300, 300]);
  assert.equal(file.type, "image/jpeg");
});
