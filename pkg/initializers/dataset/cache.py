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

import logging
import time
from urllib.parse import urlparse

from kubernetes import client, config
from kubernetes.client.rest import ApiException
from kubernetes.utils import parse_quantity

import pkg.initializers.types.types as types
import pkg.initializers.utils.utils as utils

logging.basicConfig(
    format="%(asctime)s %(levelname)-8s [%(filename)s:%(lineno)d] %(message)s",
    datefmt="%Y-%m-%dT%H:%M:%SZ",
    level=logging.INFO,
)


def get_namespace() -> str:
    """Get the current namespace from the service account token."""
    try:
        with open("/var/run/secrets/kubernetes.io/serviceaccount/namespace") as f:
            return f.readline().strip()
    except FileNotFoundError:
        logging.warning(
            "Service account namespace file not found, using 'default' namespace"
        )
        return "default"


def parse_cache_storage_uri(storage_uri: str) -> tuple[str, str]:
    """Parse cache storage URI.

    Expected format: cache://<SCHEMA_NAME>/<TABLE_NAME>
    """
    storage_uri_parsed = urlparse(storage_uri)
    schema_name = storage_uri_parsed.netloc
    table_name = storage_uri_parsed.path.removeprefix("/")

    if not schema_name or not table_name or "/" in table_name:
        raise ValueError(
            f"Invalid cache storage URI {storage_uri!r}: "
            "expected format cache://<SCHEMA_NAME>/<TABLE_NAME>"
        )

    return schema_name, table_name


def _is_owned_by_train_job(obj: dict, train_job_uid: str) -> bool:
    """Return True if the Kubernetes object lists train_job_uid in ownerReferences."""
    owner_refs = obj.get("metadata", {}).get("ownerReferences") or []
    return any(ref.get("uid") == train_job_uid for ref in owner_refs)


def _quantities_match(expected, actual) -> bool:
    """Return True if two Kubernetes resource quantities represent equal values."""
    if isinstance(expected, bool) or isinstance(actual, bool):
        return False
    try:
        return parse_quantity(expected) == parse_quantity(actual)
    except (ValueError, TypeError):
        return expected == actual


def _specs_match(
    expected,
    actual,
    _in_resources: bool = False,
    _in_quantities: bool = False,
) -> bool:
    """Return True if actual contains every expected spec field with matching values.

    Extra keys injected by Kubernetes server-side defaulting (such as imagePullPolicy
    or rolloutStrategy) are ignored on dicts, while lists must match in length and
    element order. Resource values under ``resources.requests`` and
    ``resources.limits`` are compared by parsed Kubernetes quantity.
    """
    if isinstance(expected, dict):
        if not isinstance(actual, dict):
            return False
        for k, v in expected.items():
            if k not in actual:
                return False
            child_in_quantities = _in_quantities or (
                _in_resources and k in ("requests", "limits")
            )
            child_in_resources = k == "resources"
            if not _specs_match(
                v,
                actual[k],
                _in_resources=child_in_resources,
                _in_quantities=child_in_quantities,
            ):
                return False
        return True
    if isinstance(expected, list):
        if not isinstance(actual, list) or len(expected) != len(actual):
            return False
        return all(
            _specs_match(exp_item, act_item)
            for exp_item, act_item in zip(expected, actual)
        )
    if _in_quantities:
        return _quantities_match(expected, actual)
    if isinstance(expected, bool) or isinstance(actual, bool):
        return type(expected) is type(actual) and expected == actual
    return expected == actual


class CacheInitializer(utils.DatasetProvider):

    def load_config(self):
        config_dict = utils.get_config_from_env(types.CacheDatasetInitializer)
        # Filter out None values to allow dataclass defaults to be used
        config_dict = {k: v for k, v in config_dict.items() if v is not None}
        self.config = types.CacheDatasetInitializer(**config_dict)

        self.schema_name, self.table_name = parse_cache_storage_uri(
            self.config.storage_uri
        )

    def download_dataset(self):
        """Bootstrap cache cluster with dataset"""
        logging.info(
            f"Cache initializer called with storage URI: {self.config.storage_uri}"
        )

        train_job_name = self.config.train_job_name
        cache_image = self.config.cache_image
        cluster_size = int(self.config.cluster_size)
        iam_role = self.config.iam_role
        head_cpu = self.config.head_cpu
        head_mem = self.config.head_mem
        worker_cpu = self.config.worker_cpu
        worker_mem = self.config.worker_mem
        readiness_initial_delay = int(self.config.readiness_initial_delay_seconds)
        readiness_period = int(self.config.readiness_period_seconds)
        readiness_timeout = int(self.config.readiness_timeout_seconds)
        readiness_failure_threshold = int(self.config.readiness_failure_threshold)
        namespace = get_namespace()
        metadata_loc = self.config.metadata_loc
        table_name = self.table_name
        schema_name = self.schema_name

        # Load Kubernetes configuration
        config.load_incluster_config()

        api_client = client.ApiClient()
        core_v1 = client.CoreV1Api(api_client)
        custom_api = client.CustomObjectsApi(api_client)

        # Get TrainJob for owner reference
        try:
            training_job = custom_api.get_namespaced_custom_object(
                group="trainer.kubeflow.org",
                version="v1alpha1",
                plural="trainjobs",
                namespace=namespace,
                name=train_job_name,
            )
            logging.info(f"TrainJob: {training_job}")

            # Create owner reference dictionary
            logging.info(
                f"Creating owner reference from TrainJob: {training_job['metadata']['name']}"
            )

            owner_ref_dict = {
                "apiVersion": training_job["apiVersion"],
                "kind": training_job["kind"],
                "name": training_job["metadata"]["name"],
                "uid": training_job["metadata"]["uid"],
                "controller": True,
                "blockOwnerDeletion": True,
            }

            logging.info(
                f"Owner reference created with apiVersion='{training_job['apiVersion']}', "
                f"kind='{training_job['kind']}')"
            )
        except ApiException as e:
            logging.error(f"Failed to get TrainJob {train_job_name}: {e}")
            return

        try:
            # Create ServiceAccount
            service_account = client.V1ServiceAccount(
                metadata=client.V1ObjectMeta(
                    name=f"{train_job_name}-cache",
                    namespace=namespace,
                    annotations={
                        "eks.amazonaws.com/sts-regional-endpoints": "true",
                        "eks.amazonaws.com/role-arn": iam_role,
                    },
                    owner_references=[owner_ref_dict],
                )
            )

            try:
                core_v1.create_namespaced_service_account(
                    namespace=namespace, body=service_account
                )
                logging.info(f"Created ServiceAccount {service_account.metadata.name}")
            except ApiException as e:
                if e.status == 409:
                    logging.info(
                        f"ServiceAccount {service_account.metadata.name} "
                        f"already exists, skipping creation"
                    )
                else:
                    raise e

            # Prepare environment variables
            env_vars = []
            if metadata_loc:
                env_vars.append({"name": "METADATA_LOC", "value": metadata_loc})
            if table_name:
                env_vars.append({"name": "TABLE_NAME", "value": table_name})
            if schema_name:
                env_vars.append({"name": "SCHEMA_NAME", "value": schema_name})

            # Create LeaderWorkerSet
            lws_body = {
                "apiVersion": "leaderworkerset.x-k8s.io/v1",
                "kind": "LeaderWorkerSet",
                "metadata": {
                    "name": f"{train_job_name}-cache",
                    "namespace": namespace,
                    "ownerReferences": [owner_ref_dict],
                },
                "spec": {
                    "replicas": 1,
                    "leaderWorkerTemplate": {
                        "size": cluster_size,
                        "leaderTemplate": {
                            "metadata": {
                                "labels": {"app": f"{train_job_name}-cache-head"}
                            },
                            "spec": {
                                "serviceAccountName": f"{train_job_name}-cache",
                                "containers": [
                                    {
                                        "name": "head",
                                        "image": cache_image,
                                        "command": ["head"],
                                        "args": ["0.0.0.0", "50051"],
                                        "resources": {
                                            "limits": {
                                                "cpu": head_cpu,
                                                "memory": head_mem,
                                            },
                                            "requests": {
                                                "cpu": head_cpu,
                                                "memory": head_mem,
                                            },
                                        },
                                        "env": env_vars,
                                        "ports": [
                                            {"containerPort": 50051, "name": "grpc"},
                                            {"containerPort": 8080, "name": "health"},
                                        ],
                                        "readinessProbe": {
                                            "httpGet": {
                                                "path": "/ready",
                                                "port": 8080,
                                            },
                                            "initialDelaySeconds": readiness_initial_delay,
                                            "periodSeconds": readiness_period,
                                            "timeoutSeconds": readiness_timeout,
                                            "failureThreshold": readiness_failure_threshold,
                                        },
                                    }
                                ],
                            },
                        },
                        "workerTemplate": {
                            "spec": {
                                "serviceAccountName": f"{train_job_name}-cache",
                                "containers": [
                                    {
                                        "name": "worker",
                                        "image": cache_image,
                                        "command": ["worker"],
                                        "args": ["0.0.0.0", "50051"],
                                        "resources": {
                                            "limits": {
                                                "cpu": worker_cpu,
                                                "memory": worker_mem,
                                            },
                                            "requests": {
                                                "cpu": worker_cpu,
                                                "memory": worker_mem,
                                            },
                                        },
                                        "env": env_vars,
                                        "ports": [
                                            {"containerPort": 50051, "name": "grpc"},
                                            {"containerPort": 8080, "name": "health"},
                                        ],
                                        "readinessProbe": {
                                            "httpGet": {
                                                "path": "/ready",
                                                "port": 8080,
                                            },
                                            "initialDelaySeconds": readiness_initial_delay,
                                            "periodSeconds": readiness_period,
                                            "timeoutSeconds": readiness_timeout,
                                            "failureThreshold": readiness_failure_threshold,
                                        },
                                    }
                                ],
                            }
                        },
                    },
                },
            }

            # Create LeaderWorkerSet
            lws_name = lws_body["metadata"]["name"]
            try:
                custom_api.create_namespaced_custom_object(
                    group="leaderworkerset.x-k8s.io",
                    version="v1",
                    namespace=namespace,
                    plural="leaderworkersets",
                    body=lws_body,
                )
                logging.info(f"Created LeaderWorkerSet {lws_name}")
            except ApiException as e:
                if e.status != 409:
                    raise e

                existing_lws = custom_api.get_namespaced_custom_object(
                    group="leaderworkerset.x-k8s.io",
                    version="v1",
                    namespace=namespace,
                    plural="leaderworkersets",
                    name=lws_name,
                )
                if not _is_owned_by_train_job(existing_lws, owner_ref_dict["uid"]):
                    logging.error(
                        f"LeaderWorkerSet {lws_name} already exists but is not owned "
                        f"by TrainJob {train_job_name} (uid={owner_ref_dict['uid']})"
                    )
                    raise e
                if not _specs_match(lws_body["spec"], existing_lws.get("spec")):
                    logging.error(
                        f"LeaderWorkerSet {lws_name} already exists with a "
                        "different spec"
                    )
                    raise e

                logging.info(
                    f"LeaderWorkerSet {lws_name} already exists with matching owner "
                    "and spec, skipping creation"
                )

            # Create Service
            service = client.V1Service(
                metadata=client.V1ObjectMeta(
                    name=f"{train_job_name}-cache-service",
                    namespace=namespace,
                    owner_references=[owner_ref_dict],
                ),
                spec=client.V1ServiceSpec(
                    selector={"app": f"{train_job_name}-cache-head"},
                    ports=[
                        client.V1ServicePort(
                            protocol="TCP", port=50051, target_port=50051
                        )
                    ],
                ),
            )

            try:
                core_v1.create_namespaced_service(namespace=namespace, body=service)
                logging.info(f"Created Service {service.metadata.name}")
            except ApiException as e:
                if e.status == 409:
                    logging.info(
                        f"Service {service.metadata.name} already exists, "
                        f"skipping creation"
                    )
                else:
                    raise e

            # Wait for LeaderWorkerSet to become ready
            # TODO:// refactor to use watch API
            while True:
                try:
                    lws = custom_api.get_namespaced_custom_object(
                        group="leaderworkerset.x-k8s.io",
                        version="v1",
                        plural="leaderworkersets",
                        name=lws_body["metadata"]["name"],
                        namespace=namespace,
                    )

                    conditions = lws.get("status", {}).get("conditions", [])
                    if any(
                        c["type"] == "Available" and c["status"] == "True"
                        for c in conditions
                    ):
                        logging.info(
                            f"LeaderWorkerSet {lws_body['metadata']['name']} is ready"
                        )
                        break

                    time.sleep(5)
                except ApiException as e:
                    raise e

        except ApiException as e:
            logging.error(f"Cache cluster creation failed: {e}")
            # Cleanup on failure
            try:
                core_v1.delete_namespaced_service_account(
                    name=f"{train_job_name}-cache", namespace=namespace
                )
            except Exception as cleanup_error:
                logging.error(f"Error cleaning up ServiceAccount: {cleanup_error}")
            return

        logging.info("Cache cluster creation completed")
