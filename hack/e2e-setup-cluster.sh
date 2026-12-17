#!/usr/bin/env bash

# Copyright 2024 The Kubeflow Authors.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

# This shell is used to setup Kind cluster for Kubeflow Trainer e2e tests.

set -o errexit
set -o nounset
set -o pipefail
set -x

# Source container runtime utilities
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source "${SCRIPT_DIR}/scripts/container-runtime.sh"
source "${SCRIPT_DIR}/scripts/load-image-to-kind.sh"

# Setup container runtime
setup_container_runtime

# Configure variables.
export CLUSTER_TYPE=${CLUSTER_TYPE:-"cpu"}
INSTALL_METHOD=${INSTALL_METHOD:-kustomize}
UPGRADE_TEST=${UPGRADE_TEST:-false}
KIND=${KIND:-./bin/kind}
KIND_NODE_VERSION=kindest/node:v${K8S_VERSION}
NAMESPACE="kubeflow-system"
TIMEOUT="5m"

# Tag used for all locally-built CI images.
CI_IMAGE_TAG="test"
CLUSTER_NAME="kind"

if [ "${CLUSTER_TYPE}" = "gpu" ]; then
  GPU_OPERATOR_VERSION="v25.3.2"
  NVKIND_BIN="/root/go/bin/nvkind"
fi

print_cluster_info() {
  kubectl version
  kubectl cluster-info
  kubectl get nodes
  kubectl get pods -n ${NAMESPACE}
  # Debug output only: a Pod deleted mid-describe (e.g. after an upgrade) must not fail the run.
  kubectl describe pod -n ${NAMESPACE} || true
}

# ==========================================
# 1. Create Cluster & Configure Environment
# ==========================================
if [ "${CLUSTER_TYPE}" = "gpu" ]; then
  # Configure NVIDIA runtime.
  sudo nvidia-ctk config --set accept-nvidia-visible-devices-as-volume-mounts=true --in-place
  sudo nvidia-ctk runtime configure --runtime=docker --set-as-default
  sudo systemctl restart docker

  # Create a Kind cluster with GPU support.
  sudo "$NVKIND_BIN" cluster create --name "${CLUSTER_NAME}" --image "${KIND_NODE_VERSION}"
  sudo "$NVKIND_BIN" cluster print-gpus

  # Make kubeconfig available to non-root user
  mkdir -p "$HOME/.kube"
  sudo cp /root/.kube/config "$HOME/.kube/config"
  sudo chown "$(id -u):$(id -g)" "$HOME/.kube/config"
  export KUBECONFIG="$HOME/.kube/config"

  # Install gpu-operator to make sure we can run GPU workloads.
  echo "Installing NVIDIA GPU Operator"
  kubectl create ns gpu-operator
  kubectl label --overwrite ns gpu-operator pod-security.kubernetes.io/enforce=privileged

  export HELM_CONFIG_HOME="$HOME/.config/helm"
  export HELM_CACHE_HOME="$HOME/.cache/helm"
  export HELM_DATA_HOME="$HOME/.local/share/helm"
  mkdir -p "$HELM_CONFIG_HOME" "$HELM_CACHE_HOME" "$HELM_DATA_HOME"

  helm repo add nvidia https://helm.ngc.nvidia.com/nvidia && helm repo update

  # Configure GPU time slicing for GPU.
  kubectl create -n gpu-operator -f ./hack/gpu-time-slicing.yml

  helm install --wait --generate-name \
    -n gpu-operator --create-namespace \
    nvidia/gpu-operator \
    --version="${GPU_OPERATOR_VERSION}" \
    --set driver.enabled=false \
    --set devicePlugin.config.name=gpu-time-slicing-config

  # Patch cluster to use the time slicing configuration.
  kubectl patch clusterpolicies.nvidia.com/cluster-policy \
    -n gpu-operator --type merge \
    -p '{"spec": {"devicePlugin": {"config": {"name": "gpu-time-slicing-config", "default": "any"}}}}'

  # Validation steps
  kubectl get ns gpu-operator
  kubectl get ns gpu-operator --show-labels | grep pod-security.kubernetes.io/enforce=privileged
  helm list -n gpu-operator
  kubectl get pods -n gpu-operator -o name | while read pod; do
    kubectl wait --for=condition=Ready --timeout=180s "$pod" -n gpu-operator || echo "$pod failed to become Ready"
  done
  kubectl get pods -n gpu-operator
  kubectl get nodes -o=custom-columns=NAME:.metadata.name,GPU:'.status.allocatable.nvidia\.com/gpu'
elif [ "${UPGRADE_TEST}" = "true" ]; then
  # hack/e2e-upgrade.sh creates the cluster and installs the last release first.
  echo "Reuse existing Kind cluster ${CLUSTER_NAME}"
else
  echo "Create Kind cluster"
  ${KIND} create cluster --name "${CLUSTER_NAME}" --image "${KIND_NODE_VERSION}"
fi

# ==========================================
# 2. Build and Load Images
# ==========================================
CONTROLLER_MANAGER_CI_IMAGE_NAME="ghcr.io/kubeflow/trainer/trainer-controller-manager"
CONTROLLER_MANAGER_CI_IMAGE="${CONTROLLER_MANAGER_CI_IMAGE_NAME}:${CI_IMAGE_TAG}"

DATASET_INITIALIZER_CI_IMAGE_NAME="ghcr.io/kubeflow/trainer/dataset-initializer"
DATASET_INITIALIZER_CI_IMAGE="${DATASET_INITIALIZER_CI_IMAGE_NAME}:${CI_IMAGE_TAG}"

MODEL_INITIALIZER_CI_IMAGE_NAME="ghcr.io/kubeflow/trainer/model-initializer"
MODEL_INITIALIZER_CI_IMAGE="${MODEL_INITIALIZER_CI_IMAGE_NAME}:${CI_IMAGE_TAG}"

TRAINER_CI_IMAGE_NAME="ghcr.io/kubeflow/trainer/torchtune-trainer"
TRAINER_CI_IMAGE="${TRAINER_CI_IMAGE_NAME}:${CI_IMAGE_TAG}"

MLX_RUNTIME_CI_IMAGE_NAME="ghcr.io/kubeflow/trainer/mlx-runtime"
MLX_RUNTIME_CI_IMAGE="${MLX_RUNTIME_CI_IMAGE_NAME}:${CI_IMAGE_TAG}"

DEEPSPEED_RUNTIME_CI_IMAGE_NAME="ghcr.io/kubeflow/trainer/deepspeed-runtime"
DEEPSPEED_RUNTIME_CI_IMAGE="${DEEPSPEED_RUNTIME_CI_IMAGE_NAME}:${CI_IMAGE_TAG}"

XGBOOST_RUNTIME_CI_IMAGE_NAME="ghcr.io/kubeflow/trainer/xgboost-runtime"
XGBOOST_RUNTIME_CI_IMAGE="${XGBOOST_RUNTIME_CI_IMAGE_NAME}:${CI_IMAGE_TAG}"

JAX_RUNTIME_IMAGE="nvcr.io/nvidia/jax:25.10-py3"
OPTUNA_SUGGESTION_IMAGE="ghcr.io/kubeflow/katib/suggestion-optuna:v0.19.0"
TORCH_DISTRIBUTED_IMAGE="pytorch/pytorch:2.15.0-cuda13.4-cudnn9-runtime"

echo "Build Kubeflow Trainer images"
${CONTAINER_RUNTIME} build . -f cmd/trainer-controller-manager/Dockerfile -t ${CONTROLLER_MANAGER_CI_IMAGE}

echo "Build DeepSpeed runtime image"
${CONTAINER_RUNTIME} build . -f cmd/runtimes/deepspeed/Dockerfile -t ${DEEPSPEED_RUNTIME_CI_IMAGE}

echo "Load common Kubeflow Trainer and Runtime images into Kind"
load_image_to_kind "${CONTROLLER_MANAGER_CI_IMAGE}" "${CLUSTER_NAME}"
load_image_to_kind "${DEEPSPEED_RUNTIME_CI_IMAGE}" "${CLUSTER_NAME}"

if [ "${UPGRADE_TEST}" = "true" ]; then
  echo "Skip the other runtime images"
elif [ "${CLUSTER_TYPE}" = "gpu" ]; then
  ${CONTAINER_RUNTIME} build . -f cmd/initializers/dataset/Dockerfile -t ${DATASET_INITIALIZER_CI_IMAGE}
  ${CONTAINER_RUNTIME} build . -f cmd/initializers/model/Dockerfile -t ${MODEL_INITIALIZER_CI_IMAGE}
  ${CONTAINER_RUNTIME} build . -f cmd/trainers/torchtune/Dockerfile -t ${TRAINER_CI_IMAGE}
  echo "Build MLX runtime image"
  ${CONTAINER_RUNTIME} build . -f cmd/runtimes/mlx/Dockerfile -t ${MLX_RUNTIME_CI_IMAGE}

  echo "Pull JAX runtime image"
  ${CONTAINER_RUNTIME} pull ${JAX_RUNTIME_IMAGE}

  echo "Load GPU runtime images into Kind"
  load_image_to_kind "${JAX_RUNTIME_IMAGE}" "${CLUSTER_NAME}"
  load_image_to_kind "${DATASET_INITIALIZER_CI_IMAGE}" "${CLUSTER_NAME}"
  load_image_to_kind "${MODEL_INITIALIZER_CI_IMAGE}" "${CLUSTER_NAME}"
  load_image_to_kind "${TRAINER_CI_IMAGE}" "${CLUSTER_NAME}"
  load_image_to_kind "${MLX_RUNTIME_CI_IMAGE}" "${CLUSTER_NAME}"
else
  echo "Build XGBoost runtime image"
  ${CONTAINER_RUNTIME} build . -f cmd/runtimes/xgboost/Dockerfile -t ${XGBOOST_RUNTIME_CI_IMAGE}

  echo "Pull Optuna suggestion image"
  ${CONTAINER_RUNTIME} pull ${OPTUNA_SUGGESTION_IMAGE}

  echo "Pull Torch distributed runtime image"
  ${CONTAINER_RUNTIME} pull ${TORCH_DISTRIBUTED_IMAGE}

  echo "Pull JAX runtime image"
  ${CONTAINER_RUNTIME} pull ${JAX_RUNTIME_IMAGE}

  echo "Load CPU runtime images into Kind"
  load_image_to_kind "${JAX_RUNTIME_IMAGE}" "${CLUSTER_NAME}"
  load_image_to_kind "${XGBOOST_RUNTIME_CI_IMAGE}" "${CLUSTER_NAME}"
  load_image_to_kind "${OPTUNA_SUGGESTION_IMAGE}" "${CLUSTER_NAME}"
  load_image_to_kind "${TORCH_DISTRIBUTED_IMAGE}" "${CLUSTER_NAME}"
fi

# ==========================================
# 3. Deploy Control Plane & Runtimes
# ==========================================
if [ "${INSTALL_METHOD}" = "kustomize" ]; then
  echo "Deploy Kubeflow Trainer control plane"
  E2E_MANIFESTS_DIR="artifacts/e2e/manifests"
  mkdir -p "${E2E_MANIFESTS_DIR}"
  cat <<EOF >"${E2E_MANIFESTS_DIR}/kustomization.yaml"
  apiVersion: kustomize.config.k8s.io/v1beta1
  kind: Kustomization
  resources:
  - ../../../manifests/overlays/manager
  images:
  - name: "${CONTROLLER_MANAGER_CI_IMAGE_NAME}"
    newTag: "${CI_IMAGE_TAG}"
  patches:
  - patch: |-
      # enable feature flags
      - op: add
        path: /spec/template/spec/containers/0/args/-
        value: --feature-gates=OptimizationJob=true
    target:
      kind: Deployment
      name: kubeflow-trainer-controller-manager
EOF

  kubectl apply --server-side -k "${E2E_MANIFESTS_DIR}"

  echo "Wait for Kubeflow Trainer to be ready"
  # rollout status, not wait --for=condition=available: on an upgrade the old
  # Deployment is already available, and the old Pods must be gone before we go on.
  # No `kubectl wait pods --all`: it can catch a terminating old Pod and time out.
  (kubectl rollout status deploy/kubeflow-trainer-controller-manager -n ${NAMESPACE} --timeout ${TIMEOUT} &&
    kubectl rollout status deploy/jobset-controller-manager -n ${NAMESPACE} --timeout ${TIMEOUT}) ||
    (
      echo "Failed to wait until Kubeflow Trainer is ready" &&
        kubectl get pods -n ${NAMESPACE} &&
        kubectl describe pods -n ${NAMESPACE} &&
        exit 1
    )

  echo "Deploy Kubeflow Trainer runtimes"
  E2E_RUNTIMES_DIR="artifacts/e2e/runtimes"
  mkdir -p "${E2E_RUNTIMES_DIR}"

  cat <<EOF >"${E2E_RUNTIMES_DIR}/kustomization.yaml"
  apiVersion: kustomize.config.k8s.io/v1beta1
  kind: Kustomization
  resources:
  - ../../../manifests/base/runtimes
  images:
  - name: "${DATASET_INITIALIZER_CI_IMAGE_NAME}"
    newTag: "${CI_IMAGE_TAG}"
  - name: "${MODEL_INITIALIZER_CI_IMAGE_NAME}"
    newTag: "${CI_IMAGE_TAG}"
  - name: "${TRAINER_CI_IMAGE_NAME}"
    newTag: "${CI_IMAGE_TAG}"
  - name: "${MLX_RUNTIME_CI_IMAGE_NAME}"
    newTag: "${CI_IMAGE_TAG}"
  - name: "${DEEPSPEED_RUNTIME_CI_IMAGE_NAME}"
    newTag: "${CI_IMAGE_TAG}"
  - name: "${XGBOOST_RUNTIME_CI_IMAGE_NAME}"
    newTag: "${CI_IMAGE_TAG}"
EOF

  # Retry: right after an upgrade the webhook Service can still point at the old Pod.
  if [ "${UPGRADE_TEST}" = "true" ]; then
    for _ in 1 2 3 4 5; do
      kubectl apply --server-side --dry-run=server -k "${E2E_RUNTIMES_DIR}" && break
      sleep 10
    done
  fi
  kubectl apply --server-side -k "${E2E_RUNTIMES_DIR}" || (
    kubectl logs -n ${NAMESPACE} -l app.kubernetes.io/name=trainer &&
      print_cluster_info &&
      exit 1
  )

elif [ "${INSTALL_METHOD}" = "helm" ]; then
  echo "Skipping Kustomize control plane deployment (Helm will handle control plane)"
  echo "Installing Kubeflow Trainer via Helm"

  # Build Helm dependencies
  helm dependency build charts/kubeflow-trainer

  # Install Trainer via Helm, skipping CRD management
  helm install trainer charts/kubeflow-trainer \
    --namespace ${NAMESPACE} \
    --create-namespace \
    --set runtimes.defaultEnabled=true \
    --set runtimes.xgboostDistributed.image.tag=${CI_IMAGE_TAG} \
    --set runtimes.mlxDistributed.image.tag=${CI_IMAGE_TAG} \
    --set runtimes.deepspeedDistributed.image.tag=${CI_IMAGE_TAG} \
    --set image.tag=${CI_IMAGE_TAG} \
    --set manager.config.featureGates.OptimizationJob=true \
    --wait
fi

echo "Installing Flux runtime for E2E"
kubectl apply --server-side \
  -f examples/flux/flux-runtime.yaml

if [ "${CLUSTER_TYPE}" = "gpu" ]; then
  # hotfix: patch CRDs to run on GPU nodes (Check #3067)
  echo "Patch CRDs to run on GPU nodes"
  kubectl get clustertrainingruntimes -o json | jq '
    .items[].spec.template.spec.replicatedJobs[].template.spec.template.spec.runtimeClassName = "nvidia"
  ' | kubectl apply -f -

  # hotfix: mount /dev/shm as emptyDir for NCCL shared memory requirements.
  echo "Patch CRDs to mount /dev/shm as emptyDir"
  kubectl get clustertrainingruntimes -o json | jq '
    .items[].spec.template.spec.replicatedJobs[].template.spec.template.spec |= (
      .volumes = ((.volumes // []) + [{"name": "dshm", "emptyDir": {"medium": "Memory"}}]) |
      .containers = [.containers[] | .volumeMounts = ((.volumeMounts // []) + [{"name": "dshm", "mountPath": "/dev/shm"}])]
    )
  ' | kubectl apply -f -
fi

print_cluster_info
