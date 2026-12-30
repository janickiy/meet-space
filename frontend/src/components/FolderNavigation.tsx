import { lazy, Suspense, useState } from "react";
import { NavLink } from "react-router";
import { Folder, FolderPlus, RefreshCw } from "lucide-react";
import { usePersonalFolders } from "../folders";

const FolderManageModal = lazy(() =>
  import("./FolderModals").then(({ FolderManageModal }) => ({
    default: FolderManageModal,
  })),
);

/**
 * Выводит личные папки в боковой навигации.
 *
 * @param userId — Идентификатор пользователя.
 * @param onNavigate — Переход к выбранному разделу.
 * @param onBeginCreate — Открытие формы создания папки.
 */
export function FolderNavigation({
  userId,
  onNavigate,
  onBeginCreate,
}: {
  userId: string;
  onNavigate: () => void;
  onBeginCreate: (trigger: HTMLButtonElement) => HTMLElement;
}) {
  const folders = usePersonalFolders(userId);
  const [createOpener, setCreateOpener] = useState<HTMLElement | null>(null);
  const limitReached = (folders.data?.items.length ?? 0) >= 100;

  return (
    <>
      <p className="sidebar-caption sidebar-personal-caption">
        Личное пространство
      </p>
      <nav
        className="sidebar-nav sidebar-folder-nav"
        aria-label="Личное пространство"
        aria-busy={folders.isPending || undefined}
      >
        {folders.data?.items.map((folder) => (
          <NavLink
            key={folder.id}
            to={`/folders/${folder.id}`}
            end
            title={folder.name}
            onClick={onNavigate}
            className={({ isActive }) =>
              isActive ? "nav-item nav-active" : "nav-item"
            }
          >
            <Folder size={22} aria-hidden="true" />
            <span className="sidebar-folder-label">{folder.name}</span>
          </NavLink>
        ))}
        {folders.isError && (
          <button
            type="button"
            className="nav-item sidebar-folder-action"
            title="Повторить загрузку папок"
            disabled={folders.isFetching}
            onClick={() => void folders.refetch()}
          >
            <RefreshCw size={22} aria-hidden="true" />
            <span className="sidebar-folder-label">Повторить загрузку</span>
          </button>
        )}
        <button
          type="button"
          className="nav-item sidebar-folder-action"
          aria-haspopup="dialog"
          title={limitReached ? "Доступно до 100 папок" : "Новая папка"}
          disabled={!folders.data || limitReached}
          onClick={(event) => {
            setCreateOpener(onBeginCreate(event.currentTarget));
          }}
        >
          <FolderPlus size={22} aria-hidden="true" />
          <span className="sidebar-folder-label">Новая папка</span>
        </button>
      </nav>
      {createOpener && (
        <Suspense fallback={null}>
          <FolderManageModal
            mode="create"
            onClose={() => setCreateOpener(null)}
            returnFocus={() =>
              createOpener.matches(":disabled")
                ? document.getElementById("workspace-main")
                : createOpener
            }
          />
        </Suspense>
      )}
    </>
  );
}
