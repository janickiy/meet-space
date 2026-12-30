import { useCallback, useEffect, useRef, useState } from "react";
import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import {
  ArrowDown,
  ArrowUp,
  Folder,
  FolderPlus,
  Pencil,
  Plus,
  Search,
  Trash2,
} from "lucide-react";
import { api } from "../api";
import { useAuth } from "../auth";
import {
  folderAccessDenied,
  invalidateFolders,
  purgeFolder,
  updateFolder,
  updateFolderMapping,
  useFolderRequest,
  useFolderVisibility,
  usePersonalFolders,
} from "../folders";
import type { FolderItem, FolderItemFilters, PersonalFolder } from "../types";
import { Button, ErrorNotice } from "../components/ui";
import { MessagingSkeleton } from "../components/MessagingSkeleton";
import { ItemActions } from "../components/ItemActions";
import { FolderManageModal } from "../components/FolderModals";
import { FolderPicker } from "../components/FolderPicker";
import {
  FolderItemLabel,
  FolderItemPicker,
  folderItemHref,
  folderItemName,
  folderItemTarget,
} from "../components/FolderItems";
import "./folders-page.css";

type Management = {
  mode: "rename" | "delete";
  folder: PersonalFolder;
};
/** Выбирает экран списка или содержимого папки. */
export function FoldersPage() {
  const { id } = useParams();
  const { user } = useAuth();
  return id ? <FolderDetail key={`${user?.id}:${id}`} id={id} /> : null;
}
/**
 * Загружает папку и управляет её содержимым.
 *
 * @param id — Идентификатор папки.
 */
function FolderDetail({ id }: { id: string }) {
  const { user } = useAuth();
  const client = useQueryClient();
  const navigate = useNavigate();
  const request = useFolderRequest();
  const orderRequest = useFolderRequest();
  const visible = useFolderVisibility();
  const gate = useRef(false);
  const orderGate = useRef(false);
  const folders = usePersonalFolders(user?.id).data?.items || [];
  const folderIndex = folders.findIndex((folder) => folder.id === id);
  const order = useMutation({
    /**
     * Сохраняет новый порядок папок.
     *
     * @param ids — Идентификаторы папок в новом порядке.
     */
    mutationFn: (ids: string[]) => api.orderFolders(ids, orderRequest.signal()),
    /**
     * Применяет подтверждённый порядок папок.
     *
     * @param items — Элементы текущего списка.
     */
    onSuccess: ({ items }) => {
      if (!orderRequest.mounted.current || !user) return;
      client.setQueryData(["folders", user.id], { status: "success", items });
      void invalidateFolders(client, user.id);
    },
    /** Завершает перестановку папок. */
    onSettled: () => {
      orderGate.current = false;
    },
  });
  /**
   * Перемещает папку на заданное число позиций.
   *
   * @param step — Направление и величина смещения в списке.
   */
  function moveFolder(step: -1 | 1) {
    const target = folderIndex + step;
    if (
      orderGate.current ||
      folderIndex < 0 ||
      target < 0 ||
      target >= folders.length
    )
      return;
    const ids = folders.map((folder) => folder.id);
    [ids[folderIndex], ids[target]] = [ids[target], ids[folderIndex]];
    orderGate.current = true;
    order.mutate(ids);
  }
  const [params, setParams] = useSearchParams();
  const type = (
    ["conversation", "conference"].includes(params.get("type") || "")
      ? params.get("type")
      : "all"
  ) as FolderItemFilters["type"];
  const paramSearch = params.get("search") || "";
  const [text, setText] = useState(paramSearch);
  useEffect(() => setText(paramSearch), [paramSearch]);
  useEffect(() => {
    const timer = setTimeout(() => {
      const next = new URLSearchParams(params);
      if (text.trim()) next.set("search", text.trim());
      else next.delete("search");
      if (next.toString() !== params.toString())
        setParams(next, { replace: true });
    }, 300);
    return () => clearTimeout(timer);
  }, [text, params, setParams]);
  const [manage, setManage] = useState<Management | null>(null),
    [adding, setAdding] = useState(false),
    [mapping, setMapping] = useState<FolderItem | null>(null);
  /** Удаляет недоступную папку из кэша и возвращает к списку. */
  const unavailable = useCallback(() => {
    if (user) purgeFolder(client, user.id, id);
    setManage(null);
    setAdding(false);
    setMapping(null);
    navigate("/", { replace: true });
  }, [user, client, id, navigate]);
  const meta = useQuery({
    queryKey: ["folder", user?.id, id],
    /**
     * Загружает сведения о текущей папке.
     *
     * @param signal — Сигнал отмены операции.
     */
    queryFn: ({ signal }) => api.folder(id, signal),
    refetchInterval: visible ? 15000 : false,
    /**
     * Проверяет возможность повторного запроса папки.
     *
     * @param count — Число предыдущих неудачных попыток.
     * @param error — Ошибка операции.
     */
    retry: (count, error) => !folderAccessDenied(error) && count < 2,
  });
  const entries = useInfiniteQuery({
    queryKey: [
      "folder-items",
      user?.id,
      id,
      { type, search: params.get("search") || "" },
    ],
    initialPageParam: undefined as string | undefined,
    /**
     * Загружает часть содержимого папки.
     *
     * @param pageParam — Курсор запрашиваемой страницы.
     * @param signal — Сигнал отмены операции.
     */
    queryFn: ({ pageParam, signal }) =>
      api.folderItems(
        id,
        { type, search: params.get("search") || "" },
        pageParam,
        signal,
      ),
    /**
     * Возвращает курсор следующей страницы объектов.
     *
     * @param page — Полученная страница результатов.
     */
    getNextPageParam: (page) => page.nextCursor || undefined,
    enabled: !!meta.data && !folderAccessDenied(meta.error),
    refetchInterval: visible ? 15000 : false,
    /**
     * Проверяет возможность повтора загрузки содержимого.
     *
     * @param count — Число предыдущих неудачных попыток.
     * @param error — Ошибка операции.
     */
    retry: (count, error) => !folderAccessDenied(error) && count < 2,
  });
  const denied =
    folderAccessDenied(meta.error) || folderAccessDenied(entries.error);
  useEffect(() => {
    if (denied) unavailable();
  }, [denied, unavailable]);
  const remove = useMutation({
    /**
     * Исключает выбранный объект из папки.
     *
     * @param entry — Элемент личной папки.
     */
    mutationFn: (entry: FolderItem) =>
      api.setFolderItem(id, folderItemTarget(entry), false, request.signal()),
    /**
     * Обновляет содержимое после исключения объекта.
     *
     * @param item — Обновлённая сервером папка.
     * @param entry — Элемент личной папки.
     */
    onSuccess: async ({ item }, entry) => {
      if (!request.mounted.current || !user) return;
      const target = folderItemTarget(entry);
      updateFolder(client, user.id, item, target, false);
      updateFolderMapping(client, user.id, id, target, false);
      await invalidateFolders(client, user.id);
    },
    /**
     * Обрабатывает ошибку удаления объекта из папки.
     *
     * @param error — Ошибка операции.
     */
    onError: (error) => {
      if (request.mounted.current && folderAccessDenied(error)) unavailable();
    },
    /** Разрешает следующую операцию с содержимым. */
    onSettled: () => {
      gate.current = false;
    },
  });
  const folder = denied ? undefined : meta.data?.item;
  const items = denied
    ? []
    : Array.from(
        new Map(
          (entries.data?.pages.flatMap((page) => page.items) || []).map(
            (entry) => [`${entry.type}:${entry.item.id}`, entry],
          ),
        ).values(),
      );
  return (
    <section
      className="folders-page folder-detail"
      aria-label="Содержимое папки"
    >
      <header className="folders-heading">
        <div>
          <h1>{folder?.name || "Папка"}</h1>
          {folder && (
            <p className="muted">
              {folder.conversationCount} чатов · {folder.conferenceCount} встреч
            </p>
          )}
        </div>
        {folder && (
          <ItemActions
            label={`Действия с папкой: ${folder.name}`}
            actions={[
              {
                label: "Добавить чаты и встречи",
                icon: <Plus size={18} aria-hidden="true" />,
                /** Открывает выбор новых объектов. */
                run: () => setAdding(true),
              },
              {
                label: "Переименовать",
                icon: <Pencil size={18} aria-hidden="true" />,
                /** Открывает переименование текущей папки. */
                run: () => setManage({ mode: "rename", folder }),
                disabled: order.isPending,
              },
              {
                label: "Переместить выше",
                icon: <ArrowUp size={18} aria-hidden="true" />,
                /** Перемещает папку выше. */
                run: () => moveFolder(-1),
                disabled: folderIndex <= 0 || order.isPending,
              },
              {
                label: "Переместить ниже",
                icon: <ArrowDown size={18} aria-hidden="true" />,
                /** Перемещает папку ниже. */
                run: () => moveFolder(1),
                disabled:
                  folderIndex < 0 ||
                  folderIndex === folders.length - 1 ||
                  order.isPending,
              },
              {
                label: "Удалить папку",
                icon: <Trash2 size={18} aria-hidden="true" />,
                /** Открывает подтверждение удаления папки. */
                run: () => setManage({ mode: "delete", folder }),
                danger: true,
                disabled: order.isPending,
              },
            ]}
          />
        )}
      </header>
      <ErrorNotice error={meta.error || order.error} />
      {meta.isError && !denied && (
        <Button variant="outline" onClick={() => void meta.refetch()}>
          Повторить загрузку
        </Button>
      )}
      {meta.isPending && <MessagingSkeleton />}
      {folder && (
        <>
          <div className="folder-toolbar">
            <div
              className="folder-candidate-filters"
              role="group"
              aria-label="Тип элементов папки"
            >
              {(
                [
                  ["all", "Все"],
                  ["conference", "Встречи"],
                  ["conversation", "Чаты"],
                ] as const
              ).map(([value, label]) => (
                <button
                  key={value}
                  type="button"
                  aria-pressed={type === value}
                  onClick={() => {
                    const next = new URLSearchParams(params);
                    if (value === "all") next.delete("type");
                    else next.set("type", value);
                    setParams(next);
                  }}
                >
                  {label}
                </button>
              ))}
            </div>
            <label className="folder-detail-search">
              <Search size={18} aria-hidden="true" />
              <input
                aria-label="Поиск в папке"
                value={text}
                placeholder="Найти в папке"
                onChange={(event) => setText(event.target.value)}
              />
            </label>
          </div>
          <ErrorNotice error={entries.error || remove.error} />
          {entries.isError && !denied && (
            <Button variant="outline" onClick={() => void entries.refetch()}>
              Повторить загрузку
            </Button>
          )}
          {entries.isPending && <MessagingSkeleton />}
          {(["conference", "conversation"] as const).map((kind) => {
            const section = items.filter((entry) => entry.type === kind);
            return (
              section.length > 0 && (
                <section
                  className="folder-item-section"
                  key={kind}
                  aria-label={
                    kind === "conference" ? "Встречи в папке" : "Чаты в папке"
                  }
                >
                  <h2>
                    {kind === "conference" ? "Встречи" : "Чаты"}{" "}
                    <span>{section.length}</span>
                  </h2>
                  <div className="folder-list">
                    {section.map((entry) => (
                      <div
                        className="folder-row"
                        key={`${entry.type}:${entry.item.id}`}
                      >
                        <Link
                          className="folder-link"
                          to={folderItemHref(entry)}
                        >
                          <FolderItemLabel entry={entry} />
                        </Link>
                        <ItemActions
                          label={`Действия с элементом: ${folderItemName(entry)}`}
                          actions={[
                            {
                              label: "Добавить в папку",
                              icon: <FolderPlus size={18} aria-hidden="true" />,
                              /** Открывает выбор папок для объекта. */
                              run: () => setMapping(entry),
                              disabled: remove.isPending,
                            },
                            {
                              label: "Удалить из папки",
                              icon: <Trash2 size={18} aria-hidden="true" />,
                              danger: true,
                              disabled: remove.isPending,
                              /** Запускает исключение объекта из текущей папки. */
                              run: () => {
                                if (gate.current) return;
                                gate.current = true;
                                remove.mutate(entry);
                              },
                            },
                          ]}
                        />
                      </div>
                    ))}
                  </div>
                </section>
              )
            );
          })}
          {!entries.isPending && !entries.isError && !items.length && (
            <div className="folder-empty">
              <Folder size={48} aria-hidden="true" />
              <h2>
                {params.get("search")
                  ? "Ничего не найдено"
                  : "В этой папке пока ничего нет"}
              </h2>
              <p>
                {params.get("search")
                  ? "Попробуйте другое название."
                  : "Добавьте чаты или встречи через меню папки."}
              </p>
            </div>
          )}
          {entries.hasNextPage && (
            <Button
              variant="outline"
              busy={entries.isFetchingNextPage}
              onClick={() => void entries.fetchNextPage()}
            >
              Ещё элементы
            </Button>
          )}
        </>
      )}
      {manage && (
        <FolderManageModal
          {...manage}
          onClose={() => setManage(null)}
          onDeleted={unavailable}
        />
      )}
      {adding && folder && (
        <FolderItemPicker
          folderId={id}
          onClose={() => setAdding(false)}
          onUnavailable={unavailable}
        />
      )}
      {mapping && folder && (
        <FolderPicker
          target={folderItemTarget(mapping)}
          onClose={() => setMapping(null)}
        />
      )}
    </section>
  );
}
