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
export function enter(call?: Active) {
  active = call;
}
export function current() {
  if (!active) throw new Error("Нет активного запроса.");
  active.signal.throwIfAborted();
  return active;
}
export const serverOrigin = () => current().origin;
export const vaultScope = (userId: string) => serverOrigin() + "/" + userId;
export const defaultLabel = () =>
  /Android/i.test(navigator.userAgent)
    ? "MeetSpace · Android"
    : "MeetSpace · iOS";

type Sender = { postMessage(message: string): void };
const host = window as Window & {
  MeetSpaceNative?: Sender;
  webkit?: { messageHandlers?: { MeetSpaceNative?: Sender } };
};
const native =
  host.MeetSpaceNative ?? host.webkit?.messageHandlers?.MeetSpaceNative;
export function post(message: object) {
  if (!native) throw new Error("Приложение недоступно.");
  native.postMessage(JSON.stringify(message));
}
