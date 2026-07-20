#!/usr/bin/env bash
set -euo pipefail

API_URL=${1:-http://localhost:8091/api/v1}
IMAGE_NAME=${IMAGE_NAME:-drawpilot-frontend}
IMAGE_TAG=${IMAGE_TAG:-local}

echo "Building ${IMAGE_NAME}:${IMAGE_TAG} with API URL ${API_URL}"
docker build \
  --build-arg NEXT_PUBLIC_API_BASE_URL="${API_URL}" \
  --tag "${IMAGE_NAME}:${IMAGE_TAG}" \
  .

echo "Built ${IMAGE_NAME}:${IMAGE_TAG}"
