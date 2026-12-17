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


TRAIN_JOB_UID_LABEL = "trainer.kubeflow.org/trainjob-uid"


class CacheOwnershipError(RuntimeError):
    """An object the cache initializer needs already exists under another owner."""


def _owner_reference_uid(owner_references, kind):
    """Return the UID of the owner reference with the given kind, if present."""
    for ref in owner_references or []:
        if isinstance(ref, dict):
            ref_kind, ref_uid = ref.get("kind"), ref.get("uid")
        else:
            ref_kind, ref_uid = getattr(ref, "kind", None), getattr(ref, "uid", None)
        if ref_kind == kind:
            return ref_uid
    return None


def _require_adoptable_lws(lws, name, train_job_uid):
    """An existing LeaderWorkerSet is only reusable when its head pods carry this
    TrainJob's UID label, otherwise the Service would have nothing to route to."""
    labels = (
        ((lws or {}).get("spec") or {})
        .get("leaderWorkerTemplate", {})
        .get("leaderTemplate", {})
        .get("metadata", {})
        .get("labels")
    ) or {}
    if labels.get(TRAIN_JOB_UID_LABEL) != train_job_uid:
        raise CacheOwnershipError(
            f"LeaderWorkerSet {name} exists without the {TRAIN_JOB_UID_LABEL} "
            f"label for TrainJob {train_job_uid}, so its pods cannot serve this "
            f"cache; delete it and let the initializer recreate it"
        )


def _require_owned_by_train_job(owner_references, kind, name, train_job_uid):
    """Raise unless the existing object is owned by this TrainJob."""
    owner_uid = _owner_reference_uid(owner_references, "TrainJob")
    if owner_uid != train_job_uid:
        raise CacheOwnershipError(
            f"{kind} {name} already exists and is owned by TrainJob "
            f"{owner_uid or 'none'}, not by {train_job_uid}; refusing to reuse it"
        )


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

            train_job_uid = owner_ref_dict["uid"]

            logging.info(
                f"Owner reference created with apiVersion='{training_job['apiVersion']}', "
                f"kind='{training_job['kind']}')"
            )
        except ApiException as e:
            logging.error(f"Failed to get TrainJob {train_job_name}: {e}")
            return

        # UID of the ServiceAccount this attempt created. The rollback deletes
        # only that object, and only when this attempt actually created it.
        created_service_account_uid = None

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
                created_service_account = core_v1.create_namespaced_service_account(
                    namespace=namespace, body=service_account
                )
                created_service_account_uid = getattr(
                    getattr(created_service_account, "metadata", None), "uid", None
                )
                logging.info(f"Created ServiceAccount {service_account.metadata.name}")
            except ApiException as e:
                if e.status != 409:
                    raise
                try:
                    existing_service_account = core_v1.read_namespaced_service_account(
                        name=service_account.metadata.name, namespace=namespace
                    )
                except ApiException as read_error:
                    if read_error.status != 403:
                        raise
                    logging.warning(
                        f"Cannot read ServiceAccount {service_account.metadata.name} "
                        f"to check its owner ({read_error}); continuing without the "
                        f"check, as before"
                    )
                else:
                    _require_owned_by_train_job(
                        getattr(
                            existing_service_account.metadata,
                            "owner_references",
                            None,
                        ),
                        "ServiceAccount",
                        service_account.metadata.name,
                        train_job_uid,
                    )
                    logging.info(
                        f"ServiceAccount {service_account.metadata.name} already "
                        f"exists and is owned by this TrainJob, adopting it"
                    )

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
                                "labels": {
                                    "app": f"{train_job_name}-cache-head",
                                    TRAIN_JOB_UID_LABEL: train_job_uid,
                                }
                            },
                            "spec": {
                                "serviceAccountName": service_account.metadata.name,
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

            # Refuse to publish anything that points at a LeaderWorkerSet owned
            # by a different TrainJob. This runs before the Service exists, so a
            # foreign object is reported without leaving a Service behind.
            try:
                existing_lws = custom_api.get_namespaced_custom_object(
                    group="leaderworkerset.x-k8s.io",
                    version="v1",
                    namespace=namespace,
                    plural="leaderworkersets",
                    name=lws_body["metadata"]["name"],
                )
            except ApiException as e:
                if e.status == 404:
                    pass
                elif e.status == 403:
                    logging.warning(
                        f"Cannot read LeaderWorkerSet "
                        f"{lws_body['metadata']['name']} to check its owner ({e}); "
                        f"continuing without the check, as before"
                    )
                else:
                    raise
            else:
                _require_owned_by_train_job(
                    existing_lws.get("metadata", {}).get("ownerReferences"),
                    "LeaderWorkerSet",
                    lws_body["metadata"]["name"],
                    train_job_uid,
                )
                _require_adoptable_lws(
                    existing_lws, lws_body["metadata"]["name"], train_job_uid
                )

            # Create Service
            service = client.V1Service(
                metadata=client.V1ObjectMeta(
                    name=f"{train_job_name}-cache-service",
                    namespace=namespace,
                    owner_references=[owner_ref_dict],
                ),
                spec=client.V1ServiceSpec(
                    selector={
                        "app": f"{train_job_name}-cache-head",
                        TRAIN_JOB_UID_LABEL: train_job_uid,
                    },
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
                if e.status != 409:
                    raise
                try:
                    existing_service = core_v1.read_namespaced_service(
                        name=service.metadata.name, namespace=namespace
                    )
                except ApiException as read_error:
                    if read_error.status != 403:
                        raise
                    logging.warning(
                        f"Cannot read Service {service.metadata.name} to check its "
                        f"owner ({read_error}); continuing without the check, as "
                        f"before"
                    )
                else:
                    _require_owned_by_train_job(
                        getattr(existing_service.metadata, "owner_references", None),
                        "Service",
                        service.metadata.name,
                        train_job_uid,
                    )
                    logging.info(
                        f"Service {service.metadata.name} already exists and is "
                        f"owned by this TrainJob, adopting it"
                    )

            # Create the LeaderWorkerSet last, so it only exists once every
            # earlier create has succeeded and a Service failure cannot leave it
            # behind.
            try:
                custom_api.create_namespaced_custom_object(
                    group="leaderworkerset.x-k8s.io",
                    version="v1",
                    namespace=namespace,
                    plural="leaderworkersets",
                    body=lws_body,
                )
                logging.info(f"Created LeaderWorkerSet {lws_body['metadata']['name']}")
            except ApiException as e:
                if e.status != 409:
                    raise
                try:
                    existing_lws = custom_api.get_namespaced_custom_object(
                        group="leaderworkerset.x-k8s.io",
                        version="v1",
                        namespace=namespace,
                        plural="leaderworkersets",
                        name=lws_body["metadata"]["name"],
                    )
                except ApiException as read_error:
                    if read_error.status != 403:
                        raise
                    logging.warning(
                        f"Cannot read LeaderWorkerSet "
                        f"{lws_body['metadata']['name']} to check its owner "
                        f"({read_error}); failing on the conflict, as before"
                    )
                    raise e
                _require_owned_by_train_job(
                    existing_lws.get("metadata", {}).get("ownerReferences"),
                    "LeaderWorkerSet",
                    lws_body["metadata"]["name"],
                    train_job_uid,
                )
                _require_adoptable_lws(
                    existing_lws, lws_body["metadata"]["name"], train_job_uid
                )
                logging.info(
                    f"LeaderWorkerSet {lws_body['metadata']['name']} already exists "
                    f"and is owned by this TrainJob, adopting it"
                )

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

        except (ApiException, CacheOwnershipError) as e:
            logging.error(f"Cache cluster creation failed: {e}")
            # The Service and the LeaderWorkerSet carry the TrainJob owner
            # reference, so they go away with the TrainJob. The only object this
            # attempt can delete with the permissions it has is the
            # ServiceAccount it created, and only that one.
            if created_service_account_uid:
                try:
                    core_v1.delete_namespaced_service_account(
                        name=f"{train_job_name}-cache",
                        namespace=namespace,
                        body=client.V1DeleteOptions(
                            preconditions=client.V1Preconditions(
                                uid=created_service_account_uid
                            )
                        ),
                    )
                except Exception as cleanup_error:
                    logging.error(f"Error cleaning up ServiceAccount: {cleanup_error}")
            # A failed initialization must fail the Job instead of returning as
            # if the cache cluster had been created.
            raise

        logging.info("Cache cluster creation completed")
