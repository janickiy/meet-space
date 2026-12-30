import { useEffect, useMemo } from "react";
import {
  skipToken,
  useQuery,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query";
import { api, getAccessToken } from "./api";

const refreshMs = 2500;
const idleMs = 3000;
const expiryMs = 6000;

/**
 * События ввода не содержат текст и не зависят от отправки самого сообщения.
 *
 * @param conversationId — Идентификатор переписки.
 */
export function useTypingPublisher(conversationId?: string) {
  const notify = useMemo(() => {
    if (!conversationId) return;
    const id = conversationId;
    let active = false;
    let lastSent = 0;
    let timer: ReturnType<typeof setTimeout>;
    let sending = false;
    // Не даём запоздалому «начал» прийти после «закончил».
    /**
     * Публикует начало или завершение набора без содержимого сообщения.
     *
     * @param typing — Набирает ли пользователь текст.
     */
    async function publish(typing: boolean) {
      if (sending) return;
      const session = getAccessToken();
      if (!session) return;
      sending = true;
      try {
        await api.setPersonalTyping(id, typing);
      } catch {
        // Пока пользователь печатает, следующее событие обновит индикатор.
      } finally {
        sending = false;
        if (typing !== active && session === getAccessToken())
          void publish(active);
      }
    }
    /**
     * Обновляет статус набора и перезапускает таймер паузы.
     *
     * @param typing — Набирает ли пользователь текст.
     */
    function update(typing: boolean) {
      clearTimeout(timer);
      if (typing && !document.hidden) {
        timer = setTimeout(() => update(false), idleMs);
        const now = performance.now();
        if (active && now - lastSent < refreshMs) return;
        active = true;
        lastSent = now;
      } else {
        if (!active) return;
        active = false;
      }
      void publish(active);
    }
    return update;
  }, [conversationId]);

  useEffect(() => {
    if (!notify) return;
    /** Останавливает индикацию набора и сбрасывает таймер. */
    const stop = () => notify(false);
    window.addEventListener("blur", stop);
    window.addEventListener("pagehide", stop);
    document.addEventListener("visibilitychange", stop);
    return () => {
      window.removeEventListener("blur", stop);
      window.removeEventListener("pagehide", stop);
      document.removeEventListener("visibilitychange", stop);
      stop();
    };
  }, [notify]);
  return notify;
}

/**
 * Обновляем только открытый диалог. Не создаём записи для остальных переписок.
 *
 * @param client — Клиент кэша запросов текущей сессии.
 * @param userId — Идентификатор пользователя.
 * @param conversationId — Идентификатор переписки.
 * @param peerId — Идентификатор собеседника.
 * @param typing — Набирает ли пользователь текст.
 */
export function setPeerTyping(
  client: QueryClient,
  userId: string,
  conversationId: string,
  peerId: string,
  typing: boolean,
) {
  client.setQueriesData(
    {
      queryKey: ["personal-typing", userId, conversationId, peerId],
      exact: true,
    },
    typing ? Date.now() + expiryMs : 0,
  );
}

/**
 * Следит за набором текста собеседником и сбрасывает устаревший статус.
 *
 * @param userId — Идентификатор пользователя.
 * @param conversationId — Идентификатор переписки.
 * @param peerId — Идентификатор собеседника.
 */
export function usePeerTyping(
  userId: string | undefined,
  conversationId: string,
  peerId: string,
) {
  const client = useQueryClient();
  const { data: until } = useQuery<number>({
    queryKey: ["personal-typing", userId, conversationId, peerId],
    queryFn: skipToken,
    gcTime: 0,
  });
  useEffect(() => {
    if (!until || !userId) return;
    const timer = setTimeout(
      () => {
        client.setQueriesData<number>(
          {
            queryKey: ["personal-typing", userId, conversationId, peerId],
            exact: true,
          },
          (current) => (current === until ? 0 : current),
        );
      },
      Math.max(0, until - Date.now()),
    );
    return () => clearTimeout(timer);
  }, [client, userId, conversationId, peerId, until]);
  return !!until && until > Date.now();
}
