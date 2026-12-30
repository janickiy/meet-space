import { useEffect, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import type { InfiniteData, QueryClient } from "@tanstack/react-query";
import { api, ApiError } from "./api";
import type { FolderPage, FolderTarget, PersonalFolder } from "./types";

/**
 * Загружает личные папки пользователя.
 *
 * @param userId — Идентификатор пользователя.
 */
export function usePersonalFolders(userId: string | undefined) {
  return useQuery({
    queryKey: ["folders", userId],
    /**
     * Получает список папок с поддержкой отмены.
     *
     * @param signal — Сигнал отмены операции.
     */
    queryFn: ({ signal }) => api.folders(undefined, signal),
    enabled: !!userId,
    refetchInterval: 15000,
  });
}

/**
 * Обновляет количество, сохраняя состояние флажков для всех остальных целей.
 *
 * @param client — Клиент кэша запросов текущей сессии.
 * @param userId — Идентификатор пользователя.
 * @param folder — Данные выбранной папки.
 * @param target — Объект, который связывают с папкой.
 * @param present — Должен ли объект находиться в папке.
 */
export function updateFolder(
  client: QueryClient,
  userId: string,
  folder: PersonalFolder,
  target?: FolderTarget,
  present?: boolean,
) {
  for (const [key, data] of client.getQueriesData<{ items: PersonalFolder[] }>({
    queryKey: ["folders", userId],
  })) {
    if (!data) continue;
    const selected = key[2] as FolderTarget | undefined;
    const same =
      target && selected?.type === target.type && selected.id === target.id;
    client.setQueryData(key, {
      ...data,
      items: data.items.map((old) =>
        old.id === folder.id
          ? { ...folder, contains: same ? present : old.contains }
          : old,
      ),
    });
  }
  client.setQueryData(["folder", userId, folder.id], {
    status: "success",
    item: folder,
  });
}

/**
 * Помечает данные папок пользователя для обновления.
 *
 * @param client — Клиент кэша запросов текущей сессии.
 * @param userId — Идентификатор пользователя.
 */
export function invalidateFolders(client: QueryClient, userId: string) {
  return Promise.all(
    ["folders", "folder", "folder-items", "folder-candidates"].map((key) =>
      client.invalidateQueries({ queryKey: [key, userId] }),
    ),
  );
}
/**
 * Подтверждённая запись остаётся видимой, даже если последующее обновление происходит в автономном режиме.
 *
 * @param client — Клиент кэша запросов текущей сессии.
 * @param userId — Идентификатор пользователя.
 * @param folderId — Идентификатор папки.
 * @param target — Объект, который связывают с папкой.
 * @param present — Должен ли объект находиться в папке.
 */
export function updateFolderMapping(
  client: QueryClient,
  userId: string,
  folderId: string,
  target: FolderTarget,
  present: boolean,
) {
  client.setQueriesData<InfiniteData<FolderPage>>(
    { queryKey: ["folder-candidates", userId, folderId] },
    (data) =>
      data
        ? {
            ...data,
            pages: data.pages.map((page) => ({
              ...page,
              items: page.items.map((entry) =>
                entry.type === target.type && entry.item.id === target.id
                  ? { ...entry, inFolder: present }
                  : entry,
              ),
            })),
          }
        : data,
  );
  if (!present)
    client.setQueriesData<InfiniteData<FolderPage>>(
      { queryKey: ["folder-items", userId, folderId] },
      (data) =>
        data
          ? {
              ...data,
              pages: data.pages.map((page) => ({
                ...page,
                items: page.items.filter(
                  (entry) =>
                    entry.type !== target.type || entry.item.id !== target.id,
                ),
              })),
            }
          : data,
    );
}
/**
 * Распознаёт ошибку потери доступа к папке.
 *
 * @param error — Ошибка операции.
 */
export function folderAccessDenied(error: unknown) {
  return error instanceof ApiError && [403, 404].includes(error.status);
}
/**
 * Синхронно удаляет известные отозванные превью; недоступные значения сбрасываются.
 *
 * @param client — Клиент кэша запросов текущей сессии.
 * @param userId — Идентификатор пользователя.
 * @param target — Объект, который связывают с папкой.
 */
export function purgeFolderTarget(
  client: QueryClient,
  userId: string,
  target: FolderTarget,
) {
  for (const key of ["folder-items", "folder-candidates"]) {
    void client.cancelQueries({ queryKey: [key, userId] });
    client.setQueriesData<InfiniteData<FolderPage>>(
      { queryKey: [key, userId] },
      (data) =>
        data
          ? {
              ...data,
              pages: data.pages.map((page) => ({
                ...page,
                items: page.items.filter(
                  (entry) =>
                    entry.type !== target.type || entry.item.id !== target.id,
                ),
              })),
            }
          : data,
    );
  }
  // Отмененный элемент может принадлежать к выгруженной папке; никогда не выдумывайте его
  // количество.
  void client.resetQueries({ queryKey: ["folders", userId] });
  void client.resetQueries({ queryKey: ["folder", userId] });
  void invalidateFolders(client, userId);
}
/**
 * Удаляет недоступную папку из кэша пользователя.
 *
 * @param client — Клиент кэша запросов текущей сессии.
 * @param userId — Идентификатор пользователя.
 * @param folderId — Идентификатор папки.
 */
export function purgeFolder(
  client: QueryClient,
  userId: string,
  folderId: string,
) {
  for (const key of ["folder", "folder-items", "folder-candidates"]) {
    void client.cancelQueries({ queryKey: [key, userId, folderId] });
    client.removeQueries({ queryKey: [key, userId, folderId] });
  }
  void client.resetQueries({ queryKey: ["folders", userId] });
}
/**
 * Откладывает обновление поиска до паузы во вводе.
 *
 * @param text — Исходный текст.
 */
export function useFolderSearch(text: string) {
  const [search, setSearch] = useState(text.trim());
  useEffect(() => {
    const timer = setTimeout(() => setSearch(text.trim()), 300);
    return () => clearTimeout(timer);
  }, [text]);
  return search;
}
/** Отслеживает видимость страницы для обновления папок. */
export function useFolderVisibility() {
  const [visible, setVisible] = useState(
    () => document.visibilityState !== "hidden",
  );
  useEffect(() => {
    /** Сверяет видимость вкладки с состоянием документа. */
    const update = () => setVisible(document.visibilityState !== "hidden");
    document.addEventListener("visibilitychange", update);
    return () => document.removeEventListener("visibilitychange", update);
  }, []);
  return visible;
}
/** Управляет отменой запросов к содержимому папок. */
export function useFolderRequest() {
  const controller = useRef<AbortController | null>(null);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      controller.current?.abort();
    };
  }, []);
  return {
    mounted,
    /** Отменяет предыдущий запрос и создаёт сигнал для следующего. */
    signal: () => {
      controller.current?.abort();
      controller.current = new AbortController();
      return controller.current.signal;
    },
  };
}
