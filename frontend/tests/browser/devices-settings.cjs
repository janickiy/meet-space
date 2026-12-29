const assert = require("node:assert/strict");
const { randomUUID } = require("node:crypto");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, serve } = require("../../../admin/tests/browser/harness.cjs");
const { fixture } = require("./fixtures/e2ee.cjs");

test("Encryption and linked devices have separate, responsive settings", async (t) => {
  const server = await serve(path.join(__dirname, "../../dist"));
  t.after(() => server.close());
  const browser = await chromium.launch({ channel: "chrome", headless: true });
  t.after(() => browser.close());
  const page = await browser.newPage({
    serviceWorkers: "block",
    timezoneId: "Europe/Moscow",
    viewport: { width: 1330, height: 900 },
  });
  page.setDefaultTimeout(7500);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const stamp = "2026-12-29T11:24:00Z";
  const user = {
    id: randomUUID(),
    displayName: "Анна",
    email: "anna@example.test",
    authSource: "local",
    createdAt: stamp,
    updatedAt: stamp,
  };
  const api = fixture([user.id], randomUUID());
  const phone = randomUUID();
  let revocations = 0;
  let signIns = 0;
  let associated = false;
  const revoked = new Set();
  await page.routeWebSocket(/\/api\/v1\/ws\?ticket=/, () => {});
  await page.route("**/api/v1/**", async (route) => {
    const req = route.request();
    const endpoint = new URL(req.url()).pathname.slice("/api/v1".length);
    const send = (json) => route.fulfill({ json });
    if (endpoint === "/auth/refresh")
      return send({
        user,
        accessToken: user.id,
        expiresIn: 900,
        tokenType: "Bearer",
      });
    if (endpoint === "/auth/me") return send({ user });
    if (endpoint === "/ws-ticket")
      return send({ ticket: randomUUID(), expiresAt: stamp });
    if (endpoint === "/calls/active") return send({ item: null });
    if (endpoint === "/notifications/events")
      return route.fulfill({ status: 204 });
    if (endpoint === "/e2ee/devices/" + phone + "/revoke") {
      assert.ok(req.postDataJSON().signature);
      revocations++;
      revoked.add(phone);
      return route.fulfill({ status: 204 });
    }
    const current = api.devices.get(user.id)[0];
    if (endpoint === "/e2ee/devices" && req.method() === "POST") {
      const result = api.respond(req, user.id);
      const devices = api.devices.get(user.id);
      const addDevice = (data) =>
        devices.push({ ...devices[0], deviceId: randomUUID(), ...data });
      addDevice({ label: "Домашний компьютер" });
      addDevice({
        label: "Браузер · iPhone",
        deviceId: phone,
        browser: "Safari 18.4",
        platform: "iOS 18.4",
        lastLoginIp: "2001:db8:abcd:5678:1234:abcd:5678:1234",
        lastLoginAt: "2026-12-29T12:06:00Z",
      });
      addDevice({ label: "Удалённое устройство", revokedAt: stamp });
      return send(result);
    }
    if (
      current &&
      endpoint === "/e2ee/devices/" + current.deviceId + "/login"
    ) {
      assert.deepEqual(Object.keys(req.postDataJSON()), ["signature"]);
      assert.ok(req.postDataJSON().signature);
      signIns++;
      associated = true;
    }
    if (endpoint === "/e2ee/devices" || endpoint.endsWith("/login")) {
      const directory = api.respond(
        {
          method: () => "GET",
          url: () => server.url + "/api/v1/e2ee/devices",
          headers: () => req.headers(),
          postData: () => null,
        },
        user.id,
      );
      if (!associated)
        directory.loginChallenge = Buffer.alloc(32, 1).toString("base64");
      if (current && associated)
        Object.assign(directory.devices[0], {
          browser: "Chrome 133.0",
          platform: "macOS 14.4",
          label: "Браузер · Macintosh",
          lastLoginIp: "192.0.2.19",
          lastLoginAt: stamp,
        });
      for (const device of directory.devices)
        if (revoked.has(device.deviceId)) device.revokedAt = stamp;
      return send(directory);
    }
    return send({ items: [], nextCursor: null, unreadCount: 0 });
  });
  const panel = page.getByRole("tabpanel");
  async function checkLayout(name) {
    await page.evaluate(() => document.fonts.ready);
    if (process.env.MS_TEST_SHOTS)
      await page
        .locator(".account-settings-modal")
        .screenshot({
          path: path.join(
            process.env.MS_TEST_SHOTS,
            "meetspace-" + name + ".png",
          ),
        });
    assert.ok(
      await panel.evaluate((el) =>
        [
          el,
          ...el.querySelectorAll(
            ".encryption-panel, .linked-device, .security-row",
          ),
        ].every((e) => e.scrollWidth <= e.clientWidth + 1),
      ),
    );
  }
  const settings =
    server.url.replace("127.0.0.1", "localhost") + "/app/settings";
  await page.goto(settings + "#encryption");
  const pair = panel.getByText("Подключить устройство по QR-коду", {
    exact: true,
  });
  await pair.waitFor();
  await panel.getByText("Автокопирование выключено").waitFor();
  await panel.getByText("Этот браузер подключён").click();
  await checkLayout("privacy");
  assert.doesNotMatch(
    await panel.innerText(),
    /Мои устройства|Резервные копии · вручную/,
  );
  await pair.click();
  await panel.getByRole("button", { name: "Показать приглашение" }).click();
  await panel.locator(".pairing-qr").waitFor();
  assert.equal(await panel.locator('input[type="file"], video').count(), 0);
  assert.doesNotMatch(
    await panel.innerText(),
    /Сканировать (QR-)?код|Загрузить .*код/,
  );
  await page.getByRole("tab", { name: "Мои устройства" }).click();
  const devices = panel.getByRole("listitem");
  await panel.getByText("Подключено 3 из 5").waitFor();
  assert.equal(await devices.count(), 3);
  assert.match(await devices.nth(0).innerText(), /Это устройство/);
  assert.match(await devices.nth(0).innerText(), /macOS 14.4 · Chrome 133.0/);
  assert.match(await devices.nth(0).innerText(), /192\.0\.2\.19/);
  assert.match(await devices.nth(0).locator("time").innerText(), /14:24/);
  assert.match(await devices.nth(1).innerText(), /iPhone/);
  assert.match(await devices.nth(2).innerText(), /Нет данных/);
  assert.equal(signIns, 1);
  await checkLayout("devices");
  await page.setViewportSize({ width: 375, height: 812 });
  // Switching tabs doesn't change the underlying URL. Reload the original deep link,
  // then change only the hash, like a phone camera opening the existing tab.
  await page.reload();
  await pair.waitFor();
  await page.goto(settings + "#devices");
  await panel.getByText("Подключено 3 из 5").waitFor();
  await panel.getByText("Подключено 3 из 5").click();
  await checkLayout("devices-mobile");
  await panel
    .getByRole("button", { name: "Подключить устройство", exact: true })
    .click();
  await panel.getByRole("button", { name: "Показать приглашение" }).waitFor();
  await pair.click();
  await panel.getByText("Автокопирование выключено").waitFor();
  await panel.getByText("Этот браузер подключён").click();
  await checkLayout("privacy-mobile");
  await page.setViewportSize({ width: 320, height: 680 });
  await page.evaluate(() => {
    document.documentElement.dataset.theme = "dark";
    document.documentElement.style.setProperty("--text-scale", "1.15");
  });
  await checkLayout("privacy-small");
  await panel.getByRole("button", { name: "Все настройки" }).click();
  await page.getByRole("tab", { name: "Мои устройства" }).click();
  const disconnect = panel.getByRole("button", {
    name: /Отозвать доступ.*iPhone/,
  });
  await disconnect.waitFor();
  await checkLayout("devices-small");
  page.once("dialog", (dialog) => dialog.dismiss());
  await disconnect.click();
  assert.equal(revocations, 0);
  page.once("dialog", (dialog) => dialog.accept());
  await disconnect.click();
  await panel.getByText("Подключено 2 из 5").waitFor();
  assert.equal(revocations, 1);
  assert.equal(signIns, 1);
  assert.deepEqual(errors, []);
});
