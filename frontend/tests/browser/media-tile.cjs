const assert = require("node:assert/strict");
const { mkdtemp, rm } = require("node:fs/promises");
const { tmpdir } = require("node:os");
const path = require("node:path");
const { before, after, test } = require("node:test");
const { chromium, serve } = require("../../../admin/tests/browser/harness.cjs");

let output;
let server;
let browser;
let url;

before(async () => {
  const { build } = await import("vite");
  output = await mkdtemp(path.join(tmpdir(), "meetspace-media-tile-"));
  await build({
    root: path.resolve(__dirname, "../.."),
    configFile: false,
    logLevel: "error",
    build: {
      outDir: output,
      copyPublicDir: false,
      rolldownOptions: {
        input: path.join(__dirname, "fixtures", "media-tile.html"),
      },
    },
  });
  server = await serve(output);
  url = `${server.url}/tests/browser/fixtures/media-tile.html`;
  browser = await chromium.launch({ channel: "chrome" });
});

after(async () => {
  await browser?.close();
  await server?.close();
  if (output) await rm(output, { recursive: true, force: true });
});

for (const completePrevious of ["rejectSink", "resolveSink"]) {
  const result = completePrevious === "rejectSink" ? "failure" : "success";
  test(`stale output ${result} cannot reset the selected output`, async () => {
    const page = await browser.newPage();
    try {
      await page.goto(url, { waitUntil: "domcontentloaded" });
      await page.waitForFunction(
        () => window.mediaFixture?.sinkAttempts.length,
        { timeout: 5000 },
      );
      await page.evaluate((complete) => {
        window.mediaFixture.changeSink();
        window.mediaFixture[complete]();
      }, completePrevious);
      await page.waitForFunction(() =>
        window.mediaFixture.sinkAttempts.includes("selected"),
      );
      assert.deepEqual(
        await page.evaluate(() => ({
          attempts: window.mediaFixture.sinkAttempts,
          output: document.querySelector("video").dataset.sink,
        })),
        { attempts: ["pending", "selected"], output: "selected" },
      );
    } finally {
      await page.close();
    }
  });
}

test("direct calls keep total minutes while meetings roll over to hours", async () => {
  const page = await browser.newPage();
  try {
    await page.clock.install({ time: new Date("2026-01-01T00:59:50Z") });
    await page.clock.pauseAt(new Date("2026-01-01T00:59:59Z"));
    await page.goto(url, { waitUntil: "domcontentloaded" });
    await page.evaluate(() =>
      window.mediaFixture.showClocks("2026-01-01T00:00:00Z"),
    );
    assert.equal(await page.locator("time").textContent(), "59:59");
    assert.equal(await page.locator(".room-clock").textContent(), "00:59:59");
    await page.clock.runFor(1000);
    await page
      .getByLabel("Длительность звонка: 60:00")
      .waitFor({ timeout: 3000 });
    assert.equal(await page.locator("time").textContent(), "60:00");
    assert.equal(await page.locator(".room-clock").textContent(), "01:00:00");
    await page.evaluate(() => window.mediaFixture.showClocks(""));
    assert.equal(await page.locator("time, .room-clock").count(), 0);
  } finally {
    await page.close();
  }
});

test("successful playback clears the previous autoplay warning", async () => {
  const page = await browser.newPage();
  try {
    await page.goto(url, { waitUntil: "domcontentloaded" });
    const playButton = page.getByRole("button", {
      name: "Включить воспроизведение",
    });
    await playButton.waitFor({ timeout: 5000 });
    await page.evaluate(() => window.mediaFixture.changeStream());
    await playButton.waitFor({ state: "hidden", timeout: 1000 });
    assert.equal(await page.locator("audio").count(), 1);
  } finally {
    await page.close();
  }
});

test("conference updates preserve one active shortcut listener", async () => {
  const page = await browser.newPage();
  try {
    await page.route("**/api/**", (route) =>
      route.request().url().endsWith("/test-conference/e2ee")
        ? route.fulfill({ json: { enabled: false } })
        : route.fulfill({ status: 204 }),
    );
    await page.goto(url, { waitUntil: "domcontentloaded" });
    await page.waitForFunction(() => window.mediaFixture?.conferenceFixture);
    await page.evaluate(() => {
      window.conferenceFixture = window.mediaFixture.conferenceFixture();
    });
    await page
      .getByRole("button", { name: "Подключиться без камеры и микрофона" })
      .click();
    await page.waitForFunction(() => window.conferenceFixture.joined());
    await page.evaluate(() => window.conferenceFixture.join());
    await page.waitForFunction(() => window.conferenceFixture.listeners.added);
    assert.deepEqual(
      await page.evaluate(() => window.conferenceFixture.update()),
      {
        added: 0,
        removed: 0,
        joins: 1,
      },
    );
    await page.keyboard.press("v");
    await page.waitForFunction(
      () => window.conferenceFixture.getCaptures() === 1,
    );
    await page.getByRole("button", { name: "Включить камеру" }).waitFor();
    await page.waitForFunction(
      () => !document.querySelector('[aria-label="Включить камеру"]').disabled,
    );
    await page.evaluate(() => window.conferenceFixture.setCameraBlocked(true));
    await page.keyboard.press("v");
    assert.equal(
      await page.evaluate(() => window.conferenceFixture.getCaptures()),
      1,
    );
    const listeners = await page.evaluate(() =>
      window.conferenceFixture.unmount(),
    );
    assert.equal(listeners.added, listeners.removed);
  } finally {
    await page.close();
  }
});

test("missing media policy never sends an unprotected join", async () => {
  const page = await browser.newPage();
  try {
    await page.route("**/api/**", (route) => route.fulfill({ json: {} }));
    await page.goto(url, { waitUntil: "domcontentloaded" });
    await page.waitForFunction(() => window.mediaFixture?.conferenceFixture);
    await page.evaluate(() => {
      window.conferenceFixture = window.mediaFixture.conferenceFixture();
    });
    await page
      .getByRole("button", { name: "Подключиться без камеры и микрофона" })
      .click();
    await page.getByText(/Не удалось подтвердить ключи участников/).waitFor();
    assert.equal(
      await page.evaluate(() => window.conferenceFixture.joined()),
      false,
    );
  } finally {
    await page.close();
  }
});
