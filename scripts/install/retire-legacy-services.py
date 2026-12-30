#!/usr/bin/env python3
"""Drain and stop retired Compose services before installing their replacements.

Containers and volumes are retained. Only containers with both exact project and
service labels are selected; errors leave the deployment stopped before startup.
"""

import argparse
import json
import re
import subprocess
import sys
import time


LEGACY_SERVICES = {'worker': 8090, 'worker-debug': 8090, 'live-worker': 8093}
APPLICATION_SERVICES = ('api', 'api-debug', 'media-worker', 'record-worker',
                        'record-worker-debug', 'product-worker', 'frontend', *LEGACY_SERVICES)


# run выполняет команду Docker и возвращает вывод без передачи данных через стандартный ввод.
#
# @args
#   - args: команда и её аргументы.
def run(*args):
    """Capture only Docker diagnostics; never print environment or secret values."""
    return subprocess.run(args, check=True, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                          text=True).stdout.strip()


# legacy_containers находит контейнеры устаревшей службы проекта, включая остановленные.
#
# @args
#   - project: имя проекта Docker Compose.
#   - service: имя службы Compose.
def legacy_containers(project, service):
    """Match only the requested project and service, including stopped containers."""
    if not isinstance(project, str) or not re.fullmatch(r'[a-z0-9][a-z0-9_-]*', project):
        raise RuntimeError('Invalid Compose project name')
    containers = run('docker', 'ps', '--all', '--quiet', '--no-trunc',
                     '--filter', 'label=com.docker.compose.project=' + project,
                     '--filter', 'label=com.docker.compose.service=' + service).splitlines()
    for container in containers:
        if not re.fullmatch(r'[a-f0-9]{64}', container):
            raise RuntimeError('Cannot identify a legacy container safely')
        details = json.loads(run('docker', 'inspect', container))
        if len(details) != 1 or details[0].get('Id') != container:
            raise RuntimeError('Ambiguous legacy container identity')
        labels = details[0].get('Config', {}).get('Labels', {}) or {}
        if (labels.get('com.docker.compose.project') != project
                or labels.get('com.docker.compose.service') != service):
            raise RuntimeError('Legacy container labels changed; deployment aborted')
        state = details[0].get('State', {})
        if state.get('Paused') or state.get('Restarting') or state.get('Dead'):
            raise RuntimeError(service + ' requires operator inspection before replacement')
        if type(state.get('Running')) is not bool:
            raise RuntimeError('Unknown legacy container state')
        yield container, state['Running']


# stop_legacy_container отключает перезапуск устаревшего контейнера и останавливает его с сохранением
#   томов.
#
# @args
#   - service: имя устаревшей службы.
#   - container: идентификатор контейнера.
#   - running: признак запущенного контейнера.
def stop_legacy_container(service, container, running):
    """Leave the container and its volumes intact, including after daemon restart."""
    run('docker', 'update', '--restart=no', container)
    if running:
        run('docker', 'stop', '--time', '45', container)
    if run('docker', 'inspect', '--format', '{{.State.Running}}', container) != 'false':
        raise RuntimeError(service + ' did not stop; replacement was not started')
    print(service + ': stopped; container retained with restart disabled')


# retire выводит из работы устаревшие контейнеры после завершения активных задач.
#
# @args
#   - project: имя проекта Docker Compose.
#   - timeout: предельное время ожидания в секундах.
def retire(project, timeout=300):
    """Retire exact legacy containers in project after authenticated zero-active drain."""
    for service, port in LEGACY_SERVICES.items():
        for container, running in legacy_containers(project, service):
            if running:
                request = ('test -n "$METRICS_SECRET" && wget -qO- '
                           '--header="Authorization: Bearer $METRICS_SECRET" '
                           f'http://127.0.0.1:{port}/operations/drain')
                run('docker', 'exec', container, 'sh', '-ec',
                    request.replace('wget -qO-', 'wget -qO- --post-data=""'))
                deadline = time.monotonic() + timeout
                while True:
                    drained = json.loads(run('docker', 'exec', container, 'sh', '-ec', request))
                    if (drained.get('draining') is True and type(drained.get('active')) is int
                            and drained['active'] == 0):
                        break
                    if time.monotonic() >= deadline:
                        raise RuntimeError(service + ' still has active work; replacement was not started')
                    time.sleep(2)
            stop_legacy_container(service, container, running)


# check_legacy_queue проверяет очереди всех виртуальных хостов перед переходом на PostgreSQL.
#
# @args
#   - project: имя проекта Docker Compose.
#   - retire: остановить ли брокер после успешной проверки.
def check_legacy_queue(project, *, retire=False):
    """Check all virtual hosts before switching an existing project to PostgreSQL."""
    containers = list(legacy_containers(project, 'rabbitmq'))
    for container, running in containers:
        if not running:
            continue
        command = ('docker', 'exec', container, 'rabbitmqctl', '-q')
        vhosts = json.loads(run(*command, 'list_vhosts', 'name', '--formatter', 'json'))
        if not isinstance(vhosts, list) or not vhosts:
            raise RuntimeError('Cannot verify legacy queue virtual hosts')
        for vhost in vhosts:
            if not isinstance(vhost, dict) or not isinstance(vhost.get('name'), str):
                raise RuntimeError('Cannot identify legacy queue virtual host')
            queues = json.loads(run(*command, 'list_queues', '-p', vhost['name'], 'name',
                                    'messages_ready', 'messages_unacknowledged', '--formatter', 'json'))
            if not isinstance(queues, list):
                raise RuntimeError('Cannot verify legacy queues')
            for queue in queues:
                if (not isinstance(queue, dict) or not isinstance(queue.get('name'), str)
                        or any(type(queue.get(key)) is not int or queue[key] < 0
                               for key in ('messages_ready', 'messages_unacknowledged'))):
                    raise RuntimeError('Cannot verify legacy queue message counts')
                if queue['messages_unacknowledged'] or (queue['messages_ready'] and not queue['name'].endswith('.failed')):
                    raise RuntimeError('Legacy queues still have pending work. Freeze new recordings, '
                                       'let the previous workers finish processing and retry.')
                if queue['messages_ready']:
                    print('Warning: review quarantined .failed messages manually; legacy data is retained.',
                          file=sys.stderr)
    if retire:
        for container, running in containers:
            stop_legacy_container('rabbitmq', container, running)


# require_migration_quiescence блокирует однократную миграцию схемы, пока в проекте работают
#   приложения.
#
# @args
#   - project: имя проекта Docker Compose.
def require_migration_quiescence(project):
    """Block the one-time destructive schema transition while an application is running.

    A missing ledger (including a fresh database) needs the same check. Once the
    exact cleanup migration is recorded, normal future release behavior resumes.
    No database content, container or volume is changed by this preflight.
    """
    if not isinstance(project, str) or not re.fullmatch(r'[a-z0-9][a-z0-9_-]*', project):
        raise RuntimeError('Invalid Compose project name')
    postgres = run('docker', 'ps', '--quiet', '--no-trunc',
                   '--filter', 'label=com.docker.compose.project=' + project,
                   '--filter', 'label=com.docker.compose.service=postgres').splitlines()
    if len(postgres) > 1:
        raise RuntimeError('Ambiguous PostgreSQL container; inspect the selected project')
    if postgres:
        container = postgres[0]
        if not re.fullmatch(r'[a-f0-9]{64}', container):
            raise RuntimeError('Cannot identify PostgreSQL safely')
        query = ('PGPASSWORD="$POSTGRES_PASSWORD" exec psql -XqAt -v ON_ERROR_STOP=1 '
                 '-U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "$1"')
        ledger = run('docker', 'exec', container, 'sh', '-ec', query, 'sh',
                     "SELECT to_regclass('public.release_schema_migrations') IS NOT NULL")
        if ledger not in ('t', 'f'):
            raise RuntimeError('Cannot determine the migration ledger state')
        if ledger == 't':
            applied = run('docker', 'exec', container, 'sh', '-ec', query, 'sh',
                          "SELECT EXISTS (SELECT 1 FROM public.release_schema_migrations "
                          "WHERE name IN ('000037_remove_speech_features.up.sql', "
                          "'000050_table_baseline.up.sql'))")
            if applied == 't':
                return
            if applied != 'f':
                raise RuntimeError('Cannot determine the speech cleanup migration state')
    for service in APPLICATION_SERVICES:
        running = run('docker', 'ps', '--quiet', '--no-trunc',
                      '--filter', 'label=com.docker.compose.project=' + project,
                      '--filter', 'label=com.docker.compose.service=' + service)
        if running:
            raise RuntimeError('Migration 000037 requires a maintenance window: freeze new work, '
                               'drain and stop ALL application services, and verify a database/object '
                               'backup before retrying. Still running: ' + service + '. '
                               'Old images cannot be rolled back after cleanup without restoring the backup.')


# main определяет проект Compose и запускает выбранные проверки перед миграцией.
def main():
    """Accept an explicit project or obtain its name from a read-only Compose render."""
    parser = argparse.ArgumentParser(description=__doc__)
    selection = parser.add_mutually_exclusive_group(required=True)
    selection.add_argument('--project')
    selection.add_argument('--compose', nargs=argparse.REMAINDER)
    parser.add_argument('--check-migration', action='store_true')
    parser.add_argument('--retire-queue', action='store_true',
                        help='Stop the empty legacy broker after freezing new recordings')
    args = parser.parse_args()
    project = args.project
    if args.compose is not None:
        if args.compose[:2] != ['docker', 'compose']:
            raise RuntimeError('--compose requires docker compose; select a Docker context through DOCKER_CONTEXT for both commands')
        project = json.loads(run(*args.compose, 'config', '--format', 'json')).get('name', '')
    retire(project)
    if args.check_migration:
        require_migration_quiescence(project)
    if args.check_migration or args.retire_queue:
        check_legacy_queue(project, retire=args.retire_queue)


if __name__ == '__main__':
    try:
        main()
    except (OSError, ValueError, RuntimeError, subprocess.CalledProcessError) as error:
        message = str(error) if not isinstance(error, subprocess.CalledProcessError) else 'Docker command failed'
        print('Legacy service retirement stopped: ' + message, file=sys.stderr)
        sys.exit(1)
