import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { api, ApiError } from "./api";
import { useAuth } from "./auth";
import type { ConferenceFilters } from "./types";

/**
 * useConferences читает бесконечный серверный список встреч и изолирует его кеш по пользователю и фильтрам.
 *
 * @args
 *   - filters (ConferenceFilters) — серверные фильтры списка встреч (по умолчанию {}).
 *
 * @returns состояние, данные или действия React-хука; ресурсы освобождаются при изменении зависимостей.
 */
export function useConferences(filters: ConferenceFilters = {}) {
  const { user } = useAuth();
  return useInfiniteQuery({
    queryKey: ["conferences", user?.id, filters],
    enabled: !!user,
    initialPageParam: undefined as string | undefined,
    /**
     * queryFn загружает данные запроса с его сигналом отмены для кеша React Query.
     *
     * @args
     *   - pageParam — курсор страницы конференций.
     *   - signal — сигнал отмены запроса или потока.
     *
     * @returns Страница конференций с учётом заданных фильтров.
     */
    queryFn: ({ pageParam, signal }) =>
      api.myConferences(filters, pageParam, signal),
    /**
     * getNextPageParam извлекает курсор продолжения серверной страницы.
     *
     * @args
     *   - last — последняя загруженная страница, по которой определяется продолжение.
     *
     * @returns Курсор следующей страницы или undefined в конце списка.
     */
    getNextPageParam: (last) => last.nextCursor || undefined,
    refetchInterval: 15000,
  });
}
/**
 * useConference читает и обновляет сведения одной доступной конференции.
 *
 * @args
 *   - id (string) — идентификатор конференции.
 *
 * @returns состояние, данные или действия React-хука; ресурсы освобождаются при изменении зависимостей.
 */
export function useConference(id: string) {
  const { user } = useAuth();
  return useQuery({
    queryKey: ["conference", user?.id, id],
    /**
     * queryFn загружает данные запроса с его сигналом отмены для кеша React Query.
     *
     * @args
     *   - объект параметров: signal — сигнал отмены запроса или потока.
     *
     * @returns Ответ API с данными конференции.
     */
    queryFn: ({ signal }) => api.conference(id, signal),
    refetchInterval: 10000,
  });
}
/**
 * useParticipants читает состав встречи только при включённом запросе и обновляет его по принятому интервалу.
 *
 * @args
 *   - id (string) — идентификатор конференции.
 *   - enabled — разрешает выполнение запроса или подключение при выполненных условиях доступа (по умолчанию true).
 *
 * @returns состояние, данные или действия React-хука; ресурсы освобождаются при изменении зависимостей.
 */
export function useParticipants(id: string, enabled = true) {
  const { user } = useAuth();
  return useInfiniteQuery({
    queryKey: ["participants", user?.id, id],
    enabled,
    initialPageParam: 0,
    /**
     * queryFn загружает данные запроса с его сигналом отмены для кеша React Query.
     *
     * @args
     *   - pageParam — смещение в списке участников.
     *   - signal — сигнал отмены запроса или потока.
     *
     * @returns Страница участников конференции.
     */
    queryFn: ({ pageParam, signal }) => api.participants(id, pageParam, signal),
    /**
     * getNextPageParam извлекает курсор продолжения серверной страницы.
     *
     * @args
     *   - last — последняя загруженная страница, по которой определяется продолжение.
     *   - _pages — ранее загруженные страницы участников, не нужны для расчёта смещения.
     *   - offset — смещение страницы списка.
     *
     * @returns Смещение следующей страницы участников или undefined в конце списка.
     */
    getNextPageParam: (last, _pages, offset) =>
      last.items.length === 100 ? offset + 100 : undefined,
    refetchInterval: 10000,
  });
}
/**
 * useMembership читает собственное членство, чтобы ожидание не требовало доступа к общей комнате.
 *
 * @args
 *   - id (string) — идентификатор конференции.
 *   - refetchInterval — период обновления списка в миллисекундах.
 *   - enabled — включено ли действие.
 *
 * @returns состояние, данные или действия React-хука; ресурсы освобождаются при изменении зависимостей.
 */
export function useMembership(
  id: string,
  refetchInterval: number | false = 3000,
  enabled = true,
) {
  const { user } = useAuth();
  return useQuery({
    queryKey: ["membership", user?.id, id],
    enabled: enabled && !!user && !!id,
    /**
     * queryFn загружает данные запроса с его сигналом отмены для кеша React Query.
     *
     * @args
     *   - signal — сигнал отмены запроса или потока.
     *
     * @returns Данные об участии текущего пользователя или null при отсутствии доступа.
     */
    queryFn: async ({ signal }) => {
      try {
        return (await api.myMembership(id, signal)).item;
      } catch (error) {
        if (error instanceof ApiError && [403, 404].includes(error.status))
          return null;
        throw error;
      }
    },
    refetchInterval,
  });
}

/** Получает действующие серверные флаги; неизвестное состояние не выдаётся за доступную функцию. */
export function useCapabilities() {
  const { user } = useAuth();
  return useQuery({
    queryKey: ["product-capabilities", user?.id],
    /**
     * Запрашивает доступные возможности сервера.
     *
     * @param signal — Сигнал отмены операции.
     */
    queryFn: ({ signal }) => api.capabilities(signal),
    enabled: !!user,
    staleTime: 60_000,
  });
}
