// Copyright 2026 Alexander Yanitskiy
// Контакты автора: см. NOTICE в корне проекта.
// SPDX-License-Identifier: Apache-2.0

import { lazy, StrictMode, Suspense } from "react";
import { createRoot, hydrateRoot } from "react-dom/client";
import { BrowserRouter, useLocation } from "react-router";
import "@fontsource/inter/latin-400.css";
import "@fontsource/inter/latin-500.css";
import "@fontsource/inter/latin-600.css";
import "@fontsource/inter/latin-700.css";
import "@fontsource/inter/cyrillic-400.css";
import "@fontsource/inter/cyrillic-500.css";
import "@fontsource/inter/cyrillic-600.css";
import "@fontsource/inter/cyrillic-700.css";
import "./styles.css";
import "./accessibility.css";
import "./tokens.css";
import "./workspace.css";
import "./appearance.css";
import { AppErrorBoundary } from "./components/AppErrorBoundary";
import { installClientTelemetry } from "./clientTelemetry";
import { Loading } from "./components/Loading";
import { PublicMetadata } from "./landing/PublicMetadata";
import { publicPath } from "./landing/metadata";
import { MARKETING_ONLY } from "./landing/application";

const PublicPage = lazy(() =>
  import("./landing/PublicPage").then((module) => ({
    default: module.PublicPage,
  })),
);
const WorkspaceApp = lazy(() => import("./WorkspaceApp"));

const stopTelemetry = installClientTelemetry();
if (import.meta.hot) import.meta.hot.dispose(stopTelemetry);

/** Выбирает публичную страницу или рабочее пространство по маршруту. */
function ApplicationBootstrap() {
  const { pathname } = useLocation();
  const path = publicPath(pathname);
  if (path && (MARKETING_ONLY || path !== "/")) {
    return (
      <>
        <PublicMetadata />
        <Suspense fallback={<Loading />}>
          <PublicPage path={path} />
        </Suspense>
      </>
    );
  }
  return (
    <Suspense fallback={<Loading />}>
      <WorkspaceApp />
    </Suspense>
  );
}

const application = (
  <StrictMode>
    <AppErrorBoundary>
      <BrowserRouter>
        <ApplicationBootstrap />
      </BrowserRouter>
    </AppErrorBoundary>
  </StrictMode>
);
const container = document.getElementById("root")!;
if (
  container.dataset.prerenderPath &&
  (MARKETING_ONLY || container.dataset.prerenderPath !== "/") &&
  container.dataset.prerenderPath === publicPath(window.location.pathname)
) {
  hydrateRoot(container, application);
} else {
  createRoot(container).render(application);
}
