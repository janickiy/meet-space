import assert from "node:assert/strict";
import { test } from "node:test";
import { deviceInfo, deviceVersion } from "../src/e2ee/deviceInfo.ts";

test("the authenticated device's client and time take precedence over a legacy label", () => {
  const lastLoginAt = "2026-12-29T11:22:33+03:00";
  assert.deepEqual(
    deviceInfo({
      label: "Браузер · Macintosh",
      platform: "iPadOS 18.2",
      browser: "Safari 18.2.1",
      lastLoginIp: "2001:db8::1",
      lastLoginAt,
    }),
    {
      title: "iPad",
      icon: "tablet",
      os: "iPadOS 18.2",
      browser: "Safari 18.2.1",
      ip: "2001:db8::1",
      lastLoginAt,
    },
  );
});

test("user-defined names survive client version and platform detection", () => {
  for (const [platform, icon] of [
    ["iOS 18.1", "phone"],
    ["Android 15", "phone"],
    ["macOS 14.4", "laptop"],
    ["ChromeOS", "laptop"],
    ["Windows 10", "desktop"],
    ["Linux", "desktop"],
    [undefined, "browser"],
  ]) {
    const info = deviceInfo({
      label: " Рабочий ",
      platform,
      browser: "Chrome 133.0.0.0",
      lastLoginIp: "192.0.2.1",
    });
    assert.equal(info.title, "Рабочий");
    assert.equal(info.icon, icon);
    assert.equal(info.browser, "Chrome 133.0.0.0");
    assert.equal(info.ip, "192.0.2.1");
    assert.equal(info.lastLoginAt, "");
  }
});

test("older devices show available hints without inventing a version or login", () => {
  assert.deepEqual(deviceInfo({ label: "Браузер · Macintosh" }), {
    title: "Mac",
    icon: "laptop",
    os: "macOS",
    browser: "",
    ip: "",
    lastLoginAt: "",
  });
  assert.deepEqual(
    deviceInfo({
      label: "Изменено\u202e",
      browser: "Chrome\n129",
      platform: null,
      lastLoginAt: "invalid",
      lastLoginIp: null,
      userAgent: "Mozilla/5.0 (Windows NT 10.0)",
    }),
    {
      title: "Браузер",
      icon: "browser",
      os: "",
      browser: "",
      ip: "",
      lastLoginAt: "",
    },
  );
});

test("only the current device can use the local browser to complete an old login", (t) => {
  t.mock.getter(globalThis, "navigator", () => ({
    userAgent:
      "Mozilla/5.0 (Windows NT 10.0; Win64) Chrome/133.0.0.0 Safari/537.36 Edg/133.0.3.4 private-text",
  }));
  const legacy = { label: "Браузер · Windows" };
  const current = deviceInfo(legacy, true);
  assert.equal(deviceVersion(current), "Windows · Edge 133.0.3.4");
  assert.equal(current.ip, "");
  assert.equal(current.lastLoginAt, "");
  assert.equal(
    deviceVersion(deviceInfo(legacy)),
    "Windows · Версия неизвестна",
  );
  assert.equal(
    deviceVersion(
      deviceInfo({ platform: "Windows", browser: "Edge 131.0" }, true),
    ),
    "Windows · Edge 131.0",
  );
});

test("OS and browser names without versions are enriched only from matching products", (t) => {
  t.mock.getter(globalThis, "navigator", () => ({
    userAgent:
      "Mozilla/5.0 (iPhone; CPU iPhone OS 18_4_1 like Mac OS X) Version/18.4 Mobile/15E148 Safari/604.1",
  }));
  assert.equal(
    deviceVersion(deviceInfo({ platform: "iOS", browser: "Safari" }, true)),
    "iOS 18.4.1 · Safari 18.4",
  );
  assert.equal(
    deviceVersion(deviceInfo({ platform: "Linux", browser: "Firefox" }, true)),
    "Linux · Firefox · Версия неизвестна",
  );
});

test("remote devices show recorded versions or a clear fallback, never raw user agents", () => {
  assert.equal(
    deviceVersion(
      deviceInfo({ label: "MeetSpace · Android", platform: "Android 16" }),
    ),
    "Android 16",
  );
  assert.equal(
    deviceVersion(deviceInfo({ label: "MeetSpace · iOS" })),
    "iOS · Версия неизвестна",
  );
  assert.equal(
    deviceVersion(deviceInfo({ browser: "Mozilla/5.0 (Windows NT 10.0)" })),
    "Версия ОС и браузера неизвестна",
  );
});

test("legacy Linux browser labels do not hide the current Android or ChromeOS version", (t) => {
  let userAgent = "Mozilla/5.0 (Linux; Android 15) Chrome/133.0.0.0 Mobile";
  t.mock.getter(globalThis, "navigator", () => ({ userAgent }));
  const legacy = { label: "Браузер · Linux" };
  assert.equal(
    deviceVersion(deviceInfo(legacy, true)),
    "Android 15 · Chrome 133.0.0.0",
  );
  userAgent = "Mozilla/5.0 (X11; CrOS x86_64 16151.44.0) Chrome/130.0.0.0";
  assert.equal(
    deviceVersion(deviceInfo(legacy, true)),
    "ChromeOS 16151.44.0 · Chrome 130.0.0.0",
  );
});
