import { useState, type ReactNode } from "react";
import { ChevronDown, type LucideIcon } from "lucide-react";

export function SecurityRow({
  icon: Icon,
  title,
  description,
  initiallyOpen = false,
  onClose,
  children,
}: {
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
      className="security-row"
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
