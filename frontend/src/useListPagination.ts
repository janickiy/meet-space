import { hashKey, useQuery, type QueryKey } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { listPageSize } from "./listPagination";

export function useListPagination<T, P extends { items: T[]; total: number }>({
  queryKey,
  load,
  enabled,
  onPageChange,
  refetchInterval,
}: {
  queryKey: QueryKey;
  load: (
    offset: number,
    limit: number,
    signal: AbortSignal,
  ) => Promise<P & { items: T[] }>;
  enabled: boolean;
  onPageChange?: () => void;
  refetchInterval?: number;
}) {
  const context = hashKey(queryKey);
  const [selection, setSelection] = useState<{
    context: string;
    page: number;
    total?: number;
  }>({ context, page: 1 });
  const current = selection.context === context ? selection : undefined;
  const requested = current?.page ?? 1;
  const query = useQuery({
    queryKey: [...queryKey, requested],
    enabled,
    refetchInterval,
    queryFn: ({ signal }) =>
      load((requested - 1) * listPageSize, listPageSize, signal),
    placeholderData: (previous, previousQuery) =>
      previousQuery && hashKey(previousQuery.queryKey.slice(0, -1)) === context
        ? previous
        : undefined,
  });

  const total = query.data?.total ?? current?.total;
  const pageCount = Math.max(1, Math.ceil((total ?? 0) / listPageSize));
  const page = Math.min(requested, pageCount);
  const loading =
    query.isPending ||
    query.isPlaceholderData ||
    (query.isSuccess && requested !== page);

  useEffect(() => {
    if (!current || current.total !== total || requested !== page)
      setSelection({ context, page, total });
  }, [context, current, page, requested, total]);

  function goTo(target: number) {
    if (target < 1 || target > pageCount || target === requested || loading)
      return;
    setSelection({ context, page: target, total });
    onPageChange?.();
  }

  return {
    query,
    page,
    pageCount,
    visible: loading ? [] : (query.data?.items ?? []),
    goTo,
    loading,
  };
}
