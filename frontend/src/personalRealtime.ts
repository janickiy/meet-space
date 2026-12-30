import { useEffect, useEffectEvent, useState } from "react";
import {
  useQuery,
  useQueryClient,
  type InfiniteData,
  type QueryClient,
} from "@tanstack/react-query";
import { useLocation, useNavigate } from "react-router";
import { api } from "./api";
import { receiveDirectCallEvent } from "./components/DirectCalls";
import { invalidateFolders, purgeFolder, purgeFolderTarget } from "./folders";
import { observeConversationNotifications } from "./conversationNotifications";
import { setPeerTyping } from "./personalTyping";
import {
  directConversationHistoryCutoff,
  purgePersonalConversationSearch,
  rememberDirectConversationHistoryCutoff,
  resetDirectConversationHistory,
  updateDirectConversation,
} from "./directConversations";
import type { ChatMessage, PersonalConversation, PersonalPage } from "./types";

/**
 * При отзыве предварительные просмотры удаляются немедленно, даже если восстановление REST происходит в автономном режиме.
 *
 * @param client — Клиент кэша запросов текущей сессии.
 * @param id — Идентификатор переписки.
 * @param userId — Идентификатор пользователя.
 */
export function revokePersonalConversation(
  client: QueryClient,
  id: string,
  userId: string,
) {
  purgePersonalConversationSearch(client, id, userId);
  for (const query of client
    .getQueryCache()
    .findAll({ queryKey: ["personal-profile", id, userId] }))
    query.reset();
  client.removeQueries({ queryKey: ["personal-profile", id, userId] });
  void client.cancelQueries({ queryKey: ["personal-list", userId] });
  void client.cancelQueries({ queryKey: ["personal-summary", userId] });
  const cached = client.getQueriesData<InfiniteData<PersonalPage>>({
    queryKey: ["personal-list", userId],
  });
  let removedUnread =
    client.getQueryData<{ item: PersonalConversation }>([
      "personal-detail",
      id,
      userId,
    ])?.item.unreadCount || 0;
  for (const [, data] of cached)
    for (const page of data?.pages || [])
      for (const item of page.items)
        if (item.id === id)
          removedUnread = Math.max(removedUnread, item.unreadCount);
  client.setQueriesData<InfiniteData<PersonalPage>>(
    { queryKey: ["personal-list", userId] },
    (current) =>
      current
        ? {
            ...current,
            pages: current.pages.map((page) => ({
              ...page,
              items: page.items.filter((item) => item.id !== id),
              unreadCount: Math.max(0, page.unreadCount - removedUnread),
            })),
          }
        : current,
  );
  client.setQueryData<PersonalPage>(["personal-summary", userId], (current) =>
    current
      ? {
          ...current,
          items: current.items.filter((item) => item.id !== id),
          unreadCount: Math.max(0, current.unreadCount - removedUnread),
        }
      : current,
  );
  for (const key of [
    "personal-chat",
    "personal-chat-read",
    "personal-chat-pins",
    "personal-detail",
    "personal-peer-presence",
    "group-members",
  ]) {
    void client.cancelQueries({ queryKey: [key, id, userId] });
    client.removeQueries({ queryKey: [key, id, userId] });
  }
  purgeFolderTarget(client, userId, { type: "conversation", id });
}

/**
 * Проверяет структуру события об изменении папок.
 *
 * @param raw — Исходные данные до проверки формата.
 */
export function acceptFolderEvent(
  raw: string,
): { type: string; data: { folderId?: string } } | null {
  try {
    const event = JSON.parse(raw);
    if (
      !event ||
      ![
        "folder.created",
        "folder.updated",
        "folder.deleted",
        "folder.items.updated",
        "folder.reordered",
      ].includes(event.type) ||
      !event.data ||
      typeof event.data !== "object" ||
      Array.isArray(event.data)
    )
      return null;
    if (
      event.type !== "folder.reordered" &&
      (typeof event.data.folderId !== "string" ||
        !event.data.folderId ||
        event.data.folderId.length > 128)
    )
      return null;
    return event;
  } catch {
    return null;
  }
}

export interface PersonalEvent {
  type: string;
  data: {
    conversationId?: string;
    messageId?: string;
    type?: string;
    message?: ChatMessage;
    userId?: string;
    typing?: boolean;
    role?: string;
    notificationsEnabled?: boolean;
    historyClearedThrough?: number;
    hidden?: boolean;
    item?: PersonalConversation;
  };
}
// Ограниченное окно идентификации/версии подавляет дублирующиеся уведомления, в том числе
// повторные попытки отправки.
/**
 * Проверяет событие переписки и исключает повторную обработку.
 *
 * @param raw — Исходные данные до проверки формата.
 * @param seen — Набор уже обработанных событий.
 */
export function acceptPersonalEvent(
  raw: string,
  seen: Map<string, number>,
): PersonalEvent | null {
  let event: PersonalEvent;
  try {
    event = JSON.parse(raw) as PersonalEvent;
  } catch {
    return null;
  }
  if (event?.type === "conversation.typing")
    return event.data?.type === "direct" &&
      typeof event.data.conversationId === "string" &&
      !!event.data.conversationId &&
      typeof event.data.userId === "string" &&
      !!event.data.userId &&
      typeof event.data.typing === "boolean"
      ? event
      : null;
  if (event?.type === "chat.message.reactions.updated")
    return typeof event.data?.conversationId === "string" &&
      !!event.data.conversationId &&
      typeof event.data.messageId === "string" &&
      !!event.data.messageId
      ? event
      : null;
  if (
    !event ||
    ![
      "message.created",
      "message.updated",
      "message.deleted",
      "conversation.updated",
      "conversation.read.updated",
      "conversation.pins.updated",
      "conversation.member.added",
      "conversation.member.updated",
      "conversation.member.removed",
      "conversation.preferences.updated",
      "conversation.history.cleared",
      "conversation.hidden",
    ].includes(event.type) ||
    !["direct", "group"].includes(event.data?.type || "") ||
    !event.data.conversationId
  )
    return null;
  if (
    event.type === "conversation.preferences.updated" &&
    event.data.type === "group"
  ) {
    const item = event.data.item;
    if (
      item?.id !== event.data.conversationId ||
      item?.type !== "group" ||
      typeof item.name !== "string" ||
      !["owner", "admin", "member"].includes(item.myRole) ||
      !Number.isSafeInteger(item.memberCount) ||
      item.memberCount < 1 ||
      typeof item.notificationsEnabled !== "boolean"
    )
      return null;
  } else if (
    [
      "conversation.preferences.updated",
      "conversation.history.cleared",
      "conversation.hidden",
    ].includes(event.type)
  ) {
    if (event.data.type !== "direct") return null;
    if (
      event.type === "conversation.hidden" &&
      (event.data.hidden !== true ||
        !Number.isSafeInteger(event.data.historyClearedThrough) ||
        event.data.historyClearedThrough! < 0)
    )
      return null;
    if (
      event.type !== "conversation.hidden" &&
      (event.data.item?.id !== event.data.conversationId ||
        event.data.item?.type !== "direct" ||
        !event.data.item.peer?.id ||
        typeof event.data.item.peer.displayName !== "string" ||
        typeof event.data.item.notificationsEnabled !== "boolean" ||
        !Number.isSafeInteger(event.data.item.historyClearedThrough) ||
        event.data.item.historyClearedThrough! < 0)
    )
      return null;
  }
  if (
    event.type.startsWith("conversation.member.") &&
    (event.data.type !== "group" || !event.data.userId)
  )
    return null;
  const m = event.data.message;
  if (event.type.startsWith("message.")) {
    if (
      !m?.id ||
      m.conversationId !== event.data.conversationId ||
      !Number.isSafeInteger(m.version) ||
      m.version < 1
    )
      return null;
    if ((seen.get(m.id) ?? 0) >= m.version) return null;
    seen.delete(m.id);
    seen.set(m.id, m.version);
    if (seen.size > 256) seen.delete(seen.keys().next().value!);
  }
  return event;
}
/**
 * Подключает поток событий пользователя и обновляет кэш переписок.
 *
 * @param userId — Идентификатор пользователя.
 */
export function usePersonalRealtime(userId?: string) {
  const client = useQueryClient();
  const { pathname } = useLocation();
  const navigate = useNavigate();
  /**
   * Проверяет, остался ли пользователь на исходной странице.
   *
   * @param path — Ожидаемый путь страницы.
   */
  const isCurrentPath = useEffectEvent((path: string) => pathname === path);
  /**
   * Переходит по новому адресу, если исходная страница ещё открыта.
   *
   * @param path — Исходный путь.
   * @param target — Адрес перехода.
   */
  const redirectIfCurrent = useEffectEvent((path: string, target: string) => {
    if (pathname === path) void navigate(target, { replace: true });
  });
  const [notice, setNotice] = useState<{
    id: string;
    name: string;
    text: string;
  } | null>(null);
  const summary = useQuery({
    queryKey: ["personal-summary", userId],
    /**
     * Запрашивает сводку непрочитанных переписок.
     *
     * @param signal — Сигнал отмены операции.
     */
    queryFn: ({ signal }) => api.personalConversations(undefined, signal, 1),
    enabled: !!userId,
    refetchInterval: 30000,
  });
  useEffect(() => {
    if (!notice) return;
    const timeout = setTimeout(() => setNotice(null), 6000);
    return () => clearTimeout(timeout);
  }, [notice]);
  useEffect(() => {
    if (!userId) return;
    const controller = new AbortController();
    const connectionKey = ["personal-connection", userId];
    /** Сбрасывает состояние набора текста. */
    const clearTyping = () =>
      client.setQueriesData({ queryKey: ["personal-typing", userId] }, 0);
    client.setQueryData(connectionKey, "connecting");
    const seen = new Map<string, number>();
    let socket: WebSocket | undefined;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let attempts = 0;
    /** Обновляет данные после изменения состояния переписок. */
    const refresh = () => {
      void client.invalidateQueries({ queryKey: ["notifications", userId] });
      void client.invalidateQueries({ queryKey: ["personal-list"] });
      void client.invalidateQueries({ queryKey: ["personal-summary"] });
      void client.invalidateQueries({ queryKey: ["personal-detail"] });
      void invalidateFolders(client, userId);
    };
    /** Планирует повторное подключение к событиям. */
    const retry = () => {
      if (controller.signal.aborted) return;
      clearTyping();
      client.setQueryData(connectionKey, "reconnecting");
      timer = setTimeout(
        () => void connect(),
        Math.min(30000, 1000 * 2 ** Math.min(attempts++, 5)) +
          Math.random() * 250,
      );
    };
    /** Открывает соединение для получения личных событий. */
    const connect = async () => {
      try {
        const ticket = await api.userWSTicket(controller.signal);
        if (controller.signal.aborted) return;
        const url = new URL("/api/v1/ws", window.location.origin);
        url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
        url.searchParams.set("ticket", ticket.ticket);
        socket = new WebSocket(url);
        /** Обновляет данные переписок при подключении к потоку личных событий. */
        socket.onopen = () => {
          if (controller.signal.aborted) return;
          client.setQueryData(connectionKey, "connected");
          attempts = 0;
          refresh();
          void client.invalidateQueries({
            queryKey: ["direct-call-active", userId],
          });
          void client.invalidateQueries({ queryKey: ["personal-chat"] });
          void client.invalidateQueries({ queryKey: ["personal-chat-read"] });
          void client.resetQueries({ queryKey: ["personal-chat-pins"] });
          for (const prefix of ["personal-materials", "personal-profile"])
            void client.resetQueries({
              queryKey: [prefix],
              /**
               * Ограничивает обновление запросами текущего пользователя.
               *
               * @param query — Состояние запроса в кэше.
               */
              predicate: (query) => query.queryKey[2] === userId,
            });
          // Повторное подключение может быть выполнено после пропущенных событий удаления или
          // выхода из группы; сначала удалите устаревшие фрагменты.
          void client.resetQueries({
            queryKey: ["personal-chat-search"],
            /**
             * Отбирает запросы текущего аккаунта.
             *
             * @param query — Состояние запроса в кэше.
             */
            predicate: (query) => query.queryKey[2] === userId,
          });
        };
        /**
         * Проверяет сообщение сокета и обновляет затронутые переписки.
         *
         * @param data — Содержимое входящего сообщения WebSocket.
         */
        socket.onmessage = ({ data }) => {
          if (controller.signal.aborted) return;
          if (typeof data !== "string") return;
          if (receiveDirectCallEvent(data, userId)) return;
          const folderEvent = acceptFolderEvent(data);
          if (folderEvent) {
            if (folderEvent.type === "folder.deleted") {
              const folderId = folderEvent.data.folderId!;
              purgeFolder(client, userId, folderId);
              redirectIfCurrent(`/folders/${folderId}`, "/");
            }
            void invalidateFolders(client, userId);
            return;
          }
          const event = acceptPersonalEvent(data, seen);
          if (!event) return;
          const id = event.data.conversationId!;
          if (event.type === "conversation.typing") {
            if (event.data.userId !== userId)
              setPeerTyping(
                client,
                userId,
                id,
                event.data.userId!,
                event.data.typing!,
              );
            return;
          }
          if (
            event.type === "message.created" &&
            event.data.type === "direct" &&
            event.data.message?.senderId
          )
            setPeerTyping(
              client,
              userId,
              id,
              event.data.message.senderId,
              false,
            );
          if (event.type === "chat.message.reactions.updated") {
            void client.invalidateQueries({
              queryKey: ["personal-chat", id, userId],
            });
            return;
          }
          if (event.type === "conversation.pins.updated") {
            void client.resetQueries({
              queryKey: ["personal-chat-pins", id, userId],
            });
            void client.invalidateQueries({
              queryKey: ["personal-chat", id, userId],
            });
            return;
          }
          if (event.type === "conversation.hidden") {
            rememberDirectConversationHistoryCutoff(
              client,
              id,
              userId,
              event.data.historyClearedThrough!,
            );
            resetDirectConversationHistory(client, id, userId);
            revokePersonalConversation(client, id, userId);
            setNotice((current) => (current?.id === id ? null : current));
            redirectIfCurrent(`/personal/${id}`, "/personal");
            refresh();
            return;
          }
          if (
            event.type === "conversation.preferences.updated" &&
            event.data.item?.type === "group"
          ) {
            observeConversationNotifications(
              client,
              id,
              userId,
              "group",
              event.data.item.notificationsEnabled!,
              true,
            );
            if (!event.data.item.notificationsEnabled)
              setNotice((current) => (current?.id === id ? null : current));
            refresh();
            return;
          }
          if (
            event.data.item?.type === "direct" &&
            [
              "conversation.preferences.updated",
              "conversation.history.cleared",
            ].includes(event.type)
          ) {
            const item = event.data.item;
            const cutoff = directConversationHistoryCutoff(client, id, userId);
            if ((item.historyClearedThrough || 0) < cutoff) return;
            updateDirectConversation(client, userId, item);
            if (
              event.type === "conversation.history.cleared" ||
              item.notificationsEnabled === false
            )
              setNotice((current) => (current?.id === id ? null : current));
            refresh();
            return;
          }
          const m = event.data.message;
          if (
            event.data.type === "direct" &&
            Number.isSafeInteger(event.data.historyClearedThrough) &&
            event.data.historyClearedThrough! >= 0
          ) {
            if (
              rememberDirectConversationHistoryCutoff(
                client,
                id,
                userId,
                event.data.historyClearedThrough!,
              )
            )
              resetDirectConversationHistory(client, id, userId);
          }
          const cutoff = directConversationHistoryCutoff(client, id, userId);
          if (
            m &&
            cutoff > 0 &&
            (typeof m.sequence !== "string" ||
              !/^\d+$/.test(m.sequence) ||
              BigInt(m.sequence) <= BigInt(cutoff))
          )
            return;
          if (typeof event.data.notificationsEnabled === "boolean") {
            observeConversationNotifications(
              client,
              id,
              userId,
              event.data.type === "group" ? "group" : "direct",
              event.data.notificationsEnabled,
            );
            if (!event.data.notificationsEnabled)
              setNotice((current) => (current?.id === id ? null : current));
          }
          if (
            event.type === "conversation.member.removed" &&
            event.data.userId === userId
          ) {
            revokePersonalConversation(client, id, userId);
            setNotice((current) => (current?.id === id ? null : current));
            redirectIfCurrent(`/personal/${id}`, "/personal");
            refresh();
            return;
          }
          refresh();
          if (event.type.startsWith("conversation.member."))
            void client.resetQueries({
              queryKey: ["personal-profile", id, userId],
            });
          if (["message.updated", "message.deleted"].includes(event.type))
            void client.resetQueries({
              queryKey: ["personal-materials", id, userId],
            });
          else if (event.type === "message.created")
            void client.invalidateQueries({
              queryKey: ["personal-materials", id, userId],
            });
          if (event.type.startsWith("conversation.member."))
            void client.invalidateQueries({ queryKey: ["group-members", id] });
          void client.invalidateQueries({ queryKey: ["personal-chat", id] });
          void client.invalidateQueries({
            queryKey: ["personal-chat-read", id],
          });
          if (["message.updated", "message.deleted"].includes(event.type))
            // При неудачной повторной выборке старые данные сохраняются; при сбросе
            // отредактированный или удалённый текст удаляется сразу.
            void client.resetQueries({
              queryKey: ["personal-chat-search", id, userId],
            });
          else if (event.type === "message.created")
            void client.invalidateQueries({
              queryKey: ["personal-chat-search", id, userId],
            });
          if (["message.updated", "message.deleted"].includes(event.type))
            void client.resetQueries({
              queryKey: ["personal-chat-pins", id, userId],
            });
          if (
            event.type === "message.created" &&
            m &&
            m.senderId !== userId &&
            // Не показываем уведомление, пока сервер не подтвердил актуальную личную настройку.
            event.data.notificationsEnabled === true &&
            !(
              document.visibilityState === "visible" &&
              isCurrentPath(`/personal/${id}`)
            )
          )
            setNotice({
              id,
              name: m.senderName,
              text: m.ciphertext
                ? "Зашифрованное сообщение"
                : m.text.slice(0, 120) || "Вложение",
            });
        };
        /** Закрывает неисправный сокет для запуска переподключения. */
        socket.onerror = () => socket?.close();
        /**
         * Обрабатывает закрытие сокета с учётом плана повторного подключения.
         *
         * @param event — Код и причина закрытия соединения.
         */
        socket.onclose = (event) => {
          if (controller.signal.aborted) return;
          if (
            event.code === 4401 ||
            event.reason === "authentication_revoked"
          ) {
            void api.me(controller.signal).catch(() => {});
          }
          retry();
        };
      } catch {
        retry();
      }
    };
    void connect();
    return () => {
      controller.abort();
      clearTyping();
      if (timer) clearTimeout(timer);
      if (socket) {
        socket.onclose = null;
        socket.close();
      }
      setNotice(null);
      client.removeQueries({ queryKey: connectionKey, exact: true });
    };
  }, [userId, client]);
  return {
    unread: summary.data?.unreadCount ?? 0,
    notice,
    /** Закрывает уведомление. */
    dismiss: () => setNotice(null),
  };
}
