#!/usr/bin/env bash
set -euo pipefail

if [[ ! -f .local-config ]]; then
  echo ".local-config is required (ALIYUN_USERNAME, ALIYUN_PASSWORD, ALIYUN_NAMESPACE)." >&2
  exit 1
fi

# shellcheck disable=SC1091
source .local-config

: "${ALIYUN_USERNAME:?ALIYUN_USERNAME is required}"
: "${ALIYUN_PASSWORD:?ALIYUN_PASSWORD is required}"
: "${ALIYUN_NAMESPACE:?ALIYUN_NAMESPACE is required}"

ALIYUN_REGISTRY=${ALIYUN_REGISTRY:-registry.cn-hangzhou.aliyuncs.com}
IMAGE_NAME=${IMAGE_NAME:-drawpilot-frontend}
IMAGE_TAG=${IMAGE_TAG:-local}
REMOTE_IMAGE="${ALIYUN_REGISTRY}/${ALIYUN_NAMESPACE}/${IMAGE_NAME}:${IMAGE_TAG}"

printf '%s' "${ALIYUN_PASSWORD}" | docker login \
  --username "${ALIYUN_USERNAME}" \
  --password-stdin "${ALIYUN_REGISTRY}"
docker tag "${IMAGE_NAME}:${IMAGE_TAG}" "${REMOTE_IMAGE}"
docker push "${REMOTE_IMAGE}"
docker logout "${ALIYUN_REGISTRY}"

echo "Pushed ${REMOTE_IMAGE}"
