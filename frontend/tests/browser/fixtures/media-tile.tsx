import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import { AuthProvider } from "../../../src/auth";
import { CallClock } from "../../../src/components/CallClock";
import {
  MediaTile,
  RealtimePanel,
} from "../../../src/components/RealtimePanel";
import type { Participant, RealtimeEvent } from "../../../src/types";
import { markLogout } from "../../../src/utils";

const root = createRoot(document.getElementById("root")!);
const name = "Участник";
const sinkAttempts: string[] = [];
let stream = new MediaStream();
let sinkId = "pending";
let video = true;
let autoplayAllowed = false;
let resolveSink: (() => void) | undefined;
let rejectSink: (() => void) | undefined;

/** Имитирует разрешение или запрет автоматического воспроизведения. */
HTMLMediaElement.prototype.play = () =>
  autoplayAllowed
    ? Promise.resolve()
    : Promise.reject(
        new DOMException("Test autoplay policy", "NotAllowedError"),
      );

/**
 * Регистрирует попытку смены аудиовыхода и при необходимости задерживает ответ.
 *
 * @param id — идентификатор устройства вывода или маркер pending.
 */
HTMLMediaElement.prototype.setSinkId = async function (id) {
  sinkAttempts.push(id);
  if (id === "pending") {
    await new Promise<void>((resolve, reject) => {
      resolveSink = resolve;
      /** Завершает ожидающий выбор аудиовыхода ошибкой отсутствия устройства. */
      rejectSink = () =>
        reject(new DOMException("Test output", "NotFoundError"));
    });
  }
  this.dataset.sink = id;
};

/** Синхронно перерисовывает медиаплитку с текущим потоком и аудиовыходом. */
function render() {
  flushSync(() =>
    root.render(
      <MediaTile name={name} stream={stream} sinkId={sinkId} video={video} />,
    ),
  );
}

/** Создаёт тестовую конференцию для проверки захвата камеры и подписок клавиатуры. */
function conferenceFixture() {
  const queryClient = new QueryClient();
  markLogout();
  const listeners = { added: 0, removed: 0 };
  const addListener = window.addEventListener;
  const removeListener = window.removeEventListener;
  /**
   * Учитывает добавление обработчиков клавиатуры и передаёт вызов браузеру.
   *
   * @param name — тип события.
   * @param args — обработчик и параметры подписки.
   */
  window.addEventListener = (name, ...args) => {
    if (name === "keydown") listeners.added++;
    addListener.call(window, name, ...args);
  };
  /**
   * Учитывает удаление обработчиков клавиатуры и передаёт вызов браузеру.
   *
   * @param name — тип события.
   * @param args — обработчик и параметры подписки.
   */
  window.removeEventListener = (name, ...args) => {
    if (name === "keydown") listeners.removed++;
    removeListener.call(window, name, ...args);
  };
  let membership: Participant = {
    id: "local-participant",
    conferenceId: "test-conference",
    userId: null,
    displayName: "Участник",
    role: "guest",
    status: "joined",
    admissionState: "admitted",
    createdAt: new Date().toISOString(),
    updatedAt: new Date().toISOString(),
    joinedAt: null,
    leftAt: null,
  };
  const sent: { type: string; id: string }[] = [];
  const onEvent = {
    /**
     * Игнорирует события до установки обработчика конференции.
     *
     * @param _event — входящее событие конференции.
     */
    current: (_event: RealtimeEvent) => {},
  };
  const live = {
    state: {
      connectionId: "test-connection",
      participantId: membership.id,
      participants: [],
      status: "active" as const,
    },
    status: "Подключено",
    error: null,
    /**
     * Регистрирует отправленную команду и возвращает её идентификатор.
     *
     * @param type — тип команды сигнализации.
     */
    send(type: string) {
      const id = crypto.randomUUID();
      sent.push({ type, id });
      return id;
    },
    onEvent,
    /** Возвращает пустую функцию отписки от тестового канала. */
    subscribe() {
      return () => {};
    },
    /** Имитирует повторное подключение без открытия реального сокета. */
    reconnect() {},
  };
  let captures = 0;
  /** Учитывает попытку захвата камеры и имитирует отказ в разрешении. */
  navigator.mediaDevices.getUserMedia = async () => {
    captures++;
    throw new DOMException("Test camera denied", "NotAllowedError");
  };
  /**
   * Перерисовывает тестовую комнату с новым статусом подключения.
   *
   * @param status — текст статуса для интерфейса.
   */
  function renderConference(status: string) {
    flushSync(() =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <AuthProvider>
            <RealtimePanel
              conferenceId={membership.conferenceId}
              membership={membership}
              live={{ ...live, status }}
            />
          </AuthProvider>
        </QueryClientProvider>,
      ),
    );
  }
  renderConference(live.status);
  return {
    listeners,
    /** Проверяет факт отправки команды входа на медиасервер. */
    joined: () => sent.some(({ type }) => type === "media.join"),
    /** Передаёт клиенту подтверждение отправленной команды media.join. */
    join() {
      onEvent.current({
        version: 1,
        id: crypto.randomUUID(),
        type: "media.joined",
        replyTo: sent.find(({ type }) => type === "media.join")!.id,
        conferenceId: membership.conferenceId,
        timestamp: new Date().toISOString(),
        data: {
          mediaPeerId: crypto.randomUUID(),
          workerId: "test-worker",
          maxPeers: 2,
          tracks: [],
          iceServers: [],
        },
      });
    },
    /** Измеряет изменения числа обработчиков после серии обновлений статуса. */
    update() {
      const before = { ...listeners };
      for (let change = 1; change <= 20; change++)
        renderConference(`Статус ${change}`);
      return {
        added: listeners.added - before.added,
        removed: listeners.removed - before.removed,
        joins: sent.filter(({ type }) => type === "media.join").length,
      };
    },
    /** Возвращает количество попыток захвата камеры. */
    getCaptures: () => captures,
    /**
     * Меняет ограничение камеры участника и обновляет комнату.
     *
     * @param blocked — запрещено ли использование камеры.
     */
    setCameraBlocked(blocked: boolean) {
      membership = { ...membership, cameraBlocked: blocked };
      renderConference(live.status);
    },
    /** Размонтирует конференцию и сообщает число созданных и снятых подписок. */
    unmount() {
      root.unmount();
      return { added: listeners.added, removed: listeners.removed };
    },
  };
}

Object.assign(window, {
  mediaFixture: {
    sinkAttempts,
    /**
     * Показывает оба формата таймера с одним началом разговора.
     *
     * @param startedAt — серверное время начала для проверки смены часа.
     */
    showClocks(startedAt: string) {
      flushSync(() =>
        root.render(
          <>
            <CallClock mode="direct" startedAt={startedAt} />
            <CallClock mode="conference" startedAt={startedAt} />
          </>,
        ),
      );
    },
    /** Выбирает новый аудиовыход и перерисовывает плитку. */
    changeSink() {
      sinkId = "selected";
      render();
    },
    /** Имитирует отклонение отложенного запроса смены аудиовыхода. */
    rejectSink() {
      rejectSink?.();
    },
    /** Подтверждает ожидающий запрос смены аудиовыхода. */
    resolveSink() {
      resolveSink?.();
    },
    /**
     * Заменяет поток, разрешает автовоспроизведение и переключает плитку в аудиорежим.
     */
    changeStream() {
      autoplayAllowed = true;
      stream = new MediaStream();
      video = false;
      render();
    },
    conferenceFixture,
  },
});
render();
