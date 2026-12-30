// Command execution is serial. No origin is ever inferred from the WebView's
// local asset URL. Both the signed transcript and local vault use this value.
export type Command = {
  type: "call";
  id: string;
  op: string;
  origin: string;
  userId: string;
  args?: Record<string, unknown>;
};
export type Active = Command & { signal: AbortSignal };
let active: Active | undefined;
/**
 * Устанавливает контекст текущего вызова либо очищает его.
 *
 * @param call — активная команда или undefined при выходе.
 */
export function enter(call?: Active) {
  active = call;
}
/** Возвращает активный вызов после проверки отмены. */
export function current() {
  if (!active) throw new Error("Нет активного запроса.");
  active.signal.throwIfAborted();
  return active;
}
/** Возвращает адрес сервера текущего вызова. */
export const serverOrigin = () => current().origin;
/**
 * Разделяет локальные хранилища по серверу и пользователю.
 *
 * @param userId — идентификатор пользователя.
 */
export const vaultScope = (userId: string) => serverOrigin() + "/" + userId;
/** Формирует название устройства по платформе мобильного клиента. */
export const defaultLabel = () =>
  /Android/i.test(navigator.userAgent)
    ? "MeetSpace · Android"
    : "MeetSpace · iOS";

type Sender = {
  /**
   * Передаёт сериализованное сообщение нативной части приложения.
   *
   * @param message — строка JSON.
   */
  postMessage(message: string): void;
};
const host = window as Window & {
  MeetSpaceNative?: Sender;
  webkit?: { messageHandlers?: { MeetSpaceNative?: Sender } };
};
const native =
  host.MeetSpaceNative ?? host.webkit?.messageHandlers?.MeetSpaceNative;
/**
 * Сериализует объект и отправляет его через интерфейс Android или iOS.
 *
 * @param message — сообщение для нативного клиента.
 */
export function post(message: object) {
  if (!native) throw new Error("Приложение недоступно.");
  native.postMessage(JSON.stringify(message));
}
