import type { Conference, Notification } from "./types";

export const PAST_CONFERENCES_PATH = "/conferences?view=past";

/**
 * Кодирует идентификатор как один сегмент пути и добавляет непустую строку запроса.
 *
 * @param section — Раздел рабочего пространства.
 * @param id — Идентификатор объекта или null для перехода к списку.
 * @param params — Параметры открываемого экрана.
 */
function workspaceLink(
  section: "personal" | "meetings" | "conferences",
  id: string | null,
  params?: URLSearchParams,
): string {
  const path =
    id === null ? `/${section}` : `/${section}/${encodeURIComponent(id)}`;
  return params?.size ? `${path}?${params}` : path;
}

/**
 * Завершённые совещания отображаются в списке «Прошлые», а открытые совещания сохраняют ссылку на комнату.
 *
 * @param conference — Данные выбранной встречи.
 */
export function conferenceLink(
  conference: Pick<Conference, "id" | "status">,
): string {
  return ["finished", "cancelled"].includes(conference.status)
    ? PAST_CONFERENCES_PATH
    : workspaceLink("meetings", conference.id);
}

/**
 * Возвращает переписку или её информационный экран с сохранением фильтров списка.
 *
 * @param id — Идентификатор переписки.
 * @param search — Строка параметров текущего адреса.
 * @param info — Открыть ли экран сведений о переписке.
 * @param profileId — Идентификатор открытого профиля.
 */
export function personalInfoLink(
  id: string,
  search = "",
  info = false,
  profileId?: string,
) {
  const params = new URLSearchParams(search);
  params.delete("view");
  params.delete("profile");
  if (info) params.set("view", "info");
  if (info && profileId) params.set("profile", profileId);
  return workspaceLink("personal", id || null, params);
}

/**
 * Открывает нужный материал по уведомлению, не выдавая дополнительных прав.
 * @args notification — личное уведомление со ссылочными идентификаторами.
 * @return Безопасный внутренний маршрут.
 */
export function notificationLink(notification: Notification): string {
  const { type, payload } = notification;
  const { conversationId, conferenceId, messageId } = payload;
  if (type === "chat.message") {
    if (!conversationId && !conferenceId) return "/notifications";
    const params = new URLSearchParams();
    if (!conversationId) params.set("chat", "1");
    if (messageId) params.set("message", messageId);
    return conversationId
      ? workspaceLink("personal", conversationId, params)
      : workspaceLink("meetings", conferenceId, params);
  }
  if (!conferenceId) return "/notifications";
  if (
    payload.recordingId ||
    ["conference.finished", "conference.cancelled"].includes(type)
  )
    return PAST_CONFERENCES_PATH;
  return workspaceLink("conferences", conferenceId);
}
