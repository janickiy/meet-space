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
  ["MeetSpace · Android", "Android"],
  ["MeetSpace · iOS", "iOS"],
]);

/**
 * Подбирает значок устройства по операционной системе.
 *
 * @param os — Название и версия операционной системы.
 */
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

/**
 * Отбрасывает строки с управляющими символами.
 *
 * @param value — Текстовые сведения клиента перед проверкой.
 */
function text(value?: string) {
  return typeof value === "string" && !/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u.test(value)
    ? value.trim()
    : "";
}

// A session created before the login metadata migration may have only a label.
// Extract display hints locally for this browser, never for another device.
/** Определяет сведения о текущем браузере и платформе. */
function thisClient() {
  const agent = globalThis.navigator?.userAgent?.slice(0, 1024) ?? "";
  /**
   * Извлекает из маркера клиента название с версией.
   *
   * @param marker — Маркер версии в строке браузера.
   * @param name — Название платформы или браузера.
   */
  const version = (marker: RegExp, name: string) => {
    const match = marker.exec(agent);
    if (!match) return "";
    const number = /^\d{1,6}(?:[._]\d{1,6}){0,4}/.exec(
      agent.slice(match.index + match[0].length),
    )?.[0];
    return number ? name + " " + number.replaceAll("_", ".") : "";
  };
  const browser =
    version(/Edg(?:iOS|A|e)?\//, "Edge") ||
    version(/YaBrowser\//, "Яндекс Браузер") ||
    version(/OP(?:R|iOS)\//, "Opera") ||
    version(/SamsungBrowser\//, "Samsung Internet") ||
    version(/Electron\//, "Electron") ||
    version(/(?:Firefox|FxiOS)\//, "Firefox") ||
    version(/Chromium\//, "Chromium") ||
    version(/(?:Chrome|CriOS)\//, "Chrome") ||
    (agent.includes("Safari/") ? version(/Version\//, "Safari") : "");
  const os =
    version(/Android /, "Android") ||
    (agent.includes("Android") && "Android") ||
    version(/iPhone OS /, "iOS") ||
    version(/CPU OS /, "iPadOS") ||
    version(/Mac OS X /, "macOS") ||
    (agent.includes("Windows") && "Windows") ||
    version(/CrOS \w+ /, "ChromeOS") ||
    (agent.includes("CrOS") && "ChromeOS") ||
    (agent.includes("Linux") && "Linux") ||
    "";
  return { os, browser };
}

/**
 * Дополняет сохранённое название совместимыми данными о версии.
 *
 * @param saved — Сохранённое название устройства или программы.
 * @param detected — Название с версией, определённой в текущем браузере.
 */
function withVersion(saved: string, detected: string) {
  return !saved || detected.startsWith(saved + " ") ? detected : saved;
}

// Never render a raw user agent in place of a normalized client field.
/**
 * Проверяет краткую подсказку клиента для отображения.
 *
 * @param value — Текстовые сведения клиента перед проверкой.
 */
function hint(value?: string) {
  const cleaned = text(value);
  return cleaned.length <= 64 && !/[()/;]/.test(cleaned) ? cleaned : "";
}

/**
 * Составляет подпись с версиями платформы и браузера.
 *
 * @param os — Название и версия операционной системы.
 * @param browser — Название и версия браузера.
 */
export function deviceVersion({
  os,
  browser,
}: {
  os: string;
  browser: string;
}) {
  const description = [os, browser].filter(Boolean).join(" · ");
  if (!description) return "Версия ОС и браузера неизвестна";
  return [os, browser].some((value) => / \d+(?:\.\d+)*$/.test(value))
    ? description
    : description + " · Версия неизвестна";
}

// Display hints only. Trust and revocation always use the device's signed ID.
/**
 * Формирует название и описание устройства для списка сеансов.
 *
 * @param device — Данные устройства.
 * @param current — Относится ли запись к текущему браузеру.
 */
export function deviceInfo(device: Device, current = false) {
  const label = text(device.label);
  const legacyOS = defaultPlatforms.get(label);
  const local = current ? thisClient() : undefined;
  const os =
    withVersion(hint(device.platform), local?.os ?? "") || legacyOS || "";
  const { title, icon } = appearance(os);
  const lastLoginAt = text(device.lastLoginAt);
  return {
    title: label && legacyOS === undefined ? label : title,
    icon,
    os,
    browser: withVersion(hint(device.browser), local?.browser ?? ""),
    ip: text(device.lastLoginIp),
    lastLoginAt: Number.isFinite(Date.parse(lastLoginAt)) ? lastLoginAt : "",
  };
}
