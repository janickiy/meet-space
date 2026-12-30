import type { InfiniteData, QueryClient } from "@tanstack/react-query";
import type {
  FolderPage,
  Item,
  PersonalConversation,
  PersonalPage,
} from "./types";

/**
 * Применяет настройку уведомлений, сохраняя актуальные данные о диалоге.
 *
 * @param client — Клиент кэша запросов текущей сессии.
 * @param id — Идентификатор переписки.
 * @param userId — Идентификатор пользователя.
 * @param type — Тип переписки.
 * @param enabled — Требуемое состояние уведомлений переписки.
 * @param cancelPendingReads — Нужно ли отменить запросы списков, папок и сведений о переписке.
 */
export function observeConversationNotifications(
  client: QueryClient,
  id: string,
  userId: string,
  type: PersonalConversation["type"],
  enabled: boolean,
  cancelPendingReads = false,
) {
  // Подтверждённое изменение настроек группы отменяет более ранние чтения.
  // Кадры обычной доставки сообщений позволяют их продолжать.
  if (cancelPendingReads) {
    for (const key of [
      "personal-list",
      "personal-summary",
      "folder-items",
      "folder-candidates",
    ])
      void client.cancelQueries({ queryKey: [key, userId] });
    void client.cancelQueries({ queryKey: ["personal-detail", id, userId] });
  }
  /**
   * Применяет подтверждённую настройку уведомлений к переписке.
   *
   * @param item — Запись переписки из кэша до обновления.
   */
  const update = (item: PersonalConversation) =>
    item.id === id && item.type === type
      ? { ...item, notificationsEnabled: enabled }
      : item;
  client.setQueryData<Item<PersonalConversation>>(
    ["personal-detail", id, userId],
    (current) => current && { ...current, item: update(current.item) },
  );
  client.setQueriesData<InfiniteData<PersonalPage>>(
    { queryKey: ["personal-list", userId] },
    (current) =>
      current
        ? {
            ...current,
            pages: current.pages.map((page) => ({
              ...page,
              items: page.items.map(update),
            })),
          }
        : current,
  );
  client.setQueryData<PersonalPage>(["personal-summary", userId], (current) =>
    current ? { ...current, items: current.items.map(update) } : current,
  );
  for (const key of ["folder-items", "folder-candidates"])
    client.setQueriesData<InfiniteData<FolderPage>>(
      { queryKey: [key, userId] },
      (current) =>
        current
          ? {
              ...current,
              pages: current.pages.map((page) => ({
                ...page,
                items: page.items.map((entry) =>
                  entry.type === "conversation" &&
                  entry.item.type === type &&
                  entry.item.id === id
                    ? { ...entry, item: update(entry.item) }
                    : entry,
                ),
              })),
            }
          : current,
    );
}
