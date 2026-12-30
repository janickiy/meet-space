import { Landing } from "../pages/Landing";
import { DocumentationPage } from "../pages/DocumentationPage";
import { DownloadPage, SelfHostedOverview } from "../pages/MarketingPages";
import { LegalPage } from "../pages/LegalPages";
import type { PublicPath } from "./metadata";

/**
 * Отображает публичную страницу без контекстов аккаунта, API и оформления.
 *
 * @param path — Путь к запрашиваемому ресурсу.
 */
export function PublicPage({ path }: { path: PublicPath }) {
  if (path === "/docs" || path.startsWith("/docs/")) {
    return (
      <DocumentationPage
        slug={
          path === "/docs"
            ? "overview"
            : path === "/docs/self-hosted"
              ? "installation"
              : path.slice("/docs/".length)
        }
      />
    );
  }
  switch (path) {
    case "/download":
      return <DownloadPage />;
    case "/self-hosted":
      return <SelfHostedOverview />;
    case "/privacy":
    case "/delete-account":
    case "/terms":
      return <LegalPage path={path} />;
    default:
      return <Landing />;
  }
}
