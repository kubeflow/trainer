#!/usr/bin/env bash

# Copyright The Kubeflow Authors.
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

# This shell runs the upgrade e2e test: it installs the last Kubeflow Trainer
# release, creates suspended TrainJobs, upgrades the control plane to this
# build with hack/e2e-setup-cluster.sh, then resumes them.

set -o errexit
set -o nounset
set -o pipefail
set -x

KIND=${KIND:-./bin/kind}
GINKGO=${GINKGO:-./bin/ginkgo}
REPO="https://github.com/kubeflow/trainer.git"
NAMESPACE="kubeflow-system"
CLUSTER_NAME="kind"

# Default to the latest v2 release, skipping release candidates.
UPGRADE_FROM_VERSION=${UPGRADE_FROM_VERSION:-$(git ls-remote --tags --refs "${REPO}" 'v2.*' |
  awk -F/ '{print $NF}' | grep -v -- '-rc' | sort -V | tail -1)}

echo "Create Kind cluster"
${KIND} create cluster --name "${CLUSTER_NAME}" --image "kindest/node:v${K8S_VERSION}"

echo "Install Kubeflow Trainer ${UPGRADE_FROM_VERSION}"
kubectl apply --server-side -k "${REPO}/manifests/overlays/manager?ref=${UPGRADE_FROM_VERSION}"
kubectl rollout status deploy/kubeflow-trainer-controller-manager -n ${NAMESPACE} --timeout 5m
kubectl rollout status deploy/jobset-controller-manager -n ${NAMESPACE} --timeout 5m
# The webhook can take a few seconds to serve after the Pod is ready.
for _ in $(seq 1 10); do
  kubectl apply --server-side -k "${REPO}/manifests/overlays/runtimes?ref=${UPGRADE_FROM_VERSION}" && break
  sleep 10
done
kubectl get clustertrainingruntime torch-distributed deepspeed-distributed

echo "Create suspended TrainJobs on ${UPGRADE_FROM_VERSION}"
${GINKGO} -v --label-filter=pre-upgrade ./test/e2e-upgrade

echo "Upgrade Kubeflow Trainer to this build"
KIND=${KIND} CLUSTER_TYPE=cpu INSTALL_METHOD=kustomize UPGRADE_TEST=true ./hack/e2e-setup-cluster.sh

echo "Resume the TrainJobs on this build"
status=0
${GINKGO} -v --label-filter=post-upgrade ./test/e2e-upgrade || status=$?
if [ "${status}" -ne 0 ]; then
  kubectl logs -n "${NAMESPACE}" deploy/kubeflow-trainer-controller-manager --tail 200 || true
  kubectl get trainjob,jobset -n upgrade-e2e -o yaml || true
fi
kubectl delete namespace upgrade-e2e --ignore-not-found --wait=false || exit 1
exit "${status}"
