import {
  Fragment,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from "react";
import { MoreHorizontal } from "lucide-react";
import "./folders.css";

export interface ItemAction {
  label: string;
  icon?: ReactNode;
  run: () => void;
  disabled?: boolean;
  danger?: boolean;
  pressed?: boolean;
  separatorBefore?: boolean;
}

export interface ItemQuickReaction {
  emoji: string;
  label: string;
  selected: boolean;
  disabled?: boolean;
  run: () => void;
}

/**
 * Открывает доступное с клавиатуры меню действий и возвращает фокус к его кнопке.
 *
 * @param label — Подпись элемента.
 * @param actions — Команды, доступные в меню.
 * @param quickReactions — Набор реакций для быстрого выбора.
 * @param triggerIcon — Значок кнопки открытия меню.
 * @param triggerLabel — Доступное название кнопки открытия.
 * @param placement — Предпочтительное расположение элемента.
 * @param disabled — Заблокировано ли действие.
 */
export function ItemActions({
  label,
  actions,
  quickReactions = [],
  triggerIcon,
  triggerLabel,
  placement = "auto",
  disabled = false,
}: {
  label: string;
  actions: ItemAction[];
  quickReactions?: ItemQuickReaction[];
  triggerIcon?: ReactNode;
  triggerLabel?: string;
  placement?: "auto" | "top";
  disabled?: boolean;
}) {
  const id = useId();
  const root = useRef<HTMLDivElement>(null),
    trigger = useRef<HTMLButtonElement>(null),
    menu = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  const focused = useRef(false);
  const [position, setPosition] = useState<{ left: number; top: number }>();
  useLayoutEffect(() => {
    if (!open) {
      focused.current = false;
      return;
    }
    /** Размещает меню с учётом свободного места. */
    function place() {
      const anchor = trigger.current?.getBoundingClientRect(),
        popup = menu.current?.getBoundingClientRect();
      if (!anchor || !popup) return;
      setPosition({
        left: Math.max(
          16,
          Math.min(
            anchor.right - popup.width,
            window.innerWidth - popup.width - 16,
          ),
        ),
        top:
          placement !== "top" &&
          anchor.bottom + 8 + popup.height <= window.innerHeight - 16
            ? anchor.bottom + 8
            : Math.max(16, anchor.top - popup.height - 8),
      });
    }
    place();
    window.addEventListener("resize", place);
    window.addEventListener("scroll", place, true);
    return () => {
      window.removeEventListener("resize", place);
      window.removeEventListener("scroll", place, true);
    };
  }, [open, placement]);
  useLayoutEffect(() => {
    if (!open || !position || focused.current) return;
    menu.current
      ?.querySelector<HTMLElement>('[role^="menuitem"]:not(:disabled)')
      ?.focus();
    focused.current = true;
  }, [open, position]);
  useEffect(() => {
    if (!open) return;
    /**
     * Закрывает меню по нажатию снаружи.
     *
     * @param event — Событие указателя с координатами и целевым элементом.
     */
    const outside = (event: PointerEvent) => {
      if (!root.current?.contains(event.target as Node)) setOpen(false);
    };
    document.addEventListener("pointerdown", outside);
    return () => document.removeEventListener("pointerdown", outside);
  }, [open]);

  /**
   * Выполняет выбранную команду меню.
   *
   * @param run — Обработчик выбранной команды.
   */
  function choose(run: () => void) {
    setOpen(false);
    trigger.current?.focus();
    run();
  }

  /**
   * Обрабатывает клавиши навигации и выбора.
   *
   * @param event — Событие нажатия клавиши.
   */
  function key(event: KeyboardEvent<HTMLDivElement>) {
    if (disabled) return;
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      setOpen(false);
      trigger.current?.focus();
      return;
    }
    const horizontal = event.key === "ArrowLeft" || event.key === "ArrowRight";
    if (
      !horizontal &&
      !["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)
    )
      return;
    if (!open) {
      if (horizontal) return;
      event.preventDefault();
      setOpen(true);
      return;
    }

    const reactions = Array.from(
      menu.current?.querySelectorAll<HTMLButtonElement>(
        ".item-action-reactions > button:not(:disabled)",
      ) ?? [],
    );
    const rows = Array.from(
      menu.current?.querySelectorAll<HTMLButtonElement>(
        ".item-action-list > button:not(:disabled)",
      ) ?? [],
      (button) => [button],
    );
    if (reactions.length) rows.unshift(reactions);
    if (!rows.length) return;

    const active = document.activeElement as HTMLButtonElement;
    const rowIndex = rows.findIndex((row) => row.includes(active));
    const row = rows[rowIndex];
    if (horizontal && (!row || row.length < 2)) return;

    event.preventDefault();
    if (horizontal) {
      const step = event.key === "ArrowRight" ? 1 : -1;
      row[(row.indexOf(active) + step + row.length) % row.length]?.focus();
    } else if (event.key === "Home") {
      rows[0]?.[0]?.focus();
    } else if (event.key === "End") {
      rows.at(-1)?.at(-1)?.focus();
    } else {
      const step = event.key === "ArrowDown" ? 1 : -1;
      const nextRow =
        rowIndex < 0
          ? step === 1
            ? 0
            : rows.length - 1
          : (rowIndex + step + rows.length) % rows.length;
      rows[nextRow]?.[0]?.focus();
    }
  }
  return (
    <div
      className="item-actions"
      ref={root}
      onKeyDown={key}
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget)) setOpen(false);
      }}
    >
      <button
        ref={trigger}
        type="button"
        className={triggerLabel ? "button button-outline" : "icon-button"}
        disabled={disabled}
        aria-label={label}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onClick={() => setOpen(!open)}
      >
        {triggerLabel}
        {triggerIcon || <MoreHorizontal size={20} aria-hidden="true" />}
      </button>
      {open && (
        <div
          ref={menu}
          id={id}
          className="item-action-menu"
          role="menu"
          aria-label={label}
          style={position || { visibility: "hidden" }}
        >
          {quickReactions.length > 0 && (
            <div
              className="item-action-reactions"
              role="group"
              aria-label="Быстрые реакции"
            >
              {quickReactions.map((reaction) => (
                <button
                  key={reaction.emoji}
                  type="button"
                  role="menuitemcheckbox"
                  tabIndex={-1}
                  disabled={reaction.disabled}
                  aria-label={reaction.label}
                  aria-checked={reaction.selected}
                  title={reaction.label}
                  onClick={() => choose(reaction.run)}
                >
                  <span aria-hidden="true">{reaction.emoji}</span>
                </button>
              ))}
            </div>
          )}
          {actions.length > 0 && (
            <div className="item-action-list" role="presentation">
              {actions.map((action) => (
                <Fragment key={action.label}>
                  {action.separatorBefore && (
                    <div className="item-action-separator" role="separator" />
                  )}
                  <button
                    type="button"
                    role={
                      action.pressed === undefined
                        ? "menuitem"
                        : "menuitemcheckbox"
                    }
                    tabIndex={-1}
                    disabled={action.disabled}
                    aria-checked={action.pressed}
                    className={action.danger ? "item-action-danger" : undefined}
                    onClick={() => choose(action.run)}
                  >
                    {action.icon}
                    {action.label}
                  </button>
                </Fragment>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
