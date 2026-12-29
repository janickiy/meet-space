// Browsers isolate IndexedDB by origin. Installed clients use an app-local
// origin and supply their own runtime that scopes the vault to the server.
export const serverOrigin = () => location.origin;
export const vaultScope = (userId: string) => userId;
export function defaultLabel() {
  const agent = navigator.userAgent;
  const os = /iPhone|iPad|Android|Windows|Macintosh|Linux/.exec(agent)?.[0];
  return os ? "Браузер · " + os : "Мой браузер";
}
