import { useState, type ReactNode } from "react";
import { ChevronDown, type LucideIcon } from "lucide-react";

/**
 * Выводит раскрываемую карточку с описанием и доступными действиями.
 *
 * @param className — Дополнительные классы оформления.
 * @param icon — Значок в заголовке карточки (локальное имя Icon).
 * @param title — Заголовок элемента.
 * @param description — Пояснение под заголовком.
 * @param initiallyOpen — Развернуть карточку при первом показе.
 * @param onClose — Обработчик закрытия.
 * @param children — Вложенное содержимое компонента.
 */
export function SecurityRow({
  className,
  icon: Icon,
  title,
  description,
  initiallyOpen = false,
  onClose,
  children,
}: {
  className?: string;
  icon: LucideIcon;
  title: string;
  description: string;
  initiallyOpen?: boolean;
  onClose?: () => void;
  children: ReactNode;
}) {
  const [open, setOpen] = useState(initiallyOpen);
  return (
    <details
      className={className ? `security-row ${className}` : "security-row"}
      open={open}
      onToggle={(event) => {
        const expanded = event.currentTarget.open;
        setOpen(expanded);
        if (!expanded) onClose?.();
      }}
    >
      <summary>
        <span className="security-icon">
          <Icon size={21} aria-hidden="true" />
        </span>
        <span>
          <strong>{title}</strong>
          <span className="security-description">{description}</span>
        </span>
        <ChevronDown
          className="security-chevron"
          size={18}
          aria-hidden="true"
        />
      </summary>
      {open && <div className="security-row-content">{children}</div>}
    </details>
  );
}
