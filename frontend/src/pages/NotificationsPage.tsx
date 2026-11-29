import { useEffect, useRef, useState } from "react";
import { Link, useSearchParams } from "react-router";
import {
  useInfiniteQuery,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query";
import { ArrowUpRight, Bell, Check } from "lucide-react";
import { api } from "../api";
import { useAuth } from "../auth";
import { notificationLabel } from "../components/NotificationBell";
import { ListPagination } from "../components/ListPagination";
import { Button, ErrorNotice, Loading } from "../components/ui";
import {
  demoNotificationPage,
  notificationHistoryPageSize as pageSize,
} from "../notificationHistory";
import { notificationLink } from "../notificationLinks";
import { useListPagination } from "../useListPagination";
import { formatDate } from "../utils";
import "./history-notifications.css";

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
  const query = useInfiniteQuery({
    queryKey: [
      demo ? "notifications-demo" : "notifications",
      userId,
      "history",
      pageSize,
    ],
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) =>
      demo && userId
        ? Promise.resolve(demoNotificationPage(userId, pageParam))
        : api.notifications(pageParam, signal, pageSize),
    getNextPageParam: (last) => last.nextCursor || undefined,
    enabled: !!userId,
  });
  const read = useMutation({
    mutationFn: api.readNotification,
    onSettled: () => {
      void client.invalidateQueries({ queryKey: ["notifications", userId] });
    },
  });
  const { fetchNextPage, hasNextPage, isFetching, isFetchNextPageError } =
    query;
  const loadedPages = query.data?.pages.length;
  useEffect(() => {
    if (
      loadedPages === 1 &&
      hasNextPage &&
      !isFetching &&
      !isFetchNextPageError
    )
      void fetchNextPage({ cancelRefetch: false });
  }, [
    fetchNextPage,
    hasNextPage,
    isFetching,
    isFetchNextPageError,
    loadedPages,
  ]);
  const pagination = useListPagination(
    query,
    (pages) => [
      ...new Map(
        pages.flatMap((page) => page.items).map((item) => [item.id, item]),
      ).values(),
    ],
    JSON.stringify([userId, demo]),
    () => {
      headingRef.current?.focus({ preventScroll: true });
      headingRef.current?.scrollIntoView({ block: "start" });
    },
  );
  const rows = pagination.visible.map((item) =>
    demoReadIds.has(item.id) ? { ...item, readAt: item.createdAt } : item,
  );
  const unread = (query.data?.pages[0]?.unreadCount ?? 0) - demoReadIds.size;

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
        {query.isPending ? (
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
            <ListPagination {...pagination} label="Страницы уведомлений" />
            {query.isError && (
              <Button
                variant="outline"
                onClick={() =>
                  void (query.isFetchNextPageError
                    ? query.fetchNextPage()
                    : query.refetch())
                }
              >
                Попробовать снова
              </Button>
            )}
          </>
        )}
      </section>
    </div>
  );
}
