import { renderToString } from "react-dom/server";
import { Suspense } from "react";
import { MemoryRouter } from "react-router";
import { PublicPage } from "./landing/PublicPage";
import { pageMetadata, publicPath, socialMetadata } from "./landing/metadata";

export {
  PUBLIC_PATHS,
  PUBLIC_CANONICAL_PATHS,
  PUBLIC_SITE_ORIGIN,
} from "./landing/metadata";

/**
 * Экранирует текст для вставки в HTML.
 *
 * @param value — Текст, вставляемый в HTML.
 */
function escapeHtml(value: string): string {
  return value.replace(/[&<>"']/g, (character) => {
    const entities: Record<string, string> = {
      "&": "&amp;",
      "<": "&lt;",
      ">": "&gt;",
      '"': "&quot;",
      "'": "&#39;",
    };
    return entities[character];
  });
}

/**
 * Собирает разметку и метаданные публичной страницы.
 *
 * @param pathname — Путь текущей страницы.
 */
export function renderPublicPage(pathname: string) {
  const path = publicPath(pathname);
  if (!path) throw new Error(`No public page configured for ${pathname}`);
  const metadata = pageMetadata(path);
  const html = renderToString(
    <MemoryRouter initialEntries={[path]}>
      <Suspense>
        <PublicPage path={path} />
      </Suspense>
    </MemoryRouter>,
  );
  const head = [
    `<title>${escapeHtml(metadata.title)}</title>`,
    `<meta name="description" content="${escapeHtml(metadata.description)}" />`,
    ...(metadata.keywords.length
      ? [
          `<meta name="keywords" content="${escapeHtml(metadata.keywords.join(", "))}" />`,
        ]
      : []),
    `<meta name="robots" content="${metadata.robots}" />`,
    `<link rel="canonical" href="${escapeHtml(metadata.canonical!)}" />`,
    ...socialMetadata(metadata).map(
      ([property, content]) =>
        `<meta property="${property}" content="${escapeHtml(content)}" />`,
    ),
    `<script type="application/ld+json" data-public-metadata="true">${JSON.stringify(metadata.structuredData).replace(/</g, "\\u003c")}</script>`,
  ].join("\n    ");
  return { html, head, language: metadata.language };
}
