import type { ReactNode } from "react";
import {
  DownloadSection,
  InstallSection,
  LandingFooter,
  LandingHeader,
  SelfHostedSection,
} from "./Landing";

/**
 * Оборачивает содержимое общей навигацией сайта.
 *
 * @param children — Вложенное содержимое компонента.
 * @param reloadLinks — Выполнять полную загрузку страницы при переходе.
 * @param showAccountLinks — Показывать ссылки на вход и аккаунт.
 */
export function MarketingPage({
  children,
  reloadLinks,
  showAccountLinks,
}: {
  children: ReactNode;
  reloadLinks?: boolean;
  showAccountLinks?: boolean;
}) {
  return (
    <div className="lp-site">
      <a className="lp-skip" href="#main">
        Перейти к содержимому
      </a>
      <LandingHeader
        reloadLinks={reloadLinks}
        showAccountLinks={showAccountLinks}
      />
      <main id="main" tabIndex={-1}>
        {children}
      </main>
      <LandingFooter
        reloadLinks={reloadLinks}
        showAccountLinks={showAccountLinks}
      />
    </div>
  );
}

/** Показывает страницу загрузки приложений. */
export function DownloadPage() {
  return (
    <MarketingPage>
      <DownloadSection standalone />
    </MarketingPage>
  );
}

/** Представляет возможности самостоятельного размещения MeetSpace. */
export function SelfHostedOverview() {
  return (
    <MarketingPage>
      <SelfHostedSection standalone />
      <InstallSection />
    </MarketingPage>
  );
}
