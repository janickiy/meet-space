import { useRef, useState } from "react";
import { Link, useSearchParams } from "react-router";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ArrowUpRight, Bell, Check } from "lucide-react";
import { api } from "../api";
import { useAuth } from "../auth";
import { notificationLabel } from "../components/NotificationBell";
import { ListPagination } from "../components/ListPagination";
import { Button, ErrorNotice, Loading } from "../components/ui";
import { demoNotificationPage } from "../notificationHistory";
import { notificationLink } from "../navigation";
import { useListPagination } from "../useListPagination";
import { formatDate } from "../utils";
import "./history-notifications.css";

/** Открывает страницу уведомлений пользователя. */
export function NotificationsPage() {
  const { user } = useAuth();
  const [params] = useSearchParams();
  const demo =
    params.get("demo") === "1" &&
    (import.meta.env.DEV || location.hostname === "chat.stage.org.ru");
  return (
    <NotificationHistory
      key={JSON.stringify([user?.id, demo])}
      userId={user?.id}
      demo={demo}
    />
  );
}

/**
 * Выводит историю уведомлений с пагинацией.
 *
 * @param userId — Идентификатор владельца уведомлений.
 * @param demo — Использовать демонстрационную историю.
 */
function NotificationHistory({
  userId,
  demo,
}: {
  userId?: string;
  demo: boolean;
}) {
  const client = useQueryClient();
  const [demoReadIds, setDemoReadIds] = useState<ReadonlySet<string>>(
    new Set(),
  );
  const headingRef = useRef<HTMLHeadingElement>(null);
  const pagination = useListPagination({
    queryKey: [
      demo ? "notifications-demo" : "notifications",
      userId,
      "history",
    ],
    /**
     * Загружает очередную страницу уведомлений.
     *
     * @param offset — Число пропускаемых элементов.
     * @param limit — Максимальное число элементов страницы.
     * @param signal — Сигнал отмены операции.
     */
    load: (offset, limit, signal) =>
      demo && userId
        ? Promise.resolve(demoNotificationPage(userId, offset, limit))
        : api.notificationsPage(offset, limit, signal),
    enabled: !!userId,
    /** Обрабатывает переход по страницам истории. */
    onPageChange: () => {
      headingRef.current?.focus({ preventScroll: true });
      headingRef.current?.scrollIntoView({ block: "start" });
    },
  });
  const { query } = pagination;
  const read = useMutation({
    mutationFn: api.readNotification,
    /** Обновляет данные после отметки о прочтении. */
    onSettled: () => {
      void client.invalidateQueries({ queryKey: ["notifications", userId] });
    },
  });
  const rows = pagination.visible.map((item) =>
    demoReadIds.has(item.id) ? { ...item, readAt: item.createdAt } : item,
  );
  const unread = (query.data?.unreadCount ?? 0) - demoReadIds.size;

  /**
   * Помечает выбранное уведомление прочитанным.
   *
   * @param id — Идентификатор уведомления.
   */
  function markRead(id: string) {
    if (demo) setDemoReadIds((ids) => new Set(ids).add(id));
    else read.mutate(id);
  }

  return (
    <div className="notifications-page">
      <section className="page-heading">
        <div>
          <h1 ref={headingRef} tabIndex={-1}>
            Уведомления
          </h1>
          {demo ? (
            <p>
              Тестовые уведомления.{" "}
              <Link to="/notifications">К обычным уведомлениям</Link>
            </p>
          ) : (
            <p>Сообщения и ответы в чатах, приглашения и материалы встреч.</p>
          )}
        </div>
        <span className="notifications-count" role="status">
          Непрочитанных: {unread}
        </span>
      </section>
      <section className="content-card" aria-label="Список уведомлений">
        <ErrorNotice error={query.error || read.error} />
        {pagination.loading ? (
          <Loading />
        ) : (
          <>
            {!rows.length && !query.isError && (
              <div className="notifications-empty">
                <Bell size={32} aria-hidden="true" />
                <h2>Пока тихо</h2>
                <p>
                  Пока нет уведомлений. Здесь появятся сообщения и ответы в
                  личных чатах, группах и комментариях встреч.
                </p>
              </div>
            )}
            <div className="notification-list notifications-page-list">
              {rows.map((item) => (
                <article
                  key={item.id}
                  className={`notification-row ${item.readAt ? "" : "notification-unread"}`}
                >
                  <span className="notification-page-icon" aria-hidden="true">
                    <Bell size={22} />
                  </span>
                  <div className="notification-page-copy">
                    <div className="notification-page-title">
                      <strong>{notificationLabel(item)}</strong>
                      {!item.readAt && (
                        <span
                          className="notification-unread-dot"
                          aria-label="Непрочитанное"
                        />
                      )}
                    </div>
                    <time dateTime={item.createdAt}>
                      {formatDate(item.createdAt)}
                    </time>
                    <div className="notification-page-actions">
                      {!item.payload.qaTestNumber &&
                        (item.payload.conferenceId ||
                          item.payload.conversationId) && (
                          <Link
                            to={notificationLink(item)}
                            onClick={() => {
                              if (!item.readAt) markRead(item.id);
                            }}
                          >
                            {item.payload.conversationId
                              ? "Открыть чат"
                              : item.type === "chat.message"
                                ? "Открыть комментарий"
                                : "Открыть встречу"}{" "}
                            <ArrowUpRight size={15} aria-hidden="true" />
                          </Link>
                        )}
                      {!item.readAt && (
                        <Button
                          variant="outline"
                          busy={read.isPending && read.variables === item.id}
                          onClick={() => markRead(item.id)}
                          aria-label={`Отметить как прочитанное: ${notificationLabel(item)}`}
                        >
                          <Check size={17} /> Прочитано
                        </Button>
                      )}
                    </div>
                  </div>
                </article>
              ))}
            </div>
            {query.isError && (
              <Button variant="outline" onClick={() => void query.refetch()}>
                Попробовать снова
              </Button>
            )}
          </>
        )}
        <ListPagination
          {...pagination}
          label="Страницы уведомлений"
          placement="bottom"
        />
      </section>
    </div>
  );
}
