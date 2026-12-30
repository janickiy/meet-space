import { ChevronLeft, ChevronRight } from "lucide-react";
import { pageLinks } from "../listPagination";
import "./list-pagination.css";

/**
 * Отображает переходы между страницами списка.
 *
 * @param page — Текущий номер страницы.
 * @param pageCount — Общее количество страниц.
 * @param goTo — Переход на выбранную страницу.
 * @param loading — Выполняется ли загрузка.
 * @param label — Подпись элемента.
 * @param placement — Предпочтительное расположение элемента.
 */
export function ListPagination({
  page,
  pageCount,
  goTo,
  loading,
  label,
  placement = "top",
}: {
  page: number;
  pageCount: number;
  goTo: (page: number) => void;
  loading: boolean;
  label: string;
  placement?: "top" | "bottom";
}) {
  if (pageCount <= 1) return null;
  return (
    <nav
      className={`list-pagination${placement === "bottom" ? " list-pagination-bottom" : ""}`}
      aria-label={label}
      aria-busy={loading}
    >
      <button
        type="button"
        className="list-page-step"
        aria-label="Предыдущая страница"
        disabled={page === 1 || loading}
        onClick={() => goTo(page - 1)}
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
              onClick={() => goTo(item)}
              disabled={loading}
            >
              {item}
            </button>
          ) : (
            <span key={item} aria-hidden="true">
              …
            </span>
          ),
        )}
      </div>
      <button
        type="button"
        className="list-page-step"
        aria-label="Следующая страница"
        disabled={page >= pageCount || loading}
        onClick={() => goTo(page + 1)}
      >
        <span>Далее</span>
        <ChevronRight size={16} aria-hidden="true" />
      </button>
      <span className="list-page-announcement" role="status">
        Страница {page} из {pageCount}
      </span>
    </nav>
  );
}
