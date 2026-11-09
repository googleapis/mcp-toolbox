#!/usr/bin/env bash
# Copyright 2026 Google LLC
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#      http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

PROJECT_ID="${PROJECT_ID:-toolbox-testing-438616}"
REGION="${REGION:-us-central1}"
AR_REPO="${AR_REPO:-testcontainers}"
IMAGE_TAG="${IMAGE_TAG:-v1}"
BUILD_MODE="${BUILD_MODE:-cloudbuild}"

usage() {
  cat <<EOF
Usage: $(basename "$0") [options]

Builds and pushes the prebuilt Samba AD DC and SQL Server 2025/SSSD
testcontainer images used by tests/mssql Kerberos E2E tests.

Options:
  --project <id>        GCP project ID (default: toolbox-testing-438616)
  --region <region>     Artifact Registry region (default: us-central1)
  --repo <name>         Artifact Registry Docker repo (default: testcontainers)
  --tag <tag>           Image tag (default: v1)
  --mode <mode>         Build mode: cloudbuild (default) or docker
  -h, --help            Show help
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --project) PROJECT_ID="$2"; shift 2 ;;
    --region) REGION="$2"; shift 2 ;;
    --repo) AR_REPO="$2"; shift 2 ;;
    --tag) IMAGE_TAG="$2"; shift 2 ;;
    --mode) BUILD_MODE="$2"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "Unknown argument: $1" >&2; usage >&2; exit 1 ;;
  esac
done

REGISTRY="${REGION}-docker.pkg.dev"
AD_DC_IMAGE="${REGISTRY}/${PROJECT_ID}/${AR_REPO}/krb5-ad-dc:${IMAGE_TAG}"
MSSQL_IMAGE="${REGISTRY}/${PROJECT_ID}/${AR_REPO}/krb5-mssql:${IMAGE_TAG}"

echo "Target images:"
echo "  AD DC: ${AD_DC_IMAGE}"
echo "  MSSQL: ${MSSQL_IMAGE}"

if ! gcloud artifacts repositories describe "${AR_REPO}" \
  --location="${REGION}" \
  --project="${PROJECT_ID}" \
  --format="none" \
  --quiet; then
  echo "Creating Artifact Registry repository ${AR_REPO} in ${REGION} (${PROJECT_ID})..."
  gcloud artifacts repositories create "${AR_REPO}" \
    --repository-format=docker \
    --location="${REGION}" \
    --description="Prebuilt testcontainer images for SQL Server Kerberos integration tests" \
    --project="${PROJECT_ID}" \
    --quiet
fi

case "${BUILD_MODE}" in
  cloudbuild)
    echo "Building and pushing ${AD_DC_IMAGE} via Cloud Build..."
    gcloud builds submit "${SCRIPT_DIR}/ad-dc" \
      --project="${PROJECT_ID}" \
      --tag="${AD_DC_IMAGE}"

    echo "Building and pushing ${MSSQL_IMAGE} via Cloud Build..."
    gcloud builds submit "${SCRIPT_DIR}/mssql-krb5" \
      --project="${PROJECT_ID}" \
      --tag="${MSSQL_IMAGE}"
    ;;
  docker)
    gcloud auth configure-docker "${REGISTRY}" --quiet
    echo "Building and pushing ${AD_DC_IMAGE} via Docker..."
    docker build --pull --no-cache -t "${AD_DC_IMAGE}" "${SCRIPT_DIR}/ad-dc"
    docker push "${AD_DC_IMAGE}"

    echo "Building and pushing ${MSSQL_IMAGE} via Docker..."
    docker build --pull --no-cache -t "${MSSQL_IMAGE}" "${SCRIPT_DIR}/mssql-krb5"
    docker push "${MSSQL_IMAGE}"
    ;;
  *)
    echo "Unsupported --mode: ${BUILD_MODE} (expected 'cloudbuild' or 'docker')" >&2
    exit 1
    ;;
esac

echo "Published:"
echo "  MSSQL_KRB5_AD_IMAGE=${AD_DC_IMAGE}"
echo "  MSSQL_KRB5_MSSQL_IMAGE=${MSSQL_IMAGE}"
