// Copyright 2026 Alexander Yanitskiy
// Контакты автора: см. NOTICE в корне проекта.
// SPDX-License-Identifier: Apache-2.0

import { useEffect } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { App } from "./App";
import { ApiError } from "./api";
import { AppearanceProvider } from "./appearance";
import { AuthProvider } from "./auth";
import { installRecordingAudioUnlock } from "./recordingAnnouncement";

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 10000,
      retry: (count, error) =>
        !(
          error instanceof ApiError &&
          error.status >= 400 &&
          error.status < 500
        ) && count < 1,
    },
    mutations: { retry: false },
  },
});

export default function WorkspaceApp() {
  useEffect(installRecordingAudioUnlock, []);

  return (
    <QueryClientProvider client={queryClient}>
      <AuthProvider>
        <AppearanceProvider>
          <App />
        </AppearanceProvider>
      </AuthProvider>
    </QueryClientProvider>
  );
}
