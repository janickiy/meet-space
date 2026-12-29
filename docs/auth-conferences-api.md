# Аккаунты, авторизация и конференции

Все пути в таблицах имеют префикс `/api/v1`.
Полный каталог — [API_REFERENCE.md](API_REFERENCE.md).

## Настройка и общий контракт

`JWT_SECRET` обязателен для API: минимум 32 байта. Его смена делает старые JWT
недействительными. Не помещайте секрет в Git или `VITE_*`. Для локального старта,
внешней Docker-сети и согласования HTTP/HTTPS используйте [README](../README.md).
API применяет миграции при `AUTO_MIGRATE=true` (локальное значение по умолчанию);
production использует отдельную миграцию до запуска обновлённого API.

`HTTP_TRUSTED_PROXIES` содержит только реальные IP/CIDR доверенных прокси.
По умолчанию адрес из перенаправленных заголовков IP не считается доверенным. Вход и регистрация (login/register) ограничиваются через Redis:
10/5 запросов в минуту на IP по умолчанию; `429` — превышение,
`500 rate limit unavailable` — недоступность механизма ограничения запросов.

JSON использует camelCase. Идентификатор действующего пользователя берётся из
Bearer JWT. Неизвестные поля и несколько JSON-документов отвергаются;
обычный декодер JSON ограничивает тело 32 КиБ. Для маршрутов загрузки файлов и телеметрии
действуют отдельные лимиты. Операции авторизации в браузере проверяют точное совпадение
Origin с `PUBLIC_FRONTEND_URL` (включая схему и порт), отклоняют `Sec-Fetch-Site:
cross-site` и требуют `application/json` для непустого тела. CLI без Origin и
Fetch Metadata разрешён. Cookie не заменяет Bearer на остальных REST-маршрутах.

## Пользователь и сессия

Для локальной авторизации у email удаляются пробелы по краям, приводится к нижнему регистру, допускает один адрес
без отображаемого имени и не более 254 байт. Пароль — 8–128 Unicode-символов, без удаления пробелов по краям;
обязательных цифр или спецсимволов нет. `displayName` при регистрации необязателен,
после удаления пробелов по краям ограничен 100 символами. Пустое имя хранится как NULL; имя участника
по умолчанию — `Participant`. Изменение профиля требует непустое имя 1–100 символов.

Пароль хранится как хеш Argon2id в формате PHC: соль 16 байт, память 64 МиБ, 3 прохода,
4 потока, результат 32 байта. Неизвестный email и неверный пароль дают одинаковый
`401 invalid email or password`. DTO пользователя содержит `id`, `email`,
`displayName`, `authSource` (`local` или `ldap`), `isAdmin`, `createdAt`, `updatedAt`, необязательный
`guestConferenceId`; пароль, его хеш и секрет обновления сессии не возвращаются.

JWT HS256 имеет TTL 3600 секунд, `sub`, `iat`, `exp`, issuer `go-recorder`,
audience `go-recorder-api`; у постоянной сессии есть `sid`. API дополнительно
проверяет существование и отзыв SID в PostgreSQL. HttpOnly cookie позволяет
автоматически обновлять JWT без часового выхода; серверная сессия не имеет
тайм-аута простоя. Подробности cookie, переподключений и нескольких аккаунтов —
[PERSISTENT_AUTH.md](PERSISTENT_AUTH.md), [account-management.md](account-management.md).
Регистрация возвращает профиль; для начала сессии нужно выполнить вход.

## API аккаунтов

| Метод и путь | Доступ и запрос | Ответ и значимые ошибки |
| --- | --- | --- |
| `POST /auth/register` | Публичный; same-origin.<br>JSON: email*; password* 8–128 символов; displayName ≤100, необязателен | 201: status, user.<br>409 email занят; 422 поля; 403 origin; 415 Content-Type |
| `POST /auth/login` | Публичный; same-origin.<br>JSON: email*, password* | 200: status, accessToken, tokenType, expiresIn, user; Set-Cookie.<br>401 неверные данные; 409 лимит 5 аккаунтов в браузере; 403 origin; 415 Content-Type |
| `POST /auth/qr/start`, `/auth/qr/preview`, `/auth/qr/finish` | Подписи нового устройства, same-origin | Одноразовая заявка, предварительная проверка и отдельный вход с cookie. [Контракт QR](QR_AUTH.md) |
| `POST /auth/qr/request`, `/auth/qr/approve` | Bearer с действующим SID, same-origin | Чтение публичного предложения и одобрение подписями доверенного устройства и ключа управления. [Контракт QR](QR_AUTH.md) |
| `GET /auth/providers` | Публичный; без тела | 200: `{ldap:{enabled:boolean,label:"Корпоративный вход"}}`; `Cache-Control: no-store`.<br>503 недоступна конфигурация. Адрес каталога, DN и секреты не возвращаются |
| `POST /auth/ldap/login` | Публичный; same-origin.<br>JSON: login*, password*; логин каталога вместо email | 200: LoginResponse и cookie обычной пользовательской сессии.<br>401 неверный логин/пароль, нет допуска каталога или LDAP выключен; 403 origin/локальная блокировка; 409 конфликт идентичности/лимит аккаунтов; 415 Content-Type; 429 лимит попыток; 503 каталог недоступен |
| `POST /auth/refresh` | Cookie; same-origin.<br>Пусто или JSON {userId}; meetrix_session либо meetrix_account_<userId> | 200: LoginResponse; обновлённые cookie.<br>401 отсутствует/отозвана сессия; 403 другой аккаунт/origin; 503 сессии выключены |
| `POST /auth/accounts/list` | Cookie; same-origin.<br>Пусто или {}; cookies meetrix_account_<id> | 200: status, items: User[]; недействительные cookies удаляются.<br>409 лимит аккаунтов; 503 сессии выключены; 403 origin |
| `POST /auth/accounts/switch` | Cookie; same-origin.<br>JSON: userId* канонический UUID; его meetrix_account_<id> | 200: LoginResponse; Set-Cookie meetrix_session.<br>401 cookie недействителен; 403 несовпадение владельца; 422 UUID; 503 функция выключена |
| `POST /auth/logout` | Cookie; same-origin; Bearer необязателен.<br>Пусто или JSON {userId}; cookie сеанса; опциональный Bearer для привязки доступа | 200: status=success; удаление соответствующих cookies.<br>403 origin; 400 JSON; 503 нет session service |
| `GET /auth/me` | Bearer; гость допустим в своей области.<br>Без тела и параметров URL | 200: status, user; у гостя email пустой, guestConferenceId.<br>401 отсутствует аккаунт/сессия |
| `PATCH /auth/me` | Bearer аккаунта.<br>JSON: displayName* 1–100 символов без управляющих символов | 200: status, user.<br>422 имя; 403 гостевой scope |
| `DELETE /auth/me` | Bearer аккаунта; same-origin.<br>JSON: password* | 200: status=success; удаление cookies аккаунта.<br>422 неверный/пустой пароль; 403 origin/гость; 503 нет account service |
| `POST /auth/session` | Bearer аккаунта; same-origin.<br>Пусто или {userId}; используется аккаунт Bearer, его cookie либо meetrix_session | 200: LoginResponse; cookies.<br>401 недействительный доступ; 403 гость/origin; 503 сессии выключены |

`LoginResponse` — `{status,accessToken,tokenType:"Bearer",expiresIn,user}`.
Выход возвращает `{status:"success"}`, без обязательного поля `message`.
Удаление аккаунта также может вернуть `409`, если остаются собственные группы,
незавершённые встречи или активное участие в звонке/конференции. Оно требует
пароль текущего аккаунта и отзывает все его сессии; общая история сохраняется
по правилам [удаления аккаунтов](account-management.md).

### Корпоративный вход

Полные маршруты — `GET /api/v1/auth/providers` и
`POST /api/v1/auth/ldap/login`. Первый сообщает доступность способа входа, второй
проверяет корпоративные реквизиты через настроенный каталог. У `login` удаляются
пробелы по краям; он должен быть непустым и занимать не более 254 байт UTF-8.
Пароль не обрезается, должен быть непустым и занимать не более 4096 байт;
нулевые символы не допускаются.
Публичный ответ не раскрывает, существует ли пользователь в каталоге и почему
он не прошёл проверку группы доступа.

LDAP-вход не перенаправляет неудачную попытку в локальный вход и не объединяет
аккаунты только по совпадению email. Успешный вход использует обычные SID,
обновление сессии и переключение до пяти аккаунтов в браузере. В режиме LDAP
`/auth/login` проверяет корпоративный email и пароль в каталоге. При
[подключении по QR-коду](QR_AUTH.md) доступ проверяется по уже связанной
идентичности в каталоге без повторной передачи пароля.
У LDAP-аккаунтов имя и email управляются каталогом; изменение имени через
`PATCH /auth/me` и самостоятельное удаление через `DELETE /auth/me` возвращают
`403`. Восстановление локального пароля не создаёт пароль для LDAP-аккаунта.
Настройка подключения, синхронизация и ограничения описаны в
[руководстве LDAP и Active Directory](LDAP.md).

## API конференций и приглашений

| Метод и путь | Доступ и запрос | Ответ и значимые ошибки |
| --- | --- | --- |
| `POST /conferences` | Bearer аккаунта.<br>JSON: title* 1–200; waitingRoomEnabled; scheduledAt RFC3339 в будущем; plannedDurationMin 1–1440 только с scheduledAt | 201: status, item: Conference.<br>422 название/расписание; 403 гость |
| `GET /conferences` | Bearer аккаунта.<br>Параметры URL: limit 1–100 (20), offset ≥0 (0) | 200: status, items: Conference[].<br>422 неверные параметры пагинации; 403 гость |
| `GET /conferences/:id` | Bearer; доступ к истории конференции.<br>id UUID | 200: status, item: Conference.<br>403 нет допуска; 404 конференция |
| `POST /conferences/:id/start` | Bearer; owner конференции.<br>id; пусто или {} | 200: status, item с status=active.<br>403 чужой owner; 409 недопустимый переход; 404 |
| `POST /conferences/:id/finish` | Bearer; owner конференции.<br>id; пусто или {} | 200: status, item с status=finished.<br>403; 409 если не active; 404 |
| `POST /conferences/:id/cancel` | Bearer; owner конференции.<br>id; пусто или {} | 200: status, item с status=cancelled.<br>403; 409 недопустимый переход; 404 |
| `POST /conferences/:id/join` | Bearer в разрешённой области.<br>id; пусто либо JSON {inviteCode}; для нового членства нужен действующий inviteCode | 200: status, item: Participant, включая admissionState.<br>403 неверное приглашение/rejected/kicked; 409 состояние конференции; 422 code |
| `POST /conferences/:id/leave` | Bearer; собственное членство.<br>id; пусто или {} | 200: status, item: Participant.<br>403 нет членства; 404 |
| `GET /conferences/:id/participants` | Bearer; доступ к истории.<br>id; limit 1–100 (20), offset ≥0 | 200: status, items: Participant[].<br>403 нет допуска; 404; 422 неверные параметры пагинации |
| `GET /conferences/:id/participants/me` | Bearer; собственное членство.<br>id | 200: status, item: Participant.<br>403/404 нет доступного членства |
| `POST /conferences/:id/participants/:participantId/admission` | Bearer; вошедший owner/co_host.<br>id, participantId UUID; JSON decision*=admit/reject | 200: status, item: Participant.<br>403 роль; 409 состояние допуска/конференции; 422 decision; 404 |
| `PUT /conferences/:id/schedule` | Bearer; owner.<br>id; JSON scheduledAt* RFC3339 в будущем; plannedDurationMin 1–1440 | 200: status, item: Conference.<br>403 не owner; 409 конференция не scheduled; 422 время/длительность; 404 |
| `GET /conferences/:id/history` | Bearer; доступ к истории.<br>id | 200: status, item: conference, owner, durationSec, participantCount, participants, participantsTruncated, recordings, chatAvailable, chatReadOnly.<br>403; 409 ещё не завершена; 404 |
| `GET /me/conferences` | Bearer аккаунта.<br>Параметры URL: view=upcoming/active/past (upcoming), scope=all/owned/participating (all), sort=newest/oldest (newest), status, from/to RFC3339, cursor, limit 1–100 (20). При изменении сортировки cursor сбрасывается | 200: status, items: Conference[], nextCursor.<br>422 фильтры/курсор; 403 гость |
| `GET /conference-invites/:code` | Публичный.<br>code приглашения | 200: status, item: id,title,status,waitingRoomEnabled,scheduledAt.<br>404 неизвестный/недоступный code |
| `POST /conference-invites/:code/join` | Bearer аккаунта.<br>code; пусто или {} | 200: status, item: Participant.<br>403 запрет повторного входа; 404 code; 409 состояние |
| `PUT /conferences/:id/participants/me/media` | Bearer; собственное вошедшее членство.<br>id; JSON connectionId* UUID подключенной сессии, sequence* целое 1–9007199254740991; microphoneEnabled,cameraEnabled,screenSharing bool | 200: status,item: Participant; старый/повторный sequence игнорируется.<br>403 нет допуска/подключения/источник заблокирован; 409 комната не active/created; 422 поля |
| `POST /conferences/:id/participants/:participantId/moderation` | Bearer; owner; co_host ограниченно.<br>id,participantId; JSON action*=mute/camera/screen/kick/role; blocked* для медиа; role*=co_host/participant для role | 200: status, item: Participant.<br>403 запрещенная цель/роль; 422 несовместимые поля; 404 |

| Метод и путь | Доступ и запрос | Ответ и значимые ошибки |
| --- | --- | --- |
| `POST /conference-invites/:code/guest` | Публичный; при возобновлении гостевой Bearer.<br>code; JSON displayName*; Authorization необязателен и должен содержать гостевой токен | 200: status,accessToken,tokenType=Bearer,expiresIn=3600,user,item: Participant.<br>401 ошибочный токен; 403 обычный аккаунт/другая конференция/отклонен; 404 code; 409 завершена; 422 имя; 429 |
| `GET /conferences/:id/invitation-users` | Аккаунт; owner либо вошедший co_host в active конференции.<br>id; query* 2–100 символов | 200: status,items: id,email,displayName.<br>422 query; 403 роль; 409 конференция завершена; 404 |
| `POST /conferences/:id/invitations` | Аккаунт; owner либо вошедший co_host в active конференции.<br>id; JSON emails[] и/или userIds[] UUID; всего 1–20 адресатов | 202: status,items: InvitationResult[] (id,email,userId,status).<br>422 список/email; 403 роль; 409 конференция закрыта; 404 |

`GET /conferences` — список сохранённых участий с пагинацией по смещению, а не список
живых подключений. Для вкладок интерфейса используется `GET /me/conferences`
с `view=upcoming|active|past` и курсорной пагинацией. История доступна по
`GET /conferences/:id/history`, а не `/history/:id`. Сводка истории возвращается
только после завершения/отмены. `invitation-users` — поиск адресатов организатором;
его email-проекция отличается от безопасного поиска собеседников `GET /users`.

### DTO

Conference: `id`, `ownerId`, `title`, `inviteCode`, `inviteUrl`, `status`,
`createdAt`, `updatedAt`, допускающие null `startedAt`/`finishedAt`, `waitingRoomEnabled`,
`scheduledAt`, `plannedDurationMin`. Название после удаления пробелов по краям — 1–200 символов.
`inviteUrl` — относительный серверный маршрут получения приглашения `/api/v1/conference-invites/:code`;
страница браузера — `/i/:code`. Секрет приглашения: 24 случайных байта,
base64url без символов заполнения (32 символа); публичный запрос приглашения раскрывает только
`id,title,status,waitingRoomEnabled,scheduledAt`.

Participant: `id`, `conferenceId`, `userId`, `displayName`, `role`, `status`,
`joinedAt`, `leftAt`, `createdAt`, `updatedAt`, `admissionState`,
`admissionDecidedAt`, `admissionVersion`, флаги `microphoneEnabled`,
`cameraEnabled`, `screenSharing`, `microphoneBlocked`, `cameraBlocked`,
`screenBlocked` и `mediaPolicyVersion`. Членство не равно WebRTC-присутствию;
физические подключения отслеживаются отдельно.

### Жизненный цикл и права

- `created|scheduled → active → finished`; отмена разрешена из `created|scheduled`.
  Состояние встречи меняет только owner, даже если он ещё не joined или уже left.
  Участие организатора создаётся как `left/admitted` с пустыми датами подключения.
- `scheduledAt` — будущий RFC3339 timestamp с часовым поясом; длительность
  1–1440 минут возможна только вместе с расписанием. Изменить время можно
  только в `scheduled`. Автоматического начала/окончания по времени нет.
- Новый зарегистрированный участник входит только с действующим кодом.
  Приглашение сразу даёт `admitted`, в том числе прежнему `waiting`, независимо
  от `waitingRoomEnabled`. В `scheduled` аккаунт получает/сохраняет членство
  без подключения (`left`); после старта входит во встречу.
- Вход без кода разрешён уже существующему участнику и сохраняет прежний допуск.
  `rejected`/`kicked` не обходятся повторным приглашением. Администратор приложения
  не получает автоматически полномочия организатора конкретной встречи.
- Повтор joined/leave идемпотентен. Обычный выход сохраняет разрешённую историю;
  завершение закрывает joined-членства и запускает остановку активной записи.
- Чтение истории требует `admitted` и `joined|left`. Для живого участия требуется
  `joined`. Ожидающие не получают медиакомнату и приватную историю; состояние
  своего членства читают через `/participants/me`.
- Допуском управляют присоединившиеся owner/co_host. Для модерации co_host ограничен
  действиями mute/screen/kick против обычных участников; назначение ролей и
  управление запретом камеры доступны только owner. Ни одна команда не включает физическое
  устройство удалённо: снятие запрета разрешает участнику включить его самому.

### Гостевой вход

`/i/:code` открывает экран подготовки к встрече без создания участника. На публичном экране приглашения браузер запрашивает камеру и микрофон
согласно сохранённым настройкам; пользователь может отказать или выключить их. API гостевого входа
вызывается после «Подключиться». Гость получает обычный user UUID с
`guestConferenceId`, JWT на один час и роль `guest`, но не постоянную cookie-сессию.
Повтор `/guest` с гостевым Bearer той же встречи сохраняет participant ID и допуск;
новое посещение без прежней сессии создаёт новую гостевую идентичность.

Гость не входит в ещё запланированную или закрытую встречу. Разрешены только API
его встречи и `/auth/me`, `/auth/logout`, `/capabilities`, `/webrtc/config`.
Создание встреч, личные и групповые чаты, папки, звонки и административные функции недоступны.
Начать/остановить/удалить запись гость не может. Приглашение не отменяет
исключение/отказ текущей гостевой идентичности.

## Ошибки и совместимость

Обычная ошибка: `{status:"failed",message:"безопасное описание"}`.
`400` — некорректный JSON; `401` — токен/сессия/логин; `403` — права или Origin;
`404` — недоступный ресурс; `409` — конфликт состояния/повтора; `415` — MIME;
`422` — поля/UUID/пагинация; `429` — лимит; `500/503` — отказ обработки/зависимости.
Конкретные права проверяются заново сервером; UUID ресурса их не предоставляет.

Публичные `/api/v1/records*`, `/api/records*` и отладочный API обработчика записи удалены.
Используйте `/api/v1/conferences/:id/recordings*`. Старые записи не получают
фиктивных владельцев; ранее выданные подписанные URL действуют до исходного срока.
Таблицы сессий добавлены миграцией 26, guest scope — 23; текущая схема также
содержит изменения чатов, звонков, групп и папок. Откат отдельных ранних миграций
не является безопасным способом отката текущего приложения.

## Исходный код

Основные файлы: [platform_routes.go](../internal/transport/http/platform_routes.go),
[обработчики авторизации](../internal/app/auth), [обработчики конференций](../internal/app/conferences),
[модели](../internal/domain/conferences),
[транзакции членства](../internal/infrastructure/postgres/conference_repository.go).
