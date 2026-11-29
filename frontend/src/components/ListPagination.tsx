import { ChevronLeft, ChevronRight } from "lucide-react";
import { pageLinks } from "../listPagination";
import "./list-pagination.css";

export function ListPagination({
  page,
  pageCount,
  goTo,
  hasMore,
  loadingMore,
  label,
}: {
  page: number;
  pageCount: number;
  goTo: (page: number) => Promise<void>;
  hasMore: boolean;
  loadingMore: boolean;
  label: string;
}) {
  if (pageCount <= 1) return null;
  return (
    <nav className="list-pagination" aria-label={label} aria-busy={loadingMore}>
      <button
        type="button"
        className="list-page-step"
        aria-label="Предыдущая страница"
        disabled={page === 1 || loadingMore}
        onClick={() => void goTo(page - 1)}
      >
        <ChevronLeft size={16} aria-hidden="true" />
        <span>Назад</span>
      </button>
      <div className="list-page-numbers">
        {pageLinks(page, pageCount).map((item) =>
          typeof item === "number" ? (
            <button
              key={item}
              type="button"
              aria-label={`Страница ${item}`}
              aria-current={page === item ? "page" : undefined}
              onClick={() => void goTo(item)}
              disabled={loadingMore}
            >
              {item}
            </button>
          ) : (
            <span key={item} aria-hidden="true">
              …
            </span>
          ),
        )}
        {hasMore && <span aria-label="Есть следующие страницы">…</span>}
      </div>
      <button
        type="button"
        className="list-page-step"
        aria-label="Следующая страница"
        disabled={page >= pageCount || loadingMore}
        onClick={() => void goTo(page + 1)}
      >
        <span>Далее</span>
        <ChevronRight size={16} aria-hidden="true" />
      </button>
      <span className="list-page-announcement" role="status">
        Страница {page}
      </span>
    </nav>
  );
}
