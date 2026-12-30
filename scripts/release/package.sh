#!/usr/bin/env bash
# Закрепляет образы digest/ID и архивирует локальную репетицию либо публикует registry-релиз.
set -euo pipefail
source "$(dirname "$0")/common.sh"
build= output= mode= security=true infrastructure_manifest= low_memory=false collect_security_failures=false
while (($#)); do
  case "$1" in
    --build) build="$2"; shift 2;; --output) output="$2"; shift 2;;
    --mode) mode="$2"; shift 2;; --skip-security-local) security=false; shift;;
    --infrastructure-manifest) infrastructure_manifest="$2"; shift 2;;
    --low-memory) low_memory=true; shift;;
    --collect-security-failures) collect_security_failures=true; shift;;
    *) fail "Unknown package argument: $1";;
  esac
done
[[ "$mode" == registry || "$mode" == archive || "$mode" == local ]] || fail "--mode must be registry, archive or local"
[[ "$collect_security_failures" == false || "$mode" == archive ]] || fail "--collect-security-failures is allowed only with --mode archive"
[[ "$build" == /* && -f "$build" && "$output" == /* ]] || fail "Absolute --build and --output paths required"
[[ "$mode" == local || "$security" == true ]] || fail "A deployable release cannot skip security gates"
[[ "$mode" == local || "$(jq -r .sourceDirty "$build")" == false ]] || fail "Dirty source cannot be published as a release"
layout="$(jq -r '.deploymentLayout // "classic"' "$build")"
[[ "$layout" == classic || "$layout" == hardened-shared-host ]] || fail "Unsupported release layout"
select_release_services "$layout"
# Reject historical build manifests before scanning, exporting or publishing any image.
jq -e --arg services "${RELEASE_SERVICES[*]}" --arg built "${RELEASE_BUILD_SERVICES[*]}" '
  .images as $images
  | ($images | type == "object")
  and all(($built | split(" "))[]; $images[.] | type == "string" and test("[^[:space:]]"))
  and ((($images | keys) - ($services | split(" "))) | length == 0)' "$build" >/dev/null \
  || fail "Incompatible build inventory: rebuild this source with record-worker and the admin proxy; old images cannot be relabelled"
IMAGE_PLATFORM="$(jq -r '.platform // ""' "$build")"
export IMAGE_PLATFORM
platform_options=()
if [[ -n "$IMAGE_PLATFORM" ]]; then
  [[ "$IMAGE_PLATFORM" == linux/amd64 || "$IMAGE_PLATFORM" == linux/arm64 ]] || fail "Invalid package platform"
  platform_options=(--platform "$IMAGE_PLATFORM")
fi

# matches_package_platform проверяет совпадение ОС и архитектуры образа из стандартного ввода с
#   платформой пакета.
matches_package_platform() {
  jq -e --arg platform "$IMAGE_PLATFORM" 'length == 1 and (.[0].Os + "/" + .[0].Architecture == $platform)' >/dev/null
}

# inspect_package_image получает описание образа для платформы пакета.
# Сначала проверяет образ по умолчанию, поскольку Docker 28.0 позволяет выбрать платформу
# при экспорте, но не поддерживает этот параметр в команде inspect.
#
# @args
#   - $1: имя или идентификатор упаковываемого образа.
inspect_package_image() {
  local ref="$1" inspected
  if [[ -z "$IMAGE_PLATFORM" ]]; then
    docker image inspect "$ref"
    return
  fi
  if ! inspected="$(docker image inspect "$ref" 2>/dev/null)" ||
    ! matches_package_platform <<<"$inspected"; then
    inspected="$(docker image inspect --platform "$IMAGE_PLATFORM" "$ref")" || return
    matches_package_platform <<<"$inspected" || return
  fi
  printf '%s\n' "$inspected"
}

if [[ -n "$infrastructure_manifest" ]]; then
  [[ "$infrastructure_manifest" == /* && -f "$infrastructure_manifest" ]] || fail "--infrastructure-manifest must name an existing absolute path"
  jq -e --arg mode "$mode" '.schemaVersion == 1 and .artifactMode == $mode and (.images | type == "object")' "$infrastructure_manifest" >/dev/null || fail "Infrastructure manifest mode must match the package mode"
  dependencies=(minio postgres redis coturn prometheus)
  if [[ "$layout" == classic ]]; then dependencies+=(grafana); fi
  for dependency in "${dependencies[@]}"; do
    dependency_ref="$(jq -er --arg service "$dependency" '.images[$service]' "$infrastructure_manifest")" || fail "Infrastructure manifest misses $dependency"
    if [[ "$mode" == local || "$mode" == archive ]]; then
      [[ "$dependency_ref" =~ ^sha256:[a-f0-9]{64}$ ]] || fail "Local infrastructure must use immutable image IDs"
    else
      [[ "$dependency_ref" =~ ^[a-zA-Z0-9][a-zA-Z0-9./:_-]+@sha256:[a-f0-9]{64}$ ]] || fail "Registry infrastructure must use immutable digests"
    fi
  done
fi
mkdir -p "$output"
[[ ! -e "$output/release.json" ]] || fail "Manifest already exists; choose a new package directory"
manifest="$(jq 'del(.registry) | .images={} | .sourceFingerprintVerified=true' "$build")"
if [[ -n "$infrastructure_manifest" ]]; then
  manifest="$(jq --arg sha "$(file_sha256 "$infrastructure_manifest")" --arg version "$(jq -r .version "$infrastructure_manifest")" '.infrastructureReused=true | .infrastructureManifestSHA256=$sha | .infrastructureVersion=$version' <<<"$manifest")"
fi
references=()
security_failures=()
for service in "${RELEASE_SERVICES[@]}"; do
  reuse_infrastructure=false
  built_ref=
  case "$service" in
    minio|postgres|redis|coturn|prometheus|grafana)
      if [[ -n "$infrastructure_manifest" ]]; then reuse_infrastructure=true; fi;;
  esac
  if [[ "$reuse_infrastructure" == true ]]; then
    ref="$(jq -er --arg service "$service" '.images[$service]' "$infrastructure_manifest")"
  else
    built_ref="$(jq -r --arg service "$service" '.images[$service] // ""' "$build")"
    if [[ -n "$built_ref" ]]; then
      ref="$built_ref"
    else
      case "$service" in
        postgres) ref=postgres:16.16-alpine;; redis) ref=redis:7.4.12-alpine;;
        coturn) ref=coturn/coturn:4.19.2-r0;;
        prometheus)
          if [[ "$layout" == hardened-shared-host ]]; then ref=prom/prometheus:v3.15.1;
          else ref=prom/prometheus:v3.5.5; fi;;
        grafana) ref=grafana/grafana:12.2.10;;
      esac
    fi
  fi
  if ! inspected="$(inspect_package_image "$ref" 2>/dev/null)"; then
    if [[ "$reuse_infrastructure" == true ]]; then
      [[ "$mode" == registry ]] || fail "Infrastructure image missing for $service; load its archived release first"
      docker pull ${platform_options[@]+"${platform_options[@]}"} "$ref"
    else
      case "$service" in postgres|redis|coturn|proxy|prometheus|grafana) docker pull ${platform_options[@]+"${platform_options[@]}"} "$ref";; *) fail "Built image missing or has the wrong platform: $service ($ref)";; esac
    fi
    inspected="$(inspect_package_image "$ref")" || fail "Could not inspect image for $service ($ref) on the package platform"
  fi
  if [[ "$reuse_infrastructure" == false && -n "$built_ref" ]]; then
    jq -e --arg version "$(jq -r .version "$build")" --arg commit "$(jq -r .commit "$build")" '
        .[0].Config.Labels | .["org.opencontainers.image.version"] == $version
        and .["org.opencontainers.image.revision"] == $commit' <<<"$inspected" >/dev/null || fail "Built image provenance mismatch for $service"
      if ! jq -e --arg source "$(jq -r .sourceSHA256 "$build")" '.[0].Config.Labels["io.go-recorder.source-sha256"] == $source and $source != "null"' <<<"$inspected" >/dev/null; then
        [[ "$mode" == local ]] || fail "Source fingerprint mismatch for $service"
        manifest="$(jq '.sourceFingerprintVerified=false' <<<"$manifest")"
      fi
  fi
  if [[ "$security" == true ]]; then
    [[ "${TRIVY_IMAGE:-}" =~ @sha256:[a-f0-9]{64}$ ]] || fail "TRIVY_IMAGE must pin the approved scanner by digest"
    # Критические и высокие находки блокируют пакет; полный SBOM сохраняется вместе с ним.
    scan_command=(bash "$RELEASE_ROOT/scripts/release/scan-image.sh" "$ref" "$service" "$output")
    if [[ "$low_memory" == true ]]; then scan_command+=(--low-memory); fi
    if "${scan_command[@]}"; then
      :
    else
      scan_status=$?
      [[ "$collect_security_failures" == true ]] || exit "$scan_status"
      security_failures+=("$service")
      printf 'Security scan failed for %s (exit %s); collecting remaining image reports.\n' "$service" "$scan_status" >&2
      continue
    fi
    manifest="$(jq --arg service "$service" --arg scan "$(file_sha256 "$output/$service.scan.json")" --arg sbom "$(file_sha256 "$output/$service.sbom.json")" '.securityEvidence[$service]={scanSHA256:$scan,sbomSHA256:$sbom}' <<<"$manifest")"
  fi
  if [[ "$reuse_infrastructure" == true ]]; then
    # Инфраструктура имеет собственное происхождение и не перепубликуется вместе с приложением.
    immutable="$ref"
  elif [[ "$mode" == registry ]]; then
    if [[ -n "$built_ref" ]]; then
      if docker manifest inspect "$ref" >/dev/null 2>&1; then fail "Release tag already exists in registry: $service; retrieve its previous manifest instead of replacing it"; fi
      docker push "$ref"
    fi
    repo="${ref%:*}"
    immutable="$(inspect_package_image "$ref" | jq -er --arg repo "$repo" '.[0].RepoDigests[] | select(startswith($repo+"@"))' | head -1)"
    [[ -n "$immutable" ]] || fail "Registry digest missing for $service"
  else immutable="$(jq -er '.[0].Id' <<<"$inspected")"; fi
  references+=("$ref")
  manifest="$(jq --arg service "$service" --arg ref "$immutable" '.images[$service]=$ref' <<<"$manifest")"
done
if ((${#security_failures[@]})); then
  fail "Image security gates failed for: ${security_failures[*]}. No release manifest or image archive was produced."
fi
manifest="$(jq --arg mode "$mode" --argjson security "$security" '.artifactMode=$mode | .securityScanned=$security' <<<"$manifest")"
# Записываем манифест только после успешного экспорта всех образов.
if [[ "$mode" == local || "$mode" == archive ]]; then
  docker image save ${platform_options[@]+"${platform_options[@]}"} --output "$output/images.tar" "${references[@]}"
  if [[ "$mode" == archive ]]; then
    manifest="$(jq --arg sha "$(file_sha256 "$output/images.tar")" '.archiveSHA256=$sha' <<<"$manifest")"
  fi
fi
printf '%s\n' "$manifest" > "$output/release.json"
for file in "$output/release.json" "$output/images.tar"; do
  [[ -f "$file" ]] || continue
  printf '%s  %s\n' "$(file_sha256 "$file")" "$(basename "$file")" >> "$output/SHA256SUMS"
done
printf 'Packaged immutable %s artifacts at %s.\n' "$mode" "$output"
