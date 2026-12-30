import assert from "node:assert/strict";
import { afterEach, beforeEach, test } from "node:test";
import { api, ApiError, configureAuth } from "../src/api.ts";

const nativeFetch = globalThis.fetch;
beforeEach(() => {
  configureAuth(null, () => false);
  configureAuth("account-a-token");
});
afterEach(() => {
  globalThis.fetch = nativeFetch;
  configureAuth(null, () => false);
});

/** Завершает текущий тестовый сеанс и переключает клиент на другой аккаунт. */
function switchAccount() {
  configureAuth(null);
  configureAuth("account-b-token");
}

test("a late 204 mutation cannot report success after switching accounts", async () => {
  let resolve;
  /** Задерживает ответ на изменение данных до переключения аккаунта. */
  globalThis.fetch = () =>
    new Promise((done) => {
      resolve = done;
    });
  const pending = api.disconnectCalendar("calendar-a");
  switchAccount();
  resolve(new Response(null, { status: 204 }));
  await assert.rejects(
    pending,
    (error) => error instanceof ApiError && error.status === 409,
  );
});

test("an unchanged account still accepts an empty 204 response", async () => {
  /** Возвращает успешный ответ без тела для неизменившегося аккаунта. */
  globalThis.fetch = async () => new Response(null, { status: 204 });
  assert.equal(await api.disconnectCalendar("calendar-a"), undefined);
});

test("JSON body cancellation remains AbortError without session recovery", async () => {
  let recoveries = 0;
  configureAuth("account-a-token", () => {
    recoveries++;
    return false;
  });
  for (const status of [200, 401]) {
    /** Моделирует прерывание чтения тела ответа при разных HTTP-статусах. */
    globalThis.fetch = async () => ({
      status,
      ok: status === 200,
      /** Прерывает разбор JSON исключением AbortError. */
      json: async () => {
        throw new DOMException("Cancelled body", "AbortError");
      },
    });
    await assert.rejects(api.me(), (error) => error.name === "AbortError");
  }
  assert.equal(recoveries, 0);
});

test("invalid successful JSON still surfaces a protocol error", async () => {
  /** Возвращает HTML прокси вместо ожидаемого JSON. */
  globalThis.fetch = async () => new Response("proxy HTML", { status: 200 });
  await assert.rejects(
    api.me(),
    (error) => error instanceof ApiError && error.status === 502,
  );
});

for (const kind of ["profile", "group"]) {
  test(`late ${kind} avatar metadata is discarded when identity changes while reading the body`, async () => {
    let finishBody;
    let bodyStarted;
    const started = new Promise((resolve) => {
      bodyStarted = resolve;
    });
    /** Выдаёт заголовки успешного ответа и откладывает чтение тела. */
    globalThis.fetch = async () => ({
      ok: true,
      status: 200,
      /** Оповещает тест о начале чтения и ожидает передачи содержимого. */
      json: () =>
        new Promise((resolve) => {
          finishBody = resolve;
          bodyStarted();
        }),
    });
    const file = new File(["synthetic JPEG"], "avatar.jpg", {
      type: "image/jpeg",
    });
    const pending =
      kind === "profile"
        ? api.putProfileAvatar(file)
        : api.putGroupAvatar("group-a", file);
    await started;
    switchAccount();
    finishBody({
      status: "success",
      user: { id: "user-a" },
      item: { id: "group-a" },
    });
    await assert.rejects(pending, (error) => error.name === "AbortError");
  });
}

test("cancelled binary error bodies cannot initiate session recovery", async () => {
  let recoveries = 0;
  configureAuth("account-a-token", () => {
    recoveries++;
    return false;
  });
  /** Имитирует ответ 401 с прерванным разбором ошибки при загрузке файла. */
  globalThis.fetch = async () => ({
    ok: false,
    status: 401,
    /** Имитирует отмену чтения JSON с описанием ошибки. */
    json: async () => {
      throw new DOMException("Cancelled body", "AbortError");
    },
  });
  await assert.rejects(
    api.userAvatar("user-a"),
    (error) => error.name === "AbortError",
  );
  assert.equal(recoveries, 0);
});

test("valid avatar metadata remains available to its original account", async () => {
  const expected = { status: "success", user: { id: "user-a" } };
  /** Возвращает ожидаемые метаданные аватара. */
  globalThis.fetch = async () => Response.json(expected);
  const file = new File(["synthetic JPEG"], "avatar.jpg", {
    type: "image/jpeg",
  });
  assert.deepEqual(await api.putProfileAvatar(file), expected);
});

test("profile and group avatar uploads use the same file validation", async () => {
  const requests = [];
  /**
   * Запоминает параметры загрузки аватара и подтверждает операцию.
   *
   * @param path — путь API загрузки.
   * @param options — метод запроса и его тело.
   */
  globalThis.fetch = async (path, { method, body }) => {
    requests.push({ path, method, body });
    return Response.json({ status: "success" });
  };
  const payloads = [
    new File([], "empty.png", { type: "image/png" }),
    new File(["synthetic"], "avatar.webp", { type: "image/webp" }),
    new File([new Uint8Array(2 * 1024 * 1024 + 1)], "large.png", {
      type: "image/png",
    }),
  ];
  const accepted = new File([new Uint8Array(2 * 1024 * 1024)], "avatar.png", {
    type: "image/png",
  });
  for (const upload of [
    (file) => api.putProfileAvatar(file),
    (file) => api.putGroupAvatar("group-a", file),
  ]) {
    for (const file of payloads)
      await assert.rejects(upload(file), {
        name: "ApiError",
        status: 400,
        message: "Выберите PNG или JPEG размером до 2 МБ.",
      });
    await upload(accepted);
  }
  assert.deepEqual(requests, [
    { path: "/api/v1/auth/me/avatar", method: "PUT", body: accepted },
    {
      path: "/api/v1/conversations/group-a/avatar",
      method: "PUT",
      body: accepted,
    },
  ]);
});
