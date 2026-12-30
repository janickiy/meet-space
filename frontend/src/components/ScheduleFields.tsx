import { localSchedule } from "../collaboration";

/**
 * ScheduleFields показывает управляемые поля локального времени и плановой длительности встречи.
 *
 * @args
 *   - value — локальные дата и время начала встречи.
 *   - onChange — обработчик изменения начала встречи.
 *   - duration — плановая длительность встречи в минутах.
 *   - onDuration — обработчик изменения длительности.
 *   - disabled — запрещает действие в текущем состоянии.
 *
 * @returns JSX-представление компонента для текущих свойств и состояния.
 */
export function ScheduleFields({
  value,
  onChange,
  duration,
  onDuration,
  disabled = false,
}: {
  value: string;
  onChange: /**
   * Обновляет дату и время начала встречи.
   *
   * @param value — Локальная дата и время из формы.
   */ (value: string) => void;
  duration: string;
  onDuration: /**
   * Обновляет длительность встречи.
   *
   * @param value — Продолжительность из поля ввода.
   */ (value: string) => void;
  disabled?: boolean;
}) {
  const utc = localSchedule(value);
  return (
    <div className="schedule-fields">
      <label className="field" htmlFor="scheduled-at">
        Дата и время
        <input
          id="scheduled-at"
          type="datetime-local"
          value={value}
          onChange={
            /**
             * onChange обрабатывает соответствующее событие интерфейса и изменяет состояние текущего действия.
             *
             * @args
             *   - event — проверенный конверт события комнаты.
             *
             * @returns вычисленное значение: onChange(event.target.value).
             */ (event) => onChange(event.target.value)
          }
          disabled={disabled}
        />
      </label>
      <p className="field-hint">
        Часовой пояс: {Intl.DateTimeFormat().resolvedOptions().timeZone}.{" "}
        {utc
          ? `Время UTC: ${utc.replace("T", " ").replace(".000Z", " UTC")}.`
          : "Укажите дату и время встречи."}
      </p>
      <label className="field" htmlFor="planned-duration">
        Плановая длительность, минуты{" "}
        <span className="muted">(необязательно)</span>
        <input
          id="planned-duration"
          type="number"
          min={1}
          max={1440}
          value={duration}
          onChange={
            /**
             * onChange обрабатывает соответствующее событие интерфейса и изменяет состояние текущего действия.
             *
             * @args
             *   - event — проверенный конверт события комнаты.
             *
             * @returns вычисленное значение: onDuration(event.target.value).
             */ (event) => onDuration(event.target.value)
          }
          disabled={disabled}
          placeholder="60"
        />
      </label>
    </div>
  );
}
