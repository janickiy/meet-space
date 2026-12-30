import type { ComponentPropsWithoutRef } from "react";
import "./switch.css";

type SwitchProps = Omit<
  ComponentPropsWithoutRef<"input">,
  "type" | "role" | "className"
>;

/**
 * Выводит переключатель со свойствами поля ввода.
 *
 * @param props — Атрибуты переключателя и обработчик изменения.
 */
export function Switch(props: SwitchProps) {
  return (
    <span className="ui-switch">
      <input
        {...props}
        className="ui-switch-input"
        type="checkbox"
        role="switch"
      />
      <span className="ui-switch-track" aria-hidden="true" />
    </span>
  );
}
