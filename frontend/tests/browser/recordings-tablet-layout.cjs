const assert = require("node:assert/strict");
const path = require("node:path");
const { chromium, serve } = require("../../../admin/tests/browser/harness.cjs");

/**
 * Строит постоянный UUID для тестовых записей.
 *
 * @param number — числовой суффикс идентификатора.
 */
const uuid = (number) =>
  `00000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const stamp = "2026-01-15T12:00:00Z";
const account = {
  id: uuid(1),
  displayName: "Тестовый организатор",
  email: "organizer@example.test",
  authSource: "local",
  createdAt: stamp,
  updatedAt: stamp,
};
const participant = {
  ...account,
  id: uuid(2),
  displayName: "Участник без права удаления",
  email: "participant@example.test",
};
const meeting = {
  id: uuid(10),
  ownerId: account.id,
  title: "Обзор планшетной вёрстки",
  status: "finished",
  createdAt: stamp,
  updatedAt: stamp,
  startedAt: stamp,
  finishedAt: "2026-01-15T12:03:00Z",
  participantCount: 2,
};
const mediaUrl = "/recordings/browser-test.mp4?signature=playback-fixture";
const audioUrl = "/recordings/browser-test.wav?signature=audio-fixture";
const archiveUrl = "/recordings/browser-test.zip?signature=archive-fixture";
const records = Array.from({ length: 12 }, (_, index) => ({
  uuid: uuid(100 + index),
  conferenceId: meeting.id,
  requestedBy: account.id,
  mode:
    index === 1
      ? "individual_tracks"
      : index === 2
        ? "audio_only"
        : "composite",
  status: "ready",
  createdAt: new Date(Date.parse(stamp) - index * 60_000).toISOString(),
  durationSec: 180,
  files:
    index === 1 || index === 2
      ? [
          { fileType: "final_audio", url: audioUrl },
          ...(index === 1
            ? [{ fileType: "tracks_archive", url: archiveUrl }]
            : []),
        ]
      : [{ fileType: "final_mp4", url: mediaUrl, sizeBytes: 1100 }],
}));
// Two seconds of solid-color H.264 in an MP4 container; no network or ffmpeg at test runtime.
const media = Buffer.from(
  "AAAAIGZ0eXBpc29tAAACAGlzb21pc28yYXZjMW1wNDEAAAOMbW9vdgAAAGxtdmhkAAAAAAAAAAAAAAAAAAAD6AAA" +
    "B9AAAQAAAQAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAAAAAABAAAAAAAAAAAAAAAAAABAAAAAAAAAAAAAAAAAAAAA" +
    "AAAAAAAAAAAAAAAAAAAAAgAAAtt0cmFrAAAAXHRraGQAAAADAAAAAAAAAAAAAAABAAAAAAAAB9AAAAAAAAAAAAAA" +
    "AAAAAAAAAAEAAAAAAAAAAAAAAAAAAAABAAAAAAAAAAAAAAAAAABAAAAAABAAAAAQAAAAAAAkZWR0cwAAABxlbHN0" +
    "AAAAAAAAAAEAAAfQAAAQAAABAAAAAAJTbWRpYQAAACBtZGhkAAAAAAAAAAAAAAAAAAAoAAAAUABVxAAAAAAALWhk" +
    "bHIAAAAAAAAAAHZpZGUAAAAAAAAAAAAAAABWaWRlb0hhbmRsZXIAAAAB/m1pbmYAAAAUdm1oZAAAAAEAAAAAAAAA" +
    "AAAAACRkaW5mAAAAHGRyZWYAAAAAAAAAAQAAAAx1cmwgAAAAAQAAAb5zdGJsAAAAvnN0c2QAAAAAAAAAAQAAAK5h" +
    "dmMxAAAAAAAAAAEAAAAAAAAAAAAAAAAAAAAAABAAEABIAAAASAAAAAAAAAABDExhdmMgbGlieDI2NAAAAAAAAAAA" +
    "AAAAAAAAAAAAAAAAGP//AAAANGF2Y0MBZAAK/+EAF2dkAAqs2V7ARAAAAwAEAAADACg8SJZYAQAGaOvjyyLA/fj4" +
    "AAAAABBwYXNwAAAAAQAAAAEAAAAUYnRydAAAAAAAAAJAAAAAAAAAABhzdHRzAAAAAAAAAAEAAAAKAAAIAAAAABRz" +
    "dHNzAAAAAAAAAAEAAAABAAAAYGN0dHMAAAAAAAAACgAAAAEAABAAAAAAAQAAKAAAAAABAAAQAAAAAAEAAAAAAAAA" +
    "AQAACAAAAAABAAAoAAAAAAEAABAAAAAAAQAAAAAAAAABAAAIAAAAAAEAABAAAAAAHHN0c2MAAAAAAAAAAQAAAAEA" +
    "AAAKAAAAAQAAADxzdHN6AAAAAAAAAAAAAAAKAAAAFgAAAAwAAAAMAAAADAAAAAwAAAASAAAADgAAAAwAAAAMAAAA" +
    "EgAAABRzdGNvAAAAAAAAAAEAAAO8AAAAPXVkdGEAAAA1bWV0YQAAAAAAAAAhaGRscgAAAAAAAAAAbWRpcmFwcGwA" +
    "AAAAAAAAAAAAAAAIaWxzdAAAAAhmcmVlAAAAmG1kYXQAAAASZYiEABP//urj/Mstqn81vDs/AAAACEGaJGxBL/7g" +
    "AAAACEGeQniCH6uBAAAACAGeYXRD/7OAAAAACAGeY2pD/7OBAAAADkGaaEmoQWiZTAgh//7hAAAACkGehkURLBD/" +
    "q4EAAAAIAZ6ldEP/s4EAAAAIAZ6nakP/s4AAAAAOQZqpSahBbJlMCH///uA=",
  "base64",
);
// 250 ms of silent mono PCM at 8 kHz, backed by an actual WAV header.
const audio = Buffer.alloc(44 + 4000);
audio.write("RIFF", 0);
audio.writeUInt32LE(audio.length - 8, 4);
audio.write("WAVEfmt ", 8);
audio.writeUInt32LE(16, 16);
audio.writeUInt16LE(1, 20);
audio.writeUInt16LE(1, 22);
audio.writeUInt32LE(8000, 24);
audio.writeUInt32LE(16000, 28);
audio.writeUInt16LE(2, 32);
audio.writeUInt16LE(16, 34);
audio.write("data", 36);
audio.writeUInt32LE(audio.length - 44, 40);

/**
 * Подменяет ответы списка и файлов записей и собирает статистику запросов.
 *
 * @param page — страница Playwright с тестовым клиентом.
 * @param user — профиль тестового пользователя.
 */
async function mockAPI(page, user) {
  let deleteRequests = 0;
  const recordingRequests = [];
  await page.route("**/recordings/browser-test.mp4?*", (route) =>
    route.fulfill({ contentType: "video/mp4", body: media }),
  );
  await page.route("**/recordings/browser-test.wav?*", (route) =>
    route.fulfill({ contentType: "audio/wav", body: audio }),
  );
  await page.route("**/api/v1/**", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const endpoint = url.pathname.replace("/api/v1", "");
    /**
     * Отправляет данные тестового API записей.
     *
     * @param json — данные для ответа в формате JSON.
     */
    const send = (json) => route.fulfill({ json });
    /**
     * Возвращает выбранный диапазон записей и их общее количество.
     *
     * @param items — полный список записей.
     */
    const sendPage = (items) => {
      const offset = Number(url.searchParams.get("offset") || 0);
      const limit = Number(url.searchParams.get("limit") || 10);
      return send({
        items: items.slice(offset, offset + limit),
        total: items.length,
        unreadCount: 0,
        nextCursor: null,
      });
    };
    if (endpoint === "/auth/refresh")
      return send({ accessToken: "fixture-token", expiresIn: 900, user });
    if (endpoint === "/auth/me") return send({ user });
    if (endpoint === "/auth/accounts/list") return send({ items: [user] });
    if (endpoint === "/me/conferences") return sendPage([meeting]);
    if (endpoint === `/conferences/${meeting.id}`)
      return send({ item: meeting });
    if (endpoint === `/conferences/${meeting.id}/history`)
      return send({
        item: {
          conference: meeting,
          owner: { id: account.id, displayName: account.displayName },
          durationSec: 180,
          participantCount: 2,
          participants: [account, participant].map((person) => ({
            id: uuid(person === account ? 20 : 21),
            conferenceId: meeting.id,
            userId: person.id,
            displayName: person.displayName,
            role: person === account ? "owner" : "participant",
            status: "left",
            joinedAt: stamp,
            leftAt: meeting.finishedAt,
            createdAt: stamp,
            updatedAt: stamp,
          })),
          participantsTruncated: false,
          recordings: { total: 12, ready: 12, processing: 0, failed: 0 },
          chatAvailable: true,
          chatReadOnly: true,
        },
      });
    if (endpoint === `/conferences/${meeting.id}/recordings`) {
      recordingRequests.push(url.searchParams);
      return sendPage(records);
    }
    if (endpoint.startsWith(`/conferences/${meeting.id}/recordings/`)) {
      if (request.method() === "DELETE") {
        deleteRequests++;
        return route.fulfill({
          status: 403,
          json: { message: "Fixtures are read-only" },
        });
      }
      const item = records.find(({ uuid }) => endpoint.endsWith(`/${uuid}`));
      return item ? send({ item }) : route.fulfill({ status: 404 });
    }
    if (endpoint === "/notifications/events")
      return route.fulfill({ status: 204 });
    return sendPage([]);
  });
  return {
    /** Возвращает количество запросов на удаление записей. */
    deleteRequests: () => deleteRequests,
    recordingRequests,
  };
}

/**
 * Дожидается видимости элемента и получает его координаты и размеры.
 *
 * @param locator — локатор проверяемого элемента.
 */
async function box(locator) {
  await locator.waitFor({ state: "visible" });
  const result = await locator.boundingBox();
  assert.ok(result, "Visible element must have a layout box");
  return result;
}

/**
 * Проверяет список записей и доступность действий на экране заданной ширины.
 *
 * @param page — страница Playwright с тестовым клиентом.
 * @param base — базовый адрес приложения.
 * @param width — ширина экрана в пикселях.
 * @param user — профиль тестового пользователя.
 */
async function verifyList(page, base, width, user) {
  const { deleteRequests, recordingRequests } = await mockAPI(page, user);
  await page.goto(`${base}/recordings?conference=${meeting.id}`);
  const rows = page.getByTestId("recordings-row");
  const first = rows.first();
  const footer = page.getByRole("navigation", { name: "Страницы записей" });
  await first.waitFor();
  const chooser = page.getByRole("combobox", { name: "Встреча", exact: true });
  await chooser.waitFor();
  assert.equal(await chooser.inputValue(), meeting.id);
  const removedControls = [
    page.getByRole("button", { name: "Список", exact: true }),
    page.getByRole("button", { name: "Плитка", exact: true }),
    page.getByRole("combobox", { name: "Сортировка записей" }),
    page.getByRole("combobox", { name: "Период записей" }),
  ];
  for (const control of removedControls)
    assert.equal(await control.count(), 0, "The recordings toolbar is absent");
  assert.ok(recordingRequests.length > 0);
  assert.ok(
    recordingRequests.every(
      (params) => params.get("sort") === "newest" && !params.has("from"),
    ),
    "The paged API always receives newest-first order without a date limit",
  );
  assert.equal(await rows.count(), 10);
  assert.match(
    await page.locator(".recordings-results-summary").innerText(),
    /Найдено:\s*12/u,
  );

  if (width >= 1024) {
    const cover = await box(first.locator(".recordings-thumbnail"));
    const info = await box(first.locator(".recordings-row-info"));
    const action = await box(
      first.getByRole("link", { name: "Смотреть", exact: true }),
    );
    assert.ok(
      cover.x + cover.width <= info.x && info.x < action.x,
      "Tablet rows keep preview, content, and actions in order",
    );
  }
  const [firstRow, secondRow, footerBox, lastRow] = await Promise.all([
    box(first),
    box(rows.nth(1)),
    box(footer),
    box(rows.last()),
  ]);
  assert.ok(
    Math.abs(firstRow.x - secondRow.x) <= 1 &&
      secondRow.y >= firstRow.y + firstRow.height - 1,
    "Recordings display in one vertical list rather than a grid",
  );
  assert.ok(
    footerBox.y >= lastRow.y + lastRow.height - 1,
    "Pagination stays beneath the last card",
  );

  const remove = first.getByRole("button", {
    name: `Удалить запись: ${meeting.title}`,
    exact: true,
  });
  if (user.id === account.id) {
    await remove.click();
    const confirm = page.getByRole("dialog", { name: "Удалить запись?" });
    await confirm.waitFor();
    await confirm.getByRole("button", { name: "Отмена", exact: true }).click();
    await confirm.waitFor({ state: "hidden" });
  } else {
    assert.equal(
      await remove.count(),
      0,
      "A participant cannot delete another participant’s recording",
    );
  }
  assert.equal(deleteRequests(), 0);
  return first;
}

/**
 * Проверяет переход в карточку записи и положение её элементов.
 *
 * @param page — страница Playwright с тестовым клиентом.
 * @param first — локатор первой строки списка.
 * @param width — ширина экрана в пикселях.
 */
async function verifyDetail(page, first, width) {
  const target = first.getByRole("link", {
    name: `Открыть запись: ${meeting.title}`,
  });
  assert.equal(
    await target.getAttribute("href"),
    `/recordings/${records[0].uuid}?conference=${meeting.id}`,
  );
  await target.click();
  const video = page.locator('video[aria-label="Видеозапись встречи"]');
  const sidebar = page.locator(".recording-detail-sidebar");
  const [playerBox, sidebarBox] = await Promise.all([
    box(page.locator(".recording-detail-main")),
    box(sidebar),
  ]);
  if (width >= 1024) {
    assert.ok(
      playerBox.x + playerBox.width <= sidebarBox.x &&
        Math.abs(playerBox.y - sidebarBox.y) <= 2,
      "Tablet detail places the player beside the metadata column",
    );
  } else {
    assert.ok(
      Math.abs(playerBox.x - sidebarBox.x) <= 2 &&
        playerBox.y + playerBox.height <= sidebarBox.y,
      "Phone detail stacks the metadata beneath the player",
    );
  }
  await sidebar
    .getByRole("heading", { name: "О записи", exact: true })
    .waitFor();
  await sidebar
    .getByRole("heading", { name: "Материалы", exact: true })
    .waitFor();
  await sidebar.getByText("Доступ", { exact: true }).waitFor();
  await sidebar
    .locator("dd")
    .filter({ hasText: "Участники встречи" })
    .waitFor();
  await sidebar
    .getByText(account.displayName, { exact: false })
    .first()
    .waitFor();
  const download = sidebar.getByRole("link", {
    name: "Скачать: Видеозапись",
    exact: true,
  });
  assert.equal(
    await download.getAttribute("href"),
    mediaUrl,
    "The original signed URL stays intact",
  );
  assert.notEqual(await download.getAttribute("download"), null);
  await page.waitForFunction(
    () => document.querySelector("video")?.readyState >= 1,
  );
  assert.equal(await video.evaluate((element) => element.controls), true);
  assert.equal(await video.getAttribute("src"), mediaUrl);
  const play = page.getByRole("button", { name: "Воспроизвести видеозапись" });
  await play.click();
  await play.waitFor({ state: "detached" });
  assert.equal(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
    true,
    "Detail should not overflow horizontally",
  );
}

/**
 * Проверяет карточки аудиозаписей и возврат к списку.
 *
 * @param page — страница Playwright с тестовым клиентом.
 */
async function verifyAudioDetails(page) {
  const rows = page.getByTestId("recordings-row");
  const back = page.getByRole("link", { name: "К списку записей" });
  for (const [index, action, audioLabel, downloadLabel] of [
    [1, "Материалы", "Общий аудиомикс", "Скачать: Общий аудиомикс"],
    [2, "Слушать", "Аудиозапись встречи", "Скачать: Аудиозапись"],
  ]) {
    await back.click();
    await rows
      .nth(index)
      .getByRole("link", { name: action, exact: true })
      .click();
    const audioPlayer = page.locator(`audio[aria-label="${audioLabel}"]`);
    await audioPlayer.waitFor();
    assert.equal(await audioPlayer.getAttribute("src"), audioUrl);
    assert.equal(
      await audioPlayer.evaluate((element) => element.controls),
      true,
    );
    const downloadLink = page.getByRole("link", { name: downloadLabel });
    assert.equal(await downloadLink.getAttribute("href"), audioUrl);
    const archive = page.getByRole("link", { name: "Скачать: Архив дорожек" });
    if (index === 1)
      assert.equal(await archive.getAttribute("href"), archiveUrl);
    else assert.equal(await archive.count(), 0);
  }
}

(async () => {
  const dist = process.argv[2] || path.join(__dirname, "../../dist");
  const server = await serve(dist);
  let browser;
  try {
    browser = await chromium.launch({ channel: "chrome", headless: true });
    for (const width of [1024, 1280, 390]) {
      const page = await browser.newPage({ viewport: { width, height: 900 } });
      try {
        const user = width === 1280 ? participant : account;
        const first = await verifyList(page, server.url, width, user);
        await verifyDetail(page, first, width);
        if (width === 1024) await verifyAudioDetails(page);
      } finally {
        await page.close();
      }
    }
    console.log(
      "Recordings: toolbar-free tablet list, permissions, playback, downloads and phone detail passed",
    );
  } finally {
    if (browser) await browser.close();
    await server.close();
  }
})().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
