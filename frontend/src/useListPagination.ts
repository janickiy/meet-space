import { useEffect, useRef, useState } from "react";
import { listPageSize } from "./listPagination";

type PagesQuery<P> = {
  data?: { pages: P[] };
  hasNextPage: boolean;
  isFetchingNextPage: boolean;
  fetchNextPage: (options: { cancelRefetch: false }) => Promise<{
    data?: { pages: P[] };
    isError: boolean;
  }>;
};

export function useListPagination<P, T>(
  query: PagesQuery<P>,
  selectItems: (pages: P[]) => T[],
  context: string,
  onPageChange: () => void,
) {
  const [selection, setSelection] = useState({ context, page: 1 });
  const pending = useRef<symbol | null>(null);
  useEffect(() => {
    setSelection({ context, page: 1 });
    return () => {
      pending.current = null;
    };
  }, [context]);

  const items = selectItems(query.data?.pages || []);
  const loaded = Math.max(1, Math.ceil(items.length / listPageSize));
  const page = Math.min(
    selection.context === context ? selection.page : 1,
    loaded,
  );
  const pageCount = loaded + Number(query.hasNextPage);
  const visible = items.slice((page - 1) * listPageSize, page * listPageSize);

  function selectPage(target: number) {
    setSelection({ context, page: target });
    onPageChange();
  }

  async function goTo(target: number) {
    if (target < 1 || target > pageCount || target === page || pending.current)
      return;
    if (target <= loaded) {
      selectPage(target);
      return;
    }
    const request = Symbol();
    pending.current = request;
    try {
      const result = await query.fetchNextPage({ cancelRefetch: false });
      if (
        pending.current === request &&
        !result.isError &&
        items.length >= (target - 1) * listPageSize &&
        selectItems(result.data?.pages || []).length >
          (target - 1) * listPageSize
      )
        selectPage(target);
    } finally {
      if (pending.current === request) pending.current = null;
    }
  }

  return {
    page,
    pageCount,
    visible,
    goTo,
    hasMore: query.hasNextPage,
    loadingMore: query.isFetchingNextPage,
  };
}
