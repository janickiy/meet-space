import assert from "node:assert/strict";
import { test } from "node:test";
import { deviceInfo } from "../src/e2ee/deviceInfo.ts";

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
