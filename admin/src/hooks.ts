import { useEffect, useState } from "react";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { api, queryString } from "./api";
import type { Page } from "./types";

/**
 * Ведёт пагинацию, сортировку и фильтры административного списка.
 *
 * @param resource — Имя раздела административного API.
 * @param extra — Дополнительные параметры запроса списка.
 */
export function useList<T>(
  resource: string,
  extra: Record<string, string | undefined> = {},
) {
  const [query, setQuery] = useState("");
  const [debounced, setDebounced] = useState("");
  const [status, updateStatus] = useState("all");
  const [sort, updateSort] = useState("createdAt");
  const [order, updateOrder] = useState("desc");
  const [page, setPage] = useState(1);
  const [pageSize, updatePageSize] = useState(10);
  useEffect(() => {
    if (query === debounced) return;
    const timer = setTimeout(() => {
      setDebounced(query);
      setPage(1);
    }, 250);
    return () => clearTimeout(timer);
  }, [query, debounced]);
  const params = {
    page,
    pageSize,
    q: debounced,
    status: status === "all" ? undefined : status,
    sort,
    order,
    ...extra,
  };
  const result = useQuery({
    queryKey: ["admin", resource, params],
    /**
     * Загружает текущую страницу выбранного ресурса.
     *
     * @param signal — Сигнал отмены операции.
     */
    queryFn: ({ signal }) =>
      api<Page<T>>(`/${resource}${queryString(params)}`, { signal }),
    placeholderData: keepPreviousData,
  });
  useEffect(() => {
    if (
      result.data &&
      !result.isPlaceholderData &&
      page > 1 &&
      result.data.total <= (page - 1) * pageSize
    )
      setPage(Math.max(1, Math.ceil(result.data.total / pageSize)));
  }, [page, pageSize, result.data, result.isPlaceholderData]);
  return {
    ...result,
    query,
    setQuery,
    status,
    /**
     * Устанавливает фильтр статуса.
     *
     * @param value — Новый статус для фильтра.
     */
    setStatus: (value: string) => {
      updateStatus(value);
      setPage(1);
    },
    sort,
    /**
     * Выбирает поле сортировки.
     *
     * @param value — Имя столбца для сортировки.
     */
    setSort: (value: string) => {
      updateSort(value);
      setPage(1);
    },
    order,
    /**
     * Меняет направление сортировки.
     *
     * @param value — Новое направление сортировки.
     */
    setOrder: (value: string) => {
      updateOrder(value);
      setPage(1);
    },
    page,
    setPage,
    pageSize,
    /**
     * Устанавливает число строк на странице.
     *
     * @param value — Новое число строк на странице.
     */
    setPageSize: (value: number) => {
      updatePageSize(value);
      setPage(1);
    },
    /** Сбрасывает параметры списка. */
    reset: () => {
      setQuery("");
      setDebounced("");
      updateStatus("all");
      setPage(1);
    },
  };
}
