import type { Items, Notification } from "./types";

const demoTypes = [
  "conference.invited",
  "conference.soon",
  "recording.ready",
  "conference.rescheduled",
  "conference.cancelled",
] as const;
const demoCount = 15;
const demoUnreadCount = 10;

/**
 * Формирует страницу демонстрационных уведомлений пользователя.
 *
 * @param userId — Идентификатор пользователя.
 * @param offset — Число пропускаемых элементов.
 * @param limit — Максимальное число элементов страницы.
 */
export function demoNotificationPage(
  userId: string,
  offset: number,
  limit: number,
): Items<Notification> & { total: number; unreadCount: number } {
  const end = Math.min(offset + limit, demoCount);
  const items = Array.from(
    { length: Math.max(0, end - offset) },
    (_, indexOnPage): Notification => {
      const index = offset + indexOnPage;
      const createdAt = new Date(
        Date.UTC(2026, 10, 29, 12, -index * 5),
      ).toISOString();
      return {
        id: `demo-notification-${index + 1}`,
        userId,
        type: demoTypes[index % demoTypes.length],
        version: 1,
        payload: { conferenceId: "" },
        createdAt,
        readAt: index < demoUnreadCount ? null : createdAt,
      };
    },
  );

  return {
    status: "ok",
    items,
    total: demoCount,
    unreadCount: demoUnreadCount,
  };
}
