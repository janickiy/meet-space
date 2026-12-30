import { useEffect, useEffectEvent, useMemo, useRef, useState } from "react";
import { isAdmitted } from "../../collaboration";
import { meetingShortcut } from "../../conferenceShortcuts";
import type { useRealtime } from "../../realtime";
import type { Participant, PresenceParticipant } from "../../types";

const failed = "Не удалось изменить состояние руки. Попробуйте ещё раз.";

/**
 * Очередь общая для всех вкладок. Источником порядка служит снимок комнаты.
 *
 * @param state — Состояние подключения к комнате.
 * @param send — Отправка команды в комнату.
 * @param subscribe — Подписка на ответы комнаты.
 * @param membership — Данные и права текущего участника встречи.
 */
export function useRaisedHands(
  { state, send, subscribe }: ReturnType<typeof useRealtime>,
  membership: Participant,
) {
  const connection = state?.connectionId;
  const queue = useMemo(
    () =>
      (state?.participants ?? [])
        .filter(
          (p): p is PresenceParticipant & { handRaisedAt: number } =>
            p.online &&
            p.status === "joined" &&
            isAdmitted(p) &&
            Number.isSafeInteger(p.handRaisedAt) &&
            (p.handRaisedAt ?? 0) > 0,
        )
        .sort(
          (a, b) => a.handRaisedAt - b.handRaisedAt || a.id.localeCompare(b.id),
        ),
    [state],
  );
  const positions = new Map(queue.map((p, index) => [p.id, index + 1]));
  const raised = positions.has(membership.id);
  const [notice, setNotice] = useState<(typeof queue)[number]>();
  const previous = useRef<{ connection: string; times: Map<string, number> }>(
    undefined,
  );

  useEffect(() => {
    const before = previous.current;
    const times = new Map(queue.map((p) => [p.id, p.handRaisedAt]));
    previous.current = connection ? { connection, times } : undefined;
    // При входе и восстановлении связи не объявляем всю существующую очередь.
    if (!before || before.connection !== connection) {
      setNotice(undefined);
      return;
    }
    const latest = queue
      .filter(
        (p) =>
          p.id !== membership.id && before.times.get(p.id) !== p.handRaisedAt,
      )
      .at(-1);
    setNotice(
      (current) =>
        latest ??
        (current && times.get(current.id) === current.handRaisedAt
          ? current
          : undefined),
    );
  }, [queue, connection, membership.id]);
  useEffect(() => {
    if (!notice) return;
    const timer = window.setTimeout(() => setNotice(undefined), 4000);
    return () => window.clearTimeout(timer);
  }, [notice]);

  const request = useRef<string | undefined>(undefined);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    setBusy(false);
    setError("");
    request.current = undefined;
    return subscribe((event) => {
      if (
        !request.current ||
        event.replyTo !== request.current ||
        (event.type !== "ack" && event.type !== "error")
      )
        return;
      request.current = undefined;
      setBusy(false);
      if (event.type === "error") {
        const code = (event.data as { code?: string } | null)?.code;
        setError(
          code === "hand_forbidden"
            ? "Недостаточно прав для этого действия."
            : failed,
        );
      }
    });
  }, [subscribe, connection]);
  useEffect(() => {
    if (!busy && !error) return;
    const timer = window.setTimeout(() => {
      request.current = undefined;
      setBusy(false);
      setError(busy ? failed : "");
    }, 5000);
    return () => window.clearTimeout(timer);
  }, [busy, error]);

  const disabled =
    !connection || state?.participantId !== membership.id || busy;
  /**
   * Отправляет изменение очереди и ждёт подтверждения сервера.
   *
   * @param data — Требуемое состояние руки и область действия команды.
   */
  function change(data: {
    raised: boolean;
    participantId?: string;
    all?: boolean;
  }) {
    if (disabled || request.current) return;
    try {
      request.current = send("hand.set", data);
      setError("");
      setBusy(true);
    } catch {
      setError(failed);
    }
  }
  /** Поднимает или опускает руку текущего участника. */
  const toggle = () => change({ raised: !raised });
  /**
   * Переключает руку доступной клавиатурной командой.
   *
   * @param event — Событие клавиатуры в комнате.
   */
  const shortcut = useEffectEvent((event: KeyboardEvent) => {
    if (!disabled && meetingShortcut(event, ["h"])) {
      event.preventDefault();
      toggle();
    }
  });
  useEffect(() => {
    /**
     * Обрабатывает сочетание клавиш для смены состояния руки.
     *
     * @param event — Событие нажатия клавиши.
     */
    const keydown = (event: KeyboardEvent) => shortcut(event);
    window.addEventListener("keydown", keydown);
    return () => window.removeEventListener("keydown", keydown);
  }, []);

  /**
   * Проверяет право опустить руку выбранного участника.
   *
   * @param person — Участник, чьи права и роль учитываются.
   */
  function canLower(person: Participant) {
    return (
      person.id === membership.id ||
      membership.role === "owner" ||
      (membership.role === "co_host" && person.role === "participant")
    );
  }
  return {
    positions,
    raised,
    disabled,
    toggle,
    notice,
    error,
    canLower,
    canLowerAll: queue.some((p) => p.id !== membership.id && canLower(p)),
    /**
     * Опускает руку одного участника.
     *
     * @param id — Идентификатор участника, чью руку опускают.
     */
    lower: (id: string) =>
      change({
        raised: false,
        participantId: id === membership.id ? undefined : id,
      }),
    /** Снимает доступные для модерации запросы слова. */
    lowerAll: () => change({ raised: false, all: true }),
  };
}

export type RaisedHands = ReturnType<typeof useRaisedHands>;
