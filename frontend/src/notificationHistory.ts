import type { Notification, NotificationsPage } from "./types";

export const notificationHistoryPageSize = 10;

const demoTypes = [
  "conference.invited",
  "conference.soon",
  "recording.ready",
  "conference.rescheduled",
  "conference.cancelled",
] as const;
const demoCount = 15;
const demoUnreadCount = 10;

export function demoNotificationPage(
  userId: string,
  cursor?: string,
): NotificationsPage {
  const start = cursor ? Number(cursor) : 0;
  const end = Math.min(start + notificationHistoryPageSize, demoCount);
  const items = Array.from(
    { length: end - start },
    (_, offset): Notification => {
      const index = start + offset;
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
    nextCursor: end < demoCount ? String(end) : null,
    unreadCount: demoUnreadCount,
  };
}
