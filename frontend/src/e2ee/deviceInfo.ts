import type { Device } from "./devices";

type DeviceIcon = "phone" | "tablet" | "laptop" | "desktop" | "browser";

// Older registrations only have the label assigned by defaultLabel().
const defaultPlatforms = new Map([
  ["Мой браузер", ""],
  ["Браузер · iPhone", "iOS"],
  ["Браузер · iPad", "iPadOS"],
  ["Браузер · Android", "Android"],
  ["Браузер · Windows", "Windows"],
  ["Браузер · Macintosh", "macOS"],
  ["Браузер · Linux", "Linux"],
]);

function appearance(os: string): { title: string; icon: DeviceIcon } {
  switch (os.split(" ", 1)[0]) {
    case "iOS":
      return { title: "iPhone", icon: "phone" };
    case "iPadOS":
      return { title: "iPad", icon: "tablet" };
    case "Android":
      return { title: "Мобильное устройство", icon: "phone" };
    case "macOS":
      return { title: "Mac", icon: "laptop" };
    case "ChromeOS":
      return { title: "Chromebook", icon: "laptop" };
    case "Linux":
    case "Windows":
      return { title: "Компьютер", icon: "desktop" };
    default:
      return { title: "Браузер", icon: "browser" };
  }
}

function text(value?: string) {
  return typeof value === "string" && !/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u.test(value)
    ? value.trim()
    : "";
}

// Display hints only. Trust and revocation always use the device's signed ID.
export function deviceInfo(device: Device) {
  const label = text(device.label);
  const legacyOS = defaultPlatforms.get(label);
  const os = text(device.platform) || legacyOS || "";
  const { title, icon } = appearance(os);
  const lastLoginAt = text(device.lastLoginAt);
  return {
    title: label && legacyOS === undefined ? label : title,
    icon,
    os,
    browser: text(device.browser),
    ip: text(device.lastLoginIp),
    lastLoginAt: Number.isFinite(Date.parse(lastLoginAt)) ? lastLoginAt : "",
  };
}
