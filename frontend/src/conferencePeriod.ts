export type ConferencePeriod = "all" | "7" | "30" | "90";

/**
 * Вычисляет включительные границы периода по местным календарным датам.
 *
 * @param period — Число дней с учётом сегодняшнего дня или весь период.
 * @param now — Текущий момент для расчёта.
 */
export function conferencePeriodRange(
  period: ConferencePeriod,
  now = new Date(),
): { from: string; to: string } {
  if (period === "all") return { from: "", to: "" };
  const start = new Date(now);
  start.setDate(start.getDate() - Number(period) + 1);
  return { from: localDate(start), to: localDate(now) };
}

/**
 * Форматирует местную дату для поля ввода без перевода в UTC.
 *
 * @param date — Дата в местном часовом поясе.
 */
function localDate(date: Date): string {
  return `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, "0")}-${String(date.getDate()).padStart(2, "0")}`;
}
