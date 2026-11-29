import type { ComponentPropsWithoutRef } from "react";
import "./switch.css";

type SwitchProps = Omit<
  ComponentPropsWithoutRef<"input">,
  "type" | "role" | "className"
>;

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
