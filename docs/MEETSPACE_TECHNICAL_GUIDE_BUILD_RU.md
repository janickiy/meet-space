# Сборка технического руководства MeetSpace

## Редакция от 22 декабря 2026 года

| Версия | Исходник | PDF | Страницы | Закладки |
| --- | --- | --- | ---: | ---: |
| Полная | [Markdown](MEETSPACE_TECHNICAL_GUIDE_RU.md) | [Руководство](MEETSPACE_TECHNICAL_GUIDE_RU.pdf) | 252 | 166 |
| Краткая | [Markdown](technical-documentation/MEETSPACE_TECHNICAL_GUIDE_RU.md) | [Руководство](technical-documentation/MEETSPACE_TECHNICAL_GUIDE_RU.pdf) | 103 | 69 |

В обеих версиях обновлены разделы о записи конференций, очереди PostgreSQL,
миграции `000109` и проверке установки. В них описана рабочая копия на базе
`7620796c7f19860c092c1e44c9c7487831936cad`. Хеш на обложке указывает на
базовый коммит. Для развёртывания выбирайте согласованный выпуск по
[инструкции обновления](DEPLOYMENT.md#recording-queue-upgrade).

У каждой версии свой Markdown и свой отчёт `*.render.json` рядом с PDF.
В отчёте указаны контрольные суммы исходника и PDF, номера страниц разделов
и предупреждения сборки. Полную версию также копируем в `output/pdf/`.
Архивные материалы `MEETSPACE_TECHNICAL_DOCUMENTATION_RU.*` хранятся отдельно.

## Проверка редакции

Все 355 страниц имеют альбомный формат A4. Проверка не выявила пустых
страниц, пропущенных символов и выхода за поля. В каждом PDF сохранены
пиксели 13 исходных PNG. Номера страниц всех закладок совпали с отчётами
сборки, внутренние ссылки ведут на существующие страницы. Для 56 блоков
Bash в полной версии и 18 в краткой проверен синтаксис через `bash -n`.

## Подготовка и сборка

Нужен Python 3.10 или новее и зависимости `docs/tools/requirements-pdf.txt`. На macOS используются Arial, Courier New и Arial Unicode, на Linux — DejaVu Sans и DejaVu Sans Mono.
При сборке этой редакции использованы ReportLab 4.4.10, Pillow 13.0.0, pypdf 6.21.4 и pdfplumber 0.11.9.
При другом наборе шрифтов или версиях библиотек повторно проверьте разбивку на страницы.

Запустите из корня проекта обе сборки и обновите копию полной версии.

```bash
python3 -m venv .venv-docs
.venv-docs/bin/pip install -r docs/tools/requirements-pdf.txt
.venv-docs/bin/python docs/tools/build_technical_guide.py
.venv-docs/bin/python docs/tools/build_technical_guide.py \
  --source docs/technical-documentation/MEETSPACE_TECHNICAL_GUIDE_RU.md \
  --output docs/technical-documentation/MEETSPACE_TECHNICAL_GUIDE_RU.pdf
mkdir -p output/pdf
cp docs/MEETSPACE_TECHNICAL_GUIDE_RU.pdf output/pdf/MEETSPACE_TECHNICAL_GUIDE_RU.pdf
```

Для каждого PDF скрипт выполняет два прохода, чтобы подставить в оглавление фактические номера страниц. Несовпадение раскладки между проходами вызывает ошибку. Главы, подглавы, PDF-закладки и ссылки читаются из соответствующего Markdown.

При другом расположении шрифтов задайте `--font-dir /абсолютный/путь/к/шрифтам`. Параметры `--date`, `--metadata-date` и `--commit` должны соответствовать редакции текста. Значения по умолчанию закреплены на этой редакции.

## Схемы

Редактируемые схемы сервисов находятся в `docs/assets/technical-guide/`, остальные прежние ER-схемы - в `docs/assets/technical-documentation/`. Нужны Node.js, `@viz-js/viz` и `sharp`, доступные обычному механизму поиска модулей:

```bash
node docs/tools/render_guide_diagrams.cjs
node docs/tools/render_admin_ldap_diagrams.cjs
```

Первый скрипт обслуживает четыре обзорные схемы; второй - admin-architecture и ldap-lifecycle. PDF подключает PNG. DOT и SVG сохраняются для последующего редактирования. Настройки размеров схем закреплены в GuideRenderer.

## Проверка PDF

Нужен Poppler (`pdftoppm`, `pdfinfo`):

```bash
.venv-docs/bin/python docs/tools/check_pdf.py \
  --pdf docs/MEETSPACE_TECHNICAL_GUIDE_RU.pdf \
  --output-dir tmp/pdfs/technical-guide-review \
  --render --contacts
.venv-docs/bin/python docs/tools/check_pdf.py \
  --pdf docs/technical-documentation/MEETSPACE_TECHNICAL_GUIDE_RU.pdf \
  --output-dir tmp/pdfs/technical-guide-short-review \
  --render --contacts
```

В обоих каталогах откройте `qa-report.json` и просмотрите PNG. Проверьте поля и кириллицу, читаемость таблиц и схем, оглавление и окончания глав. При добавлении схем отдельно проверьте сохранность изображений из предыдущей редакции.

Меняйте Markdown, затем пересобирайте PDF. Сохраняйте уникальные якоря и относительные пути изображений. Сборка документа не устанавливает приложение, не меняет БД, не публикует файлы на сервере и не отправляет изменения в Git.
