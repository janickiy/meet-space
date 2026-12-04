import { useEffect, useId, useMemo, useRef, useState } from "react";
import { Link, useSearchParams } from "react-router";
import { useQuery } from "@tanstack/react-query";
import {
  Clapperboard,
  FolderOpen,
  Grid2X2,
  List,
  Mic,
  Play,
  Search,
  Trash2,
  UserRound,
  Users,
  Video,
} from "lucide-react";
import { api } from "../api";
import { useAuth } from "../auth";
import { PAST_CONFERENCES_PATH } from "../conferenceNavigation";
import { formatDate, initials } from "../utils";
import type {
  Conference,
  ConferenceHistory,
  ConferenceRecording,
} from "../types";
import { Button, ErrorNotice, Loading } from "../components/ui";
import { FilterSelect } from "../components/FilterSelect";
import { ListPagination } from "../components/ListPagination";
import { useListPagination } from "../useListPagination";
import { DeleteRecordingDialog } from "../components/DeleteRecordingDialog";
import {
  formatRecordingDuration,
  formatRecordingSize,
  recordingDate,
  recordingDetailPath,
  recordingMediaFile,
  recordingPreviewFile,
} from "../recordingPresentation";
import "./recordings.css";
import "./recordings-list-layout.css";

type RecordingListView = "list" | "grid";
type RecordingListSort = "newest" | "oldest";
const peopleLabel = new Intl.PluralRules("ru-RU");
const numberLabel = new Intl.NumberFormat("ru-RU");

function participantLabel(count: number) {
  const form = peopleLabel.select(count);
  return `${numberLabel.format(count)} ${form === "one" ? "участник" : form === "few" ? "участника" : "участников"}`;
}

function CoverWave() {
  return (
    <span className="recordings-cover-wave" aria-hidden="true">
      {Array.from({ length: 19 }, (_, bar) => (
        <i key={bar} />
      ))}
    </span>
  );
}

function RecordingsListToolbar({
  period,
  sort,
  view,
  onPeriodChange,
  onSortChange,
  onViewChange,
}: {
  period: string;
  sort: RecordingListSort;
  view: RecordingListView;
  onPeriodChange: (value: string) => void;
  onSortChange: (value: RecordingListSort) => void;
  onViewChange: (value: RecordingListView) => void;
}) {
  return (
    <div className="recordings-list-toolbar">
      <div
        className="recordings-filters"
        role="group"
        aria-label="Период и сортировка записей"
      >
        <FilterSelect
          label="Период записей"
          value={period}
          onChange={onPeriodChange}
          options={[
            { value: "all", label: "Всё время" },
            { value: "7", label: "Последние 7 дней" },
            { value: "30", label: "Последние 30 дней" },
            { value: "90", label: "Последние 90 дней" },
          ]}
        />
        <FilterSelect
          label="Сортировка записей"
          value={sort}
          onChange={(value) =>
            onSortChange(value === "oldest" ? "oldest" : "newest")
          }
          options={[
            { value: "newest", label: "Сначала новые" },
            { value: "oldest", label: "Сначала старые" },
          ]}
        />
      </div>
      <div
        className="recordings-view-switch"
        role="group"
        aria-label="Вид записей"
      >
        {(
          [
            ["list", List, "Список"],
            ["grid", Grid2X2, "Плитка"],
          ] as const
        ).map(([option, Icon, label]) => (
          <button
            type="button"
            key={option}
            aria-label={label}
            aria-pressed={view === option}
            title={label}
            onClick={() => onViewChange(option)}
          >
            <Icon size={18} aria-hidden="true" />
          </button>
        ))}
      </div>
    </div>
  );
}

/** RecordingCard показывает одну реальную готовую запись выбранной встречи.
 * @args record — запись; conference — встреча; history — доступная историческая сводка.
 * @return компактная строка с превью, метаданными и поддерживаемыми действиями.
 */
export function RecordingCard({
  record,
  conference,
  history,
}: {
  record: ConferenceRecording;
  conference: Conference;
  history?: ConferenceHistory;
}) {
  const [brokenPreview, setBrokenPreview] = useState<string | null>(null);
  const { user } = useAuth();
  const [confirmDelete, setConfirmDelete] = useState(false);
  const canDelete =
    !!user &&
    !user.guestConferenceId &&
    (conference.ownerId === user.id || record.requestedBy === user.id);
  const preview = recordingPreviewFile(record);
  const file = recordingMediaFile(record);
  const path = recordingDetailPath(conference.id, record.uuid);
  const hasPreview = !!preview?.url && brokenPreview !== preview.url;
  const audioOnly = record.mode === "audio_only";
  const tracks = record.mode === "individual_tracks";
  const modeLabel = tracks
    ? "Дорожки участников"
    : audioOnly
      ? "Аудиозапись"
      : "Видеозапись";
  const ModeIcon = tracks ? Users : audioOnly ? Mic : Video;
  const ViewIcon = tracks ? FolderOpen : Play;
  const viewLabel = tracks ? "Материалы" : audioOnly ? "Слушать" : "Смотреть";
  const people = history?.participants?.slice(0, 4) ?? [];
  const participantCount =
    history?.participantCount ?? conference.participantCount;
  const ownMeeting = !!user && user.id === conference.ownerId;
  const ownerName =
    history?.owner.displayName || (ownMeeting ? user.displayName : "");
  return (
    <article className="recordings-row" data-testid="recordings-row">
      <Link
        to={path}
        className={`recordings-thumbnail${hasPreview ? "" : " recordings-thumbnail-placeholder"}${audioOnly ? " recordings-thumbnail-audio" : ""}${tracks ? " recordings-thumbnail-tracks" : ""}`}
        aria-label={`Открыть запись: ${conference.title}`}
      >
        {hasPreview ? (
          <img
            src={preview!.url}
            alt=""
            loading="lazy"
            onError={() => setBrokenPreview(preview!.url!)}
          />
        ) : audioOnly ? (
          <span className="recordings-cover-audio" aria-hidden="true">
            <CoverWave />
          </span>
        ) : tracks ? (
          <span className="recordings-cover-tracks" aria-hidden="true">
            {[0, 1, 2].map((row) => (
              <span key={row} className="recordings-cover-track">
                <span className="recordings-cover-track-label">
                  {people[row]?.displayName ? (
                    initials(people[row].displayName)
                  ) : (
                    <UserRound size={12} />
                  )}
                </span>
                <CoverWave />
              </span>
            ))}
          </span>
        ) : (
          <span className="recordings-cover-people" aria-hidden="true">
            {[0, 1, 2, 3].map((tile) => (
              <span key={tile}>
                <b>
                  {people[tile]?.displayName ? (
                    initials(people[tile].displayName)
                  ) : (
                    <UserRound size={14} />
                  )}
                </b>
              </span>
            ))}
          </span>
        )}
        <span className="recordings-thumbnail-icon" aria-hidden="true">
          <ModeIcon size={16} />
        </span>
        {record.durationSec != null && (
          <span className="recordings-thumbnail-duration">
            {formatRecordingDuration(record.durationSec)}
          </span>
        )}
      </Link>
      <div className="recordings-row-info">
        <p className="recordings-kind">
          <ModeIcon size={13} aria-hidden="true" />
          {modeLabel}
        </p>
        <Link to={path} className="recordings-row-title">
          {conference.title}
        </Link>
        <p className="recordings-meta">
          <span>{recordingDate(record)}</span>
          {participantCount != null && (
            <>
              <span aria-hidden="true">·</span>
              <span>{participantLabel(participantCount)}</span>
            </>
          )}
          {file?.sizeBytes != null && (
            <>
              <span aria-hidden="true">·</span>
              <span>{formatRecordingSize(file.sizeBytes)}</span>
            </>
          )}
        </p>
        {(ownerName || ownMeeting) && (
          <p className="recordings-row-owner">
            Организатор: {ownerName || "Вы"}
            {ownerName && ownMeeting ? " (вы)" : ""}
          </p>
        )}
      </div>
      <div className="recordings-row-actions">
        <Link to={path} className="button recordings-watch">
          <ViewIcon size={16} aria-hidden="true" /> {viewLabel}
        </Link>
        {canDelete && (
          <Button
            type="button"
            variant="outline"
            className="recordings-delete-button"
            aria-label={`Удалить запись: ${conference.title}`}
            aria-haspopup="dialog"
            onClick={() => setConfirmDelete(true)}
          >
            <Trash2 size={16} aria-hidden="true" /> Удалить
          </Button>
        )}
      </div>
      {confirmDelete && canDelete && (
        <DeleteRecordingDialog
          record={record}
          title={conference.title}
          onClose={() => setConfirmDelete(false)}
        />
      )}
    </article>
  );
}

/** RecordingsPage открывает записи одной выбранной встречи без глобального каталога.
 * Записи загружаются для выбранной встречи.
 * @return адаптивный выбор встречи, страницы её доступных записей и действия просмотра.
 */
export function RecordingsPage() {
  const { user } = useAuth();
  const [params, setParams] = useSearchParams();
  const conferenceId = params.get("conference") || "";
  const [meetingView, setMeetingView] = useState<"past" | "active">("past");
  const [search, setSearch] = useState("");
  const [period, setPeriod] = useState("all");
  const [sort, setSort] = useState<RecordingListSort>("newest");
  const [recordingView, setRecordingView] = useState<RecordingListView>("list");
  const selectionId = useId();
  const recordsHeading = useRef<HTMLHeadingElement>(null);
  const term = search.trim();
  const meetingFilters = { view: meetingView, q: term };
  const meetingPagination = useListPagination({
    queryKey: ["conferences", user?.id, "numbered", meetingFilters],
    load: (offset, limit, signal) =>
      api.myConferencesPage(meetingFilters, offset, limit, signal),
    enabled: !!user,
    refetchInterval: 15000,
  });
  const { query: conferences, visible: visibleConferences } = meetingPagination;
  const firstConferenceId = visibleConferences[0]?.id;
  useEffect(() => {
    if (conferenceId || !firstConferenceId) return;
    setParams(
      (current) => {
        const next = new URLSearchParams(current);
        next.set("conference", firstConferenceId);
        return next;
      },
      { replace: true },
    );
  }, [conferenceId, firstConferenceId, setParams]);
  const conference = useQuery({
    queryKey: ["recording-conference", user?.id, conferenceId],
    queryFn: ({ signal }) => api.conference(conferenceId, signal),
    enabled: !!user && !!conferenceId,
    retry: false,
  });
  const selected =
    conference.data?.item.id === conferenceId
      ? conference.data.item
      : undefined;
  const history = useQuery({
    queryKey: ["recording-conference-history", user?.id, conferenceId],
    queryFn: ({ signal }) => api.history(conferenceId, signal),
    enabled:
      !!user &&
      !!selected &&
      !conference.isError &&
      ["finished", "cancelled"].includes(selected.status),
    retry: false,
  });
  const from = useMemo(
    () =>
      period === "all"
        ? undefined
        : new Date(Date.now() - Number(period) * 86_400_000).toISOString(),
    [period],
  );
  const recordPagination = useListPagination({
    queryKey: [
      "conference-recording-pages",
      user?.id,
      conferenceId,
      sort,
      from,
    ],
    load: (offset, limit, signal) =>
      api.playableRecordingsPage(
        conferenceId,
        { sort, from },
        offset,
        limit,
        signal,
      ),
    enabled: !!user && !!selected && !conference.isError,
    onPageChange: () => {
      recordsHeading.current?.focus({ preventScroll: true });
      recordsHeading.current?.scrollIntoView({ block: "start" });
    },
  });
  const { query: records, visible } = recordPagination;

  /** chooseConference меняет контекст списка, сохраняя независимый серверный кеш.
   * @args id — выбранный идентификатор доступной встречи.
   */
  function chooseConference(id: string) {
    setParams({ conference: id });
    setPeriod("all");
    setSort("newest");
  }

  return (
    <div className="recordings-page recordings-catalog">
      <section className="page-heading recordings-heading">
        <div>
          <h1>Записи</h1>
          <p>Записи и материалы выбранной встречи.</p>
        </div>
      </section>
      <div className="recordings-selection-toolbar">
        <div
          className="recordings-meeting-views"
          role="group"
          aria-label="Список встреч"
        >
          {(
            [
              ["past", "Завершённые встречи"],
              ["active", "В эфире"],
            ] as const
          ).map(([value, label]) => (
            <button
              key={value}
              type="button"
              aria-pressed={meetingView === value}
              onClick={() => {
                setMeetingView(value);
                setParams({});
                setSearch("");
                setPeriod("all");
              }}
            >
              {label}
              {value === "active" && <span aria-hidden="true" />}
            </button>
          ))}
        </div>
      </div>
      <section
        className="recordings-selection"
        aria-label="Поиск и фильтры записей"
      >
        <div className="recordings-selection-fields">
          <label className="recordings-search-field">
            <span>Поиск по встречам</span>
            <span className="recordings-search">
              <Search size={17} aria-hidden="true" />
              <input
                type="search"
                aria-label="Поиск по встречам"
                placeholder="Название встречи"
                value={search}
                onChange={(event) => setSearch(event.target.value)}
              />
            </span>
          </label>
          <label
            className="recordings-conference-selector"
            htmlFor={selectionId}
          >
            <span>Встреча</span>
            <select
              aria-label="Встреча"
              id={selectionId}
              value={conferenceId}
              onChange={(event) => chooseConference(event.target.value)}
              disabled={!conferenceId && !visibleConferences.length}
            >
              {!conferenceId && <option value="">Выберите встречу</option>}
              {conferenceId &&
                !visibleConferences.some(
                  (item) => item.id === conferenceId,
                ) && (
                  <option value={conferenceId}>
                    {selected?.title || "Выбранная встреча"}
                  </option>
                )}
              {visibleConferences.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.title}
                </option>
              ))}
            </select>
          </label>
        </div>
        <ListPagination
          {...meetingPagination}
          label="Страницы выбора встречи"
        />
        {term &&
          conferences.isSuccess &&
          !meetingPagination.loading &&
          !visibleConferences.length && (
            <p className="recordings-selection-note" role="status">
              Встречи не найдены.
            </p>
          )}
        {conferences.isError && (
          <div className="recordings-error">
            <ErrorNotice>Не удалось загрузить список встреч.</ErrorNotice>
            <Button
              variant="outline"
              onClick={() => void conferences.refetch()}
            >
              Повторить загрузку встреч
            </Button>
          </div>
        )}
      </section>
      {!conferenceId && meetingPagination.loading && <Loading />}
      {!conferenceId &&
        !term &&
        conferences.isSuccess &&
        !meetingPagination.loading &&
        !visibleConferences.length && (
          <section className="recordings-empty">
            <Clapperboard size={36} aria-hidden="true" />
            <h2>
              {meetingView === "past"
                ? "Завершённых встреч пока нет"
                : "Встреч в эфире пока нет"}
            </h2>
            <p>
              После встречи с записью здесь можно будет открыть её материалы.
            </p>
            <Link className="text-link" to="/meetings">
              Перейти к встречам
            </Link>
          </section>
        )}
      {conferenceId && conference.isPending && <Loading />}
      {conferenceId &&
        (conference.isError || (conference.isSuccess && !selected)) && (
          <section className="recordings-empty">
            <h2>Встреча недоступна</h2>
            <ErrorNotice>
              Не удалось открыть выбранную встречу. Проверьте доступ или
              выберите другую.
            </ErrorNotice>
            <Button variant="outline" onClick={() => void conference.refetch()}>
              Повторить загрузку
            </Button>
          </section>
        )}
      {selected && !conference.isError && (
        <section
          className="recordings-library"
          aria-labelledby="recordings-selected-title"
        >
          <div className="recordings-library-heading">
            <div>
              <h2
                id="recordings-selected-title"
                ref={recordsHeading}
                tabIndex={-1}
              >
                {selected.title}
              </h2>
              {history.data?.item.owner.displayName &&
                !history.isError &&
                history.data.item.conference.id === conferenceId && (
                  <p className="recordings-library-context">
                    {formatDate(selected.finishedAt || selected.createdAt)} ·
                    Организатор {history.data.item.owner.displayName}
                  </p>
                )}
            </div>
          </div>
          <RecordingsListToolbar
            period={period}
            sort={sort}
            view={recordingView}
            onPeriodChange={setPeriod}
            onSortChange={setSort}
            onViewChange={setRecordingView}
          />
          {records.isError && !records.data ? (
            <div className="recordings-error">
              <ErrorNotice>
                Не удалось загрузить записи этой встречи. Проверьте доступ и
                попробуйте ещё раз.
              </ErrorNotice>
              <Button variant="outline" onClick={() => void records.refetch()}>
                Повторить загрузку записей
              </Button>
            </div>
          ) : recordPagination.loading ? (
            <Loading />
          ) : (
            <>
              <p className="recordings-results-summary" role="status">
                Найдено:{" "}
                {numberLabel.format(records.data?.total ?? visible.length)}
              </p>
              <div className="recordings-list" data-view={recordingView}>
                {visible.map((record) => (
                  <RecordingCard
                    key={record.uuid}
                    record={record}
                    conference={selected}
                    history={
                      history.isError ||
                      history.data?.item.conference.id !== conferenceId
                        ? undefined
                        : history.data.item
                    }
                  />
                ))}
              </div>
              {!visible.length && (
                <div className="recordings-empty">
                  <Clapperboard size={36} aria-hidden="true" />
                  <h3>
                    {period !== "all"
                      ? "В выбранном периоде записей нет"
                      : "Доступных записей пока нет"}
                  </h3>
                  <p>Выберите другую встречу или вернитесь сюда позже.</p>
                </div>
              )}
            </>
          )}
          <ListPagination
            {...recordPagination}
            label="Страницы записей"
            placement="bottom"
          />
          {["finished", "cancelled"].includes(selected.status) && (
            <Link
              className="recordings-history-link"
              to={PAST_CONFERENCES_PATH}
            >
              Завершённые встречи
            </Link>
          )}
        </section>
      )}
    </div>
  );
}
