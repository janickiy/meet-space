import { useEffect, useRef, useState } from "react";
import { Link, useParams, useSearchParams } from "react-router";
import { useQuery } from "@tanstack/react-query";
import {
  ArrowLeft,
  Download,
  FileArchive,
  FileAudio,
  FileVideo,
  Play,
  RefreshCw,
} from "lucide-react";
import { api } from "../api";
import { useAuth } from "../auth";
import { Button, ErrorNotice, Loading } from "../components/ui";
import {
  formatRecordingDuration,
  formatRecordingSize,
  recordingDate,
  recordingMediaFile,
  recordingPreviewFile,
  safeRecordingUrl,
} from "../recordingPresentation";
import "./recordings.css";
import "./recording-detail.css";

const recordingMaterials = [
  {
    type: "tracks_archive",
    label: "Архив дорожек",
    format: "ZIP",
    Icon: FileArchive,
  },
  {
    type: "final_mp4",
    label: "Видеозапись",
    format: "MP4",
    Icon: FileVideo,
  },
  {
    type: "final_audio",
    label: "Аудиозапись",
    format: "MP4",
    Icon: FileAudio,
  },
] as const;

const participantPlural = new Intl.PluralRules("ru-RU");

/**
 * Согласует подпись числа участников записи.
 *
 * @param count — Количество отображаемых элементов.
 */
function participantLabel(count: number) {
  const form = participantPlural.select(count);
  return `${count} ${form === "one" ? "участник" : form === "few" ? "участника" : "участников"}`;
}

/**
 * Большая кнопка запуска использует тот же элемент, что и нативные контролы.
 *
 * @param src — Адрес источника.
 * @param poster — Обложка записи.
 * @param onError — Обработчик ошибки записи.
 */
function VideoRecordingPlayer({
  src,
  poster,
  onError,
}: {
  src: string;
  poster?: string;
  onError: () => void;
}) {
  const player = useRef<HTMLVideoElement>(null);
  const startButton = useRef<HTMLButtonElement>(null);
  const [started, setStarted] = useState(false);

  /** Запускает воспроизведение выбранной записи. */
  function startPlayback() {
    // При отказе браузера кнопка и нативные контролы остаются доступны.
    void player.current?.play().catch(() => {});
  }

  return (
    <div className="recording-detail-video-stage">
      {!started && (
        <button
          ref={startButton}
          type="button"
          className="recording-detail-play"
          aria-label="Воспроизвести видеозапись"
          onClick={startPlayback}
        >
          <Play size={26} aria-hidden="true" />
        </button>
      )}
      <video
        ref={player}
        aria-label="Видеозапись встречи"
        controls
        playsInline
        preload="metadata"
        src={src}
        poster={poster}
        onPlay={() => {
          if (document.activeElement === startButton.current) {
            player.current?.focus({ preventScroll: true });
          }
          setStarted(true);
        }}
        onError={onError}
      />
    </div>
  );
}

/** RecordingDetailPage открывает приватную запись только в контексте указанной встречи.
 * Идентификатор записи сам по себе не даёт права доступа: все материалы подтверждает API.
 * @return страница просмотра либо безопасная подсказка, если ссылка неполная или пользователь не вошёл.
 */
export function RecordingDetailPage() {
  const { id = "" } = useParams();
  const [params] = useSearchParams();
  const { user } = useAuth();
  const conferenceId = params.get("conference") || "";

  if (!id || !conferenceId)
    return (
      <section className="recordings-page recording-detail-page recordings-empty">
        <FileVideo size={36} aria-hidden="true" />
        <h1>Не удалось открыть запись</h1>
        <p>
          Откройте запись из списка записей встречи, чтобы перейти к её
          материалам.
        </p>
        <Link className="button button-primary" to="/recordings">
          К записям
        </Link>
      </section>
    );
  if (!user)
    return (
      <section className="recordings-page recording-detail-page recordings-empty">
        <h1>Войдите, чтобы открыть запись</h1>
        <p>Материалы встречи доступны только авторизованным участникам.</p>
        <Link className="button button-primary" to="/login">
          Войти
        </Link>
      </section>
    );
  return (
    <RecordingDetailContent
      key={`${user.id}:${conferenceId}:${id}`}
      userId={user.id}
      userDisplayName={user.displayName}
      conferenceId={conferenceId}
      recordingId={id}
    />
  );
}

/**
 * RecordingDetailContent загружает запись и показывает только реальные файлы, разрешённые сервером.
 * Кеш разделён по пользователю, встрече и записи; ссылки обновляются исключительно по команде пользователя.
 * @args userId — текущая учётная запись; conferenceId — контекст встречи; recordingId — UUID записи.
 *   - userDisplayName — имя пользователя для отображения.
 *
 * @return видеоплеер либо аудиоплеер, доступные материалы и необязательная сводка завершённой встречи.
 */
function RecordingDetailContent({
  userId,
  userDisplayName,
  conferenceId,
  recordingId,
}: {
  userId: string;
  userDisplayName: string | null;
  conferenceId: string;
  recordingId: string;
}) {
  const [mediaFailed, setMediaFailed] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [mediaRevision, setMediaRevision] = useState(0);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  const conference = useQuery({
    queryKey: ["recording-detail-conference", userId, conferenceId],
    /**
     * Загружает сведения о встрече для страницы записи.
     *
     * @param signal — Сигнал отмены операции.
     */
    queryFn: ({ signal }) => api.conference(conferenceId, signal),
    retry: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  });
  const conferenceMatches = conference.data?.item.id === conferenceId;
  const recording = useQuery({
    queryKey: ["recording-detail", userId, conferenceId, recordingId],
    /**
     * Запрашивает данные выбранной записи.
     *
     * @param signal — Сигнал отмены операции.
     */
    queryFn: ({ signal }) => api.recording(conferenceId, recordingId, signal),
    enabled: conference.isSuccess && conferenceMatches,
    retry: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  });
  const recordingMatches =
    recording.data?.item.uuid === recordingId &&
    recording.data?.item.conferenceId === conferenceId;
  const history = useQuery({
    queryKey: ["recording-detail-history", userId, conferenceId],
    /**
     * Загружает историю встречи для страницы записи.
     *
     * @param signal — Сигнал отмены операции.
     */
    queryFn: ({ signal }) => api.history(conferenceId, signal),
    enabled:
      conference.isSuccess &&
      conferenceMatches &&
      ["finished", "cancelled"].includes(conference.data?.item.status ?? "") &&
      recording.isSuccess &&
      recordingMatches,
    retry: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  });
  const backPath = `/recordings?${new URLSearchParams({ conference: conferenceId })}`;

  /** refresh проверяет доступ заново и получает свежие серверные ссылки после ошибки воспроизведения.
   * Автоматических повторов и циклического продления ссылок нет; повторное нажатие блокируется до ответа.
   */
  async function refresh() {
    if (refreshing) return;
    setRefreshing(true);
    try {
      const nextConference = await conference.refetch();
      if (
        !mounted.current ||
        !nextConference.isSuccess ||
        nextConference.data?.item.id !== conferenceId
      )
        return;
      const nextRecording = await recording.refetch();
      if (!mounted.current) return;
      if (
        nextRecording.isSuccess &&
        nextRecording.data?.item.uuid === recordingId &&
        nextRecording.data.item.conferenceId === conferenceId
      ) {
        setMediaFailed(false);
        setMediaRevision((value) => value + 1);
      }
    } finally {
      if (mounted.current) setRefreshing(false);
    }
  }

  const backLink = (
    <Link className="recordings-back" to={backPath}>
      <ArrowLeft size={18} aria-hidden="true" />К списку записей
    </Link>
  );
  if (
    conference.isError ||
    (conference.isSuccess && !conferenceMatches) ||
    recording.isError ||
    (recording.isSuccess && !recordingMatches)
  )
    return (
      <div className="recordings-page recording-detail-page">
        {backLink}
        <section className="recordings-empty recording-detail-unavailable">
          <FileVideo size={36} aria-hidden="true" />
          <h1>Не удалось открыть запись</h1>
          <ErrorNotice>
            Запись недоступна. Проверьте доступ к встрече или попробуйте позже.
          </ErrorNotice>
          <Button
            variant="secondary"
            busy={refreshing}
            onClick={() => void refresh()}
          >
            <RefreshCw size={16} aria-hidden="true" />
            Попробовать снова
          </Button>
        </section>
      </div>
    );
  if (conference.isPending || recording.isPending)
    return (
      <div className="recordings-page recording-detail-page">
        {backLink}
        <Loading />
      </div>
    );

  const meeting = conference.data.item;
  const item = recording.data.item;
  const tracks = item.mode === "individual_tracks";
  const ready = item.status === "ready";
  const files = item.files ?? [];
  const media =
    item.mode === "audio_only"
      ? files.find(
          (file) =>
            file.fileType === "final_audio" && safeRecordingUrl(file.url),
        )
      : recordingMediaFile(item);
  const mediaUrl = safeRecordingUrl(media?.url);
  const previewUrl = safeRecordingUrl(recordingPreviewFile(item)?.url);
  const playable = ready && !!mediaUrl;
  const audioOnly =
    item.mode === "audio_only" || media?.fileType === "final_audio";
  const materials = ready
    ? recordingMaterials.flatMap((material) => {
        const file = files.find(
          (candidate) =>
            candidate.fileType === material.type &&
            safeRecordingUrl(candidate.url),
        );
        const url = safeRecordingUrl(file?.url);
        return url
          ? [
              {
                ...material,
                url,
                sizeBytes: file?.sizeBytes,
                label:
                  tracks && material.type === "final_audio"
                    ? "Общий аудиомикс"
                    : material.label,
              },
            ]
          : [];
      })
    : [];
  const archive = materials.find(
    (material) => material.type === "tracks_archive",
  );
  const meetingHistory =
    history.isSuccess && history.data.item.conference.id === conferenceId
      ? history.data.item
      : undefined;
  const participantCount =
    meetingHistory?.participantCount ?? meeting.participantCount;
  const ownMeeting = meeting.ownerId === userId;
  const ownerName =
    meetingHistory?.owner.displayName || (ownMeeting ? userDisplayName : null);
  const isTracksCover = tracks && ready && (playable || !!archive);
  const unavailable = !isTracksCover && (!playable || mediaFailed);
  const fileSize = archive ? archive.sizeBytes : media?.sizeBytes;

  return (
    <div className="recordings-page recording-detail-page">
      {backLink}
      <header className="recordings-heading recording-detail-heading">
        <p className="recording-detail-kind">
          {tracks
            ? "Дорожки участников"
            : audioOnly
              ? "Аудиозапись"
              : "Видеозапись"}
        </p>
        <h1>{meeting.title || "Запись встречи"}</h1>
        <p className="recordings-meta">
          <span>{recordingDate(item)}</span>
          {typeof participantCount === "number" && (
            <>
              <span aria-hidden="true">·</span>
              <span>{participantLabel(participantCount)}</span>
            </>
          )}
        </p>
      </header>
      <div className="recording-detail-layout">
        <div className="recording-detail-main">
          <div
            className={`recording-detail-player${unavailable ? " recording-detail-player-unavailable" : ""}`}
          >
            {isTracksCover && (
              <div className="recording-detail-cover recording-detail-cover-tracks">
                <div className="recording-detail-track-art" aria-hidden="true">
                  {[0, 1, 2].map((track) => (
                    <span key={track} />
                  ))}
                </div>
                <div className="recording-detail-cover-caption">
                  <strong>Отдельная дорожка каждого участника</strong>
                  {archive && <p>Скачайте архив в разделе «Материалы».</p>}
                </div>
              </div>
            )}
            {playable && !mediaFailed ? (
              audioOnly ? (
                <>
                  {!isTracksCover && (
                    <div className="recording-detail-cover recording-detail-cover-audio">
                      <div
                        className="recording-detail-wave"
                        aria-hidden="true"
                      />
                      <FileAudio size={40} aria-hidden="true" />
                    </div>
                  )}
                  <div className="recording-detail-audio-controls">
                    <span>
                      {tracks ? "Общий аудиомикс" : "Аудиозапись встречи"}
                    </span>
                    <audio
                      key={mediaRevision}
                      aria-label={
                        tracks ? "Общий аудиомикс" : "Аудиозапись встречи"
                      }
                      controls
                      preload="metadata"
                      src={mediaUrl}
                      onError={() => setMediaFailed(true)}
                    />
                  </div>
                </>
              ) : (
                <VideoRecordingPlayer
                  key={mediaRevision}
                  src={mediaUrl}
                  poster={previewUrl}
                  onError={() => setMediaFailed(true)}
                />
              )
            ) : (
              (unavailable || mediaFailed) && (
                <div className="recordings-empty recording-detail-unavailable">
                  <FileVideo size={40} aria-hidden="true" />
                  <h2>
                    {mediaFailed
                      ? "Не удалось воспроизвести запись"
                      : "Запись пока недоступна"}
                  </h2>
                  <p>
                    {mediaFailed
                      ? "Обновите ссылку и попробуйте снова."
                      : "Не удалось открыть материалы записи. Попробуйте обновить страницу позже."}
                  </p>
                  <Button
                    variant="secondary"
                    busy={refreshing}
                    onClick={() => void refresh()}
                  >
                    <RefreshCw size={16} aria-hidden="true" />
                    {mediaFailed ? "Обновить ссылку" : "Обновить запись"}
                  </Button>
                </div>
              )
            )}
          </div>
        </div>
        <aside className="recording-detail-sidebar">
          <section
            className="recording-detail-section"
            aria-labelledby="recording-info-title"
          >
            <h2 id="recording-info-title">О записи</h2>
            <dl className="recording-detail-info">
              <div>
                <dt>Дата записи</dt>
                <dd>{recordingDate(item)}</dd>
              </div>
              <div>
                <dt>Длительность</dt>
                <dd>{formatRecordingDuration(item.durationSec)}</dd>
              </div>
              {fileSize !== undefined && (
                <div>
                  <dt>{archive ? "Размер архива" : "Размер"}</dt>
                  <dd>{formatRecordingSize(fileSize)}</dd>
                </div>
              )}
              {(ownerName || ownMeeting) && (
                <div>
                  <dt>Организатор</dt>
                  <dd>
                    {ownerName
                      ? `${ownerName}${ownMeeting ? " (вы)" : ""}`
                      : "Вы"}
                  </dd>
                </div>
              )}
              {typeof participantCount === "number" && (
                <div>
                  <dt>Участники</dt>
                  <dd>{participantCount}</dd>
                </div>
              )}
              <div>
                <dt>Доступ</dt>
                <dd>Участники встречи</dd>
              </div>
            </dl>
          </section>
          {materials.length > 0 && (
            <section
              className="recording-detail-section"
              aria-labelledby="recording-materials-title"
            >
              <h2 id="recording-materials-title">Материалы</h2>
              <ul className="recording-detail-materials">
                {materials.map(
                  ({ type, label, format, Icon, sizeBytes, url }) => (
                    <li key={type}>
                      <span className="recording-detail-material-icon">
                        <Icon size={20} aria-hidden="true" />
                      </span>
                      <div>
                        <strong>{label}</strong>
                        <small>
                          {format}
                          {sizeBytes === undefined
                            ? ""
                            : ` · ${formatRecordingSize(sizeBytes)}`}
                        </small>
                      </div>
                      <a
                        className="icon-button"
                        aria-label={`Скачать: ${label}`}
                        title={`Скачать: ${label}`}
                        href={url}
                        download
                        target="_blank"
                        rel="noreferrer noopener"
                      >
                        <Download size={20} aria-hidden="true" />
                      </a>
                    </li>
                  ),
                )}
              </ul>
            </section>
          )}
        </aside>
      </div>
    </div>
  );
}
