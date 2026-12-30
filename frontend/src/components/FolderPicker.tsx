import { useEffect, useRef, useState } from "react";
import {
  useIsMutating,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { useLocation, useNavigate } from "react-router";
import { Bell, BellOff, FolderPlus, Info, LogOut } from "lucide-react";
import { api, ApiError } from "../api";
import { useAuth } from "../auth";
import { observeConversationNotifications } from "../conversationNotifications";
import { revokePersonalConversation } from "../personalRealtime";
import {
  folderAccessDenied,
  invalidateFolders,
  purgeFolderTarget,
  purgeFolder,
  updateFolder,
  updateFolderMapping,
  useFolderRequest,
} from "../folders";
import type {
  FolderTarget,
  GroupConversation,
  PersonalConversation,
  PersonalFolder,
} from "../types";
import { Button, ErrorNotice, Loading, Modal } from "./ui";
import { FolderNameForm } from "./FolderModals";
import { ItemActions } from "./ItemActions";
import { DirectConversationActions } from "./DirectConversationActions";
import { GroupInfoModal } from "./GroupChats";
import { personalInfoLink } from "../navigation";
import "./folders.css";

/**
 * Каждый флажок — это идемпотентная запись при сопоставлении; папки никогда не предоставляют доступ.
 *
 * @param target — Объект, который связывают с папкой.
 * @param onClose — Обработчик закрытия.
 * @param returnFocus — Элемент для возврата фокуса после закрытия.
 */
export function FolderPicker({
  target,
  onClose,
  returnFocus,
}: {
  target: FolderTarget;
  onClose: () => void;
  returnFocus?: () => HTMLElement | null;
}) {
  const { user } = useAuth();
  return (
    <FolderPickerContent
      key={`${user?.id}:${target.type}:${target.id}`}
      target={target}
      onClose={onClose}
      returnFocus={returnFocus}
    />
  );
}
/**
 * Показывает папки и управляет привязкой выбранного объекта.
 *
 * @param target — Объект, который связывают с папкой.
 * @param onClose — Обработчик закрытия.
 * @param returnFocus — Элемент для возврата фокуса после закрытия.
 */
function FolderPickerContent({
  target,
  onClose,
  returnFocus,
}: {
  target: FolderTarget;
  onClose: () => void;
  returnFocus?: () => HTMLElement | null;
}) {
  const { user } = useAuth();
  const client = useQueryClient();
  const request = useFolderRequest();
  const gate = useRef(false);
  const [creating, setCreating] = useState(false);
  const [pending, setPending] = useState<{
    id: string;
    present: boolean;
  } | null>(null);
  const [search, setSearch] = useState("");
  const folders = useQuery({
    queryKey: ["folders", user?.id, target],
    /**
     * Запрашивает папки с отметкой о наличии объекта.
     *
     * @param signal — Сигнал отмены операции.
     */
    queryFn: ({ signal }) => api.folders(target, signal),
    retry: false,
  });
  const denied = folderAccessDenied(folders.error);
  useEffect(() => {
    if (denied && user) {
      purgeFolderTarget(client, user.id, target);
      onClose();
    }
  }, [denied, client, user, target, onClose]);
  const write = useMutation({
    /**
     * Добавляет объект в папку или исключает его.
     *
     * @param id — Идентификатор папки.
     * @param present — Должен ли объект находиться в папке.
     */
    mutationFn: ({ id, present }: { id: string; present: boolean }) =>
      api.setFolderItem(id, target, present, request.signal()),
    /**
     * Обновляет принадлежность объекта к папкам.
     *
     * @param item — Обновлённая сервером папка.
     * @param present — Должен ли объект находиться в папке.
     */
    onSuccess: async ({ item }, { present }) => {
      if (!request.mounted.current || !user) return;
      updateFolder(client, user.id, item, target, present);
      updateFolderMapping(client, user.id, item.id, target, present);
      await invalidateFolders(client, user.id);
    },
    /**
     * Уточняет состояние папок после неудачной операции.
     *
     * @param error — Ошибка операции.
     * @param id — Идентификатор папки.
     */
    onError: (error, { id }) => {
      if (!request.mounted.current || !user) return;
      if (error instanceof ApiError && error.status === 404) {
        purgeFolder(client, user.id, id);
        void folders.refetch();
      } else if (folderAccessDenied(error)) {
        purgeFolderTarget(client, user.id, target);
        void folders.refetch();
      }
    },
    /** Снимает блокировку выбора папки. */
    onSettled: () => {
      gate.current = false;
      if (request.mounted.current) setPending(null);
    },
  });
  /**
   * Применяет изменение к выбранной папке.
   *
   * @param id — Идентификатор папки.
   * @param present — Должен ли объект находиться в папке.
   */
  const select = (id: string, present: boolean) => {
    if (gate.current) return;
    gate.current = true;
    setPending({ id, present });
    write.mutate({ id, present });
  };
  /** Закрывает выбор папки. */
  const close = () => {
    if (gate.current) return;
    if (creating) setCreating(false);
    else onClose();
  };
  /**
   * Обрабатывает создание папки во время выбора.
   *
   * @param folder — Данные выбранной папки.
   */
  const added = (folder: PersonalFolder) => {
    setCreating(false);
    gate.current = false;
    select(folder.id, true);
  };
  const items = denied
    ? []
    : folders.data?.items.filter((folder) =>
        folder.name
          .toLocaleLowerCase()
          .includes(search.trim().toLocaleLowerCase()),
      ) || [];
  return (
    <Modal
      title={creating ? "Новая папка" : "Добавить в папку"}
      onClose={close}
      returnFocus={returnFocus}
      className="folder-modal"
    >
      {creating ? (
        <FolderNameForm
          busyGate={gate}
          onSaved={added}
          onCancel={() => setCreating(false)}
        />
      ) : (
        <>
          <p className="folder-hint">
            Можно выбрать несколько папок. Изменения сохраняются сразу.
          </p>
          <label className="field">
            Поиск папки
            <input
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              placeholder="Название папки"
            />
          </label>
          <ErrorNotice error={folders.error} />
          {folders.isError && (
            <Button variant="outline" onClick={() => void folders.refetch()}>
              Повторить загрузку
            </Button>
          )}
          {folders.isPending && <Loading />}
          <div
            className="folder-checkboxes"
            aria-busy={write.isPending || undefined}
          >
            {items.map((folder) => (
              <label key={folder.id}>
                <input
                  type="checkbox"
                  checked={
                    pending?.id === folder.id
                      ? pending.present
                      : folder.contains === true
                  }
                  disabled={write.isPending}
                  onChange={(event) => select(folder.id, event.target.checked)}
                />
                <span>
                  <strong>{folder.name}</strong>
                  <small>{folder.itemCount} элементов</small>
                </span>
              </label>
            ))}
            {!folders.isPending && !folders.isError && !items.length && (
              <p className="muted">
                {search ? "Папки не найдены." : "У вас пока нет папок."}
              </p>
            )}
          </div>
          <ErrorNotice error={write.error} />
          <div className="folder-picker-actions">
            <Button
              variant="outline"
              disabled={
                write.isPending || (folders.data?.items.length || 0) >= 100
              }
              onClick={() => setCreating(true)}
            >
              <FolderPlus size={18} aria-hidden="true" />
              Новая папка
            </Button>
            <Button disabled={write.isPending} onClick={close}>
              Готово
            </Button>
          </div>
        </>
      )}
    </Modal>
  );
}
/**
 * Выбирает меню действий для типа переписки.
 *
 * @param conversation — Сведения о текущей переписке.
 * @param onGroupInfo — Открытие сведений о группе.
 */
export function ConversationActions({
  conversation,
  onGroupInfo,
}: {
  conversation: PersonalConversation;
  onGroupInfo?: () => void;
}) {
  const { user } = useAuth();
  return conversation.type === "direct" ? (
    <DirectConversationActions
      key={conversation.id}
      conversation={conversation}
    />
  ) : (
    <FolderConversationActions
      key={`${user?.id}:${conversation.id}`}
      conversation={conversation}
      onGroupInfo={onGroupInfo}
    />
  );
}

/**
 * Личная настройка уведомлений группы и общий диалог выхода из неё.
 *
 * @param conversation — Сведения о текущей переписке.
 * @param onGroupInfo — Открытие сведений о группе.
 */
function FolderConversationActions({
  conversation,
  onGroupInfo,
}: {
  conversation: GroupConversation;
  onGroupInfo?: () => void;
}) {
  const { user } = useAuth();
  const client = useQueryClient();
  const location = useLocation();
  const navigate = useNavigate();
  const request = useFolderRequest();
  const gate = useRef(false);
  const mutationKey = ["group-notifications", conversation.id, user?.id];
  const otherBusy = useIsMutating({ mutationKey }) > 0;
  const [open, setOpen] = useState(false);
  const [leaving, setLeaving] = useState(false);
  const leaveTrigger = useRef<HTMLElement | null>(null);
  const notifications = useMutation({
    mutationKey,
    /**
     * Меняет состояние уведомлений переписки.
     *
     * @param enabled — Желаемое состояние уведомлений чата.
     */
    mutationFn: async (enabled: boolean) => {
      if (!request.mounted.current || !user)
        throw new DOMException("Операция отменена", "AbortError");
      const response = await api.setGroupNotifications(
        conversation.id,
        enabled,
        request.signal(),
      );
      if (
        response.item.id !== conversation.id ||
        response.item.type !== "group" ||
        typeof response.item.notificationsEnabled !== "boolean"
      )
        throw new ApiError(502, "Сервер вернул некорректный ответ.");
      return response;
    },
    /**
     * Сохраняет подтверждённую настройку в кэше.
     *
     * @param item — Запись переписки из кэша до обновления.
     */
    onSuccess: ({ item }) => {
      if (!request.mounted.current || !user) return;
      observeConversationNotifications(
        client,
        item.id,
        user.id,
        "group",
        item.notificationsEnabled!,
        true,
      );
      void client.invalidateQueries({ queryKey: ["personal-list", user.id] });
      void client.invalidateQueries({
        queryKey: ["personal-detail", item.id, user.id],
      });
      void invalidateFolders(client, user.id);
    },
    /**
     * Показывает ошибку изменения уведомлений.
     *
     * @param error — Ошибка операции.
     */
    onError: (error) => {
      if (!request.mounted.current || !user) return;
      if (folderAccessDenied(error)) {
        revokePersonalConversation(client, conversation.id, user.id);
        if (location.pathname === `/personal/${conversation.id}`)
          navigate(personalInfoLink("", location.search), { replace: true });
      }
    },
    /** Завершает переключение уведомлений. */
    onSettled: () => {
      gate.current = false;
    },
  });
  const busy = notifications.isPending || otherBusy;
  const muted = conversation.notificationsEnabled === false;
  return (
    <>
      <ItemActions
        label={`Действия с перепиской: ${conversation.name}`}
        actions={[
          {
            label: "Информация",
            icon: <Info size={19} aria-hidden="true" />,
            disabled: busy,
            run:
              onGroupInfo ||
              (() =>
                navigate(
                  personalInfoLink(
                    conversation.id,
                    location.pathname === `/personal/${conversation.id}`
                      ? location.search
                      : "",
                    true,
                  ),
                )),
          },
          {
            label: muted ? "Включить уведомления" : "Без уведомлений",
            icon: muted ? (
              <Bell size={19} aria-hidden="true" />
            ) : (
              <BellOff size={19} aria-hidden="true" />
            ),
            disabled: busy || !user,
            /** Переключает уведомления из меню чата. */
            run: () => {
              if (gate.current || busy) return;
              gate.current = true;
              notifications.mutate(muted);
            },
          },
          {
            label: "Добавить в папку",
            icon: <FolderPlus size={19} aria-hidden="true" />,
            disabled: busy,
            /** Открывает выбор папки. */
            run: () => setOpen(true),
          },
          {
            label: "Покинуть группу",
            icon: <LogOut size={19} aria-hidden="true" />,
            danger: true,
            disabled: busy,
            /** Запоминает точку возврата фокуса перед выходом из группы. */
            run: () => {
              leaveTrigger.current = document.activeElement as HTMLElement;
              setLeaving(true);
            },
          },
        ]}
      />
      <ErrorNotice error={notifications.error} />
      {notifications.isPending && (
        <span className="sr-only" role="status">
          Сохраняем настройки уведомлений…
        </span>
      )}
      {open && (
        <FolderPicker
          target={{ type: "conversation", id: conversation.id }}
          onClose={() => setOpen(false)}
        />
      )}
      {leaving && (
        <GroupInfoModal
          group={conversation}
          initialView="leave"
          onClose={() => setLeaving(false)}
          returnFocus={() => leaveTrigger.current}
        />
      )}
    </>
  );
}
