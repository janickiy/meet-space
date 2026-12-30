export const listPageSize = 10;

/**
 * Вычисляет доступные ссылки пагинации вокруг текущей страницы.
 *
 * @param current — Номер активной страницы.
 * @param pages — Общее число страниц.
 */
export function pageLinks(current: number, pages: number): (number | string)[] {
  if (pages <= 5) return Array.from({ length: pages }, (_, index) => index + 1);
  if (current <= 2) return [1, 2, 3, "after", pages];
  if (current >= pages - 1) return [1, "before", pages - 2, pages - 1, pages];
  const links: (number | string)[] = [1];
  if (current > 3) links.push("before");
  links.push(current - 1, current, current + 1);
  if (current < pages - 2) links.push("after");
  links.push(pages);
  return links;
}
