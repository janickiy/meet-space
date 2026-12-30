// Browsers isolate IndexedDB by origin. Installed clients use an app-local
// origin and supply their own runtime that scopes the vault to the server.
/** Возвращает адрес сервера текущего клиента. */
export const serverOrigin = () => location.origin;
/**
 * Строит область локального хранилища для сервера и аккаунта.
 *
 * @param userId — Идентификатор пользователя.
 */
export const vaultScope = (userId: string) => userId;
/** Предлагает название текущего устройства. */
export function defaultLabel() {
  const agent = navigator.userAgent;
  const os = /iPhone|iPad|Android|Windows|Macintosh|Linux/.exec(agent)?.[0];
  return os ? "Браузер · " + os : "Мой браузер";
}
