import { LoaderCircle } from "lucide-react";

/** Показывает индикатор ожидания данных страницы. */
export function Loading() {
  return (
    <div className="loading" role="status">
      <LoaderCircle className="spin" size={24} />
      <span>Загружаем…</span>
    </div>
  );
}
