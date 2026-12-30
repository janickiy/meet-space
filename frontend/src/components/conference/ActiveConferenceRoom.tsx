import { Link } from "react-router";
import { useRef, useState } from "react";
import {
  ArrowLeft,
  Circle,
  Hand,
  Link as LinkIcon,
  LogOut,
  MessageCircle,
  Square,
  Users,
  ShieldCheck,
} from "lucide-react";
import { RealtimePanel } from "../RealtimePanel";
import { RecordingNotice } from "../RecordingNotice";
import { RecordingPanel } from "../RecordingPanel";
import { ConferenceInviteContent } from "../ConferenceInvitations";
import { Button, ErrorNotice, Modal } from "../ui";
import { CallClock } from "../CallClock";
import { ConferenceRoomSidebar } from "./ConferenceRoomSidebar";
import { useRaisedHands } from "../../hooks/conference/useRaisedHands";
import type { ActiveConferenceViewProps } from "./types";

/**
 * Отображает активную комнату: медиасвязь, верхнюю панель и диалоги записи/приглашения.
 * @args props — общие данные, команды и состояние интерфейса, созданные корневой страницей.
 * @return Представление раздела с прежними условиями доступа и монтирования панелей.
 */
export function ActiveConferenceRoom(props: ActiveConferenceViewProps) {
  const recordingOpener = useRef<HTMLElement | null>(null);
  const [controlsTarget, setControlsTarget] = useState<HTMLDivElement | null>(
    null,
  );
  const [reconnectTarget, setReconnectTarget] = useState<HTMLDivElement | null>(
    null,
  );
  const { id } = props;
  const {
    user,
    self,
    conference,
    membership,
    people,
    live,
    recordingAccess,
    recordingStatus,
    activeRecording,
    owner,
    canInvite,
  } = props.data;
  const { mutation, moderation, stopRecording } = props.commands;
  const {
    stagePanel,
    setStagePanel,
    panelOpen,
    setPanelOpen,
    panelTrigger,
    utility,
    setUtility,
    invitationBusy,
    setInvitationBusy,
    confirm,
    setConfirm,
  } = props.controls;
  const hands = useRaisedHands(live, membership);
  const handLabel = hands.raised ? "Опустить руку" : "Поднять руку";
  const participantsOpen = panelOpen && stagePanel === "participants";
  const recordingLabel =
    activeRecording?.status === "starting"
      ? "Запись запускается"
      : activeRecording?.status === "stopping"
        ? "Запись останавливается"
        : "Идёт запись";
  return (
    <div
      className={`conference-room-page ${panelOpen ? "room-panel-open" : "room-panel-closed"}`}
    >
      <header className="room-header">
        <Link
          className="icon-button room-back"
          to={user?.guestConferenceId ? "/" : "/conferences"}
          aria-label="К моим конференциям"
        >
          <ArrowLeft size={19} />
        </Link>
        <div className="room-title">
          <h1>{conference.title}</h1>
          <span>
            {live.state ? "Встреча в эфире" : "Подключаемся к встрече"}
          </span>
        </div>
        <CallClock mode="conference" startedAt={conference.startedAt} />
        <div className="room-header-actions">
          {activeRecording && (
            <span
              className="room-recording-status"
              role="status"
              data-testid="recording-indicator"
            >
              <Circle size={9} fill="currentColor" />
              {recordingLabel}
            </span>
          )}
          {activeRecording &&
            recordingAccess &&
            ((owner && membership.role === "owner") ||
              activeRecording.requestedBy === user?.id) && (
              <button
                type="button"
                className="room-header-action room-header-stop-recording"
                aria-label="Остановить запись"
                aria-busy={stopRecording.isPending || undefined}
                title={
                  stopRecording.isPending ||
                  activeRecording.status === "stopping"
                    ? "Запись останавливается"
                    : "Остановить запись"
                }
                disabled={
                  stopRecording.isPending ||
                  activeRecording.status === "stopping"
                }
                onClick={() => {
                  if (
                    !stopRecording.isPending &&
                    activeRecording.status !== "stopping"
                  )
                    stopRecording.mutate(activeRecording.uuid);
                }}
              >
                <Square size={17} fill="currentColor" aria-hidden="true" />
                <span>
                  {stopRecording.isPending ||
                  activeRecording.status === "stopping"
                    ? "Останавливаем…"
                    : "Остановить запись"}
                </span>
              </button>
            )}
          {recordingAccess && !conference.mediaE2ee && (
            <button
              className="room-header-action"
              onClick={(event) => {
                recordingOpener.current = event.currentTarget;
                setUtility("recording");
              }}
              aria-label="Записи конференции"
            >
              <Circle size={17} />
              <span>Запись</span>
            </button>
          )}
          <button
            className="room-header-action"
            aria-label="Пригласить"
            title="Пригласить"
            onClick={() => setUtility("invite")}
          >
            <LinkIcon size={17} />
            <span>Пригласить</span>
          </button>
          <div className="room-reconnect-slot" ref={setReconnectTarget} />
        </div>
      </header>
      <RecordingNotice
        conferenceId={id}
        ownerId={conference.ownerId}
        userId={user?.id}
        participants={
          people.some((person) => person.id === membership.id)
            ? people
            : [...people, membership]
        }
        recordings={
          recordingStatus.isSuccess && !recordingStatus.isError
            ? recordingStatus.data.items
            : undefined
        }
        subscribe={live.subscribe}
      />
      <div className="room-errors">
        <ErrorNotice
          error={
            stopRecording.error ||
            recordingStatus.error ||
            mutation.error ||
            moderation.error ||
            self.error
          }
        />
      </div>
      <section className="conference-stage" aria-label="Активная встреча">
        <div className="conference-stage-main">
          <div className="room-hand-notice" role="status" aria-atomic="true">
            {(!participantsOpen && hands.error) ||
              (hands.notice && (
                <>
                  <Hand size={18} aria-hidden="true" />
                  <span>Просит слово · {hands.notice.displayName}</span>
                </>
              ))}
          </div>
          <RealtimePanel
            handPositions={hands.positions}
            mediaE2ee={Boolean(conference.mediaE2ee)}
            conferenceId={id}
            membership={membership}
            live={live}
            participants={people}
            controlsTarget={controlsTarget}
            reconnectTarget={reconnectTarget}
            endControls={
              <Button
                variant="danger"
                className="room-leave-control"
                busy={mutation.isPending}
                aria-label="Покинуть конференцию"
                onClick={() => setConfirm("leave")}
              >
                <LogOut size={20} />
                Выйти
              </Button>
            }
            controls={
              <>
                <Button
                  variant="secondary"
                  className="room-hand-control"
                  aria-pressed={hands.raised}
                  aria-keyshortcuts="H"
                  title={handLabel + " (H)"}
                  disabled={hands.disabled}
                  onClick={hands.toggle}
                >
                  <Hand size={18} aria-hidden="true" />
                  {handLabel}
                </Button>
                <Button
                  variant="secondary"
                  className="room-participants-control"
                  aria-expanded={participantsOpen}
                  aria-description={
                    hands.positions.size
                      ? `Поднято рук — ${hands.positions.size}`
                      : undefined
                  }
                  onClick={(event) => {
                    panelTrigger.current = event.currentTarget;
                    setStagePanel("participants");
                    setPanelOpen(true);
                  }}
                >
                  <Users size={18} />
                  Участники
                  {hands.positions.size > 0 && (
                    <span className="room-hand-count" aria-hidden="true">
                      <Hand size={12} aria-hidden="true" />
                      {hands.positions.size}
                    </span>
                  )}
                </Button>
                <Button
                  variant="secondary"
                  aria-keyshortcuts="C"
                  aria-expanded={panelOpen && stagePanel === "chat"}
                  onClick={(event) => {
                    panelTrigger.current = event.currentTarget;
                    setStagePanel("chat");
                    setPanelOpen(true);
                  }}
                >
                  <MessageCircle size={18} />
                  Чат
                </Button>
              </>
            }
          />
        </div>
        <ConferenceRoomSidebar {...props} hands={hands} />
      </section>
      <footer className="room-footer">
        <div ref={setControlsTarget} />
        {conference.waitingRoomEnabled === true && (
          <div className="room-footer-meta">
            <span>
              <ShieldCheck size={14} aria-hidden="true" />
              Доступно по приглашению
            </span>
          </div>
        )}
      </footer>
      {utility && (utility !== "recording" || recordingAccess) && (
        <Modal
          className={utility === "invite" ? "conference-invite-modal" : ""}
          title={
            utility === "recording"
              ? "Записи конференции"
              : "Поделиться встречей"
          }
          onClose={() => {
            if (!invitationBusy) setUtility(null);
          }}
          returnFocus={
            utility === "recording"
              ? () =>
                  recordingOpener.current?.isConnected
                    ? recordingOpener.current
                    : document.querySelector<HTMLButtonElement>(
                        ".room-header-stop-recording, .room-header-action",
                      )
              : undefined
          }
        >
          {utility === "recording" ? (
            <RecordingPanel
              conference={conference}
              membership={membership}
              showHistory={false}
              onStarted={() => {
                // После запуска возвращаем фокус к новой кнопке остановки записи.
                recordingOpener.current = null;
                setUtility(null);
              }}
            />
          ) : (
            <ConferenceInviteContent
              conference={conference}
              canInvite={canInvite}
              onBusyChange={setInvitationBusy}
            />
          )}
        </Modal>
      )}
      {confirm && (
        <Modal
          title={
            confirm === "leave" ? "Выйти из встречи?" : "Завершить конференцию?"
          }
          onClose={() => {
            if (!mutation.isPending) setConfirm(null);
          }}
        >
          <p className="modal-description">
            {confirm === "leave"
              ? "Вы отключитесь от встречи. Остальные участники продолжат разговор."
              : "После завершения участники не смогут присоединиться. Текущая запись остановится и будет обработана в фоне."}
          </p>
          <ErrorNotice error={mutation.error} />
          <Button
            variant="danger"
            busy={mutation.isPending}
            onClick={() =>
              mutation.mutate(confirm === "leave" ? "leave" : "finish")
            }
          >
            {confirm === "leave" ? "Выйти" : "Да, завершить"}
          </Button>
          <Button
            variant="secondary"
            disabled={mutation.isPending}
            onClick={() => setConfirm(null)}
          >
            Вернуться к встрече
          </Button>
        </Modal>
      )}
    </div>
  );
}
