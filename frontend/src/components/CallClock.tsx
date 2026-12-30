import { useEffect, useState } from "react";

/**
 * Обновляет длительность разговора независимо от видеопотоков.
 *
 * @param startedAt — время начала разговора на сервере.
 * @param mode — в личном звонке показываем суммарные минуты, в конференции ещё и часы.
 */
export function CallClock({
  startedAt,
  mode,
}: {
  startedAt?: string | null;
  mode: "direct" | "conference";
}) {
  const start = Date.parse(startedAt || "");
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!Number.isFinite(start)) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [start]);
  if (!Number.isFinite(start)) return null;
  const seconds = Math.max(0, Math.floor((now - start) / 1000));
  const minutes = Math.floor(seconds / 60);
  const parts =
    mode === "direct"
      ? [minutes, seconds % 60]
      : [Math.floor(minutes / 60), minutes % 60, seconds % 60];
  const elapsed = parts.map((part) => String(part).padStart(2, "0")).join(":");
  if (mode === "direct")
    return (
      <time aria-label={`Длительность звонка: ${elapsed}`}>{elapsed}</time>
    );
  return (
    <span className="room-clock" aria-label="Длительность встречи">
      {elapsed}
    </span>
  );
}
