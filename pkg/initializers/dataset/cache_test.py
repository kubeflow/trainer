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

from dataclasses import dataclass
from typing import Any
from unittest.mock import MagicMock, patch

import pytest
from kubernetes.client.rest import ApiException

import pkg.initializers.utils.utils as utils
from pkg.initializers.dataset.cache import (
    CacheInitializer,
    is_owned_by_train_job,
    parse_cache_storage_uri,
)

SUCCESS = "success"
FAILED = "failed"


@dataclass
class TestCase:
    __test__ = False
    name: str
    expected_status: str
    config: dict[str, Any]
    expected_output: Any = None
    expected_error: Any = None


@pytest.mark.parametrize(
    ("storage_uri", "expected"),
    [
        ("cache://my_schema/my_table", ("my_schema", "my_table")),
        ("cache://test_schema/test_table", ("test_schema", "test_table")),
        ("cache://", None),
        ("cache://schema-only", None),
        ("cache:///table", None),
        ("cache://schema/", None),
        ("cache://schema/table/extra", None),
    ],
)
def test_parse_cache_storage_uri(storage_uri, expected):
    if expected is None:
        with pytest.raises(
            ValueError,
            match="expected format cache://<SCHEMA_NAME>/<TABLE_NAME>",
        ):
            parse_cache_storage_uri(storage_uri)
    else:
        assert parse_cache_storage_uri(storage_uri) == expected


# Test cases for config loading
@pytest.mark.parametrize(
    "test_name, test_config, expected",
    [
        (
            "Full config with all values",
            {
                "storage_uri": "cache://test_schema/test_table",
                "train_job_name": "custom-job",
                "cache_image": "custom-image:latest",
                "cluster_size": "5",
                "metadata_loc": "s3://bucket/metadata",
                "iam_role": "arn:aws:iam::123456789012:role/custom-role",
                "head_cpu": "4",
                "head_mem": "8Gi",
                "worker_cpu": "8",
                "worker_mem": "16Gi",
            },
            {
                "storage_uri": "cache://test_schema/test_table",
                "train_job_name": "custom-job",
                "cache_image": "custom-image:latest",
                "cluster_size": "5",
                "metadata_loc": "s3://bucket/metadata",
                "iam_role": "arn:aws:iam::123456789012:role/custom-role",
                "head_cpu": "4",
                "head_mem": "8Gi",
                "worker_cpu": "8",
                "worker_mem": "16Gi",
                "readiness_initial_delay_seconds": "5",
                "readiness_period_seconds": "10",
                "readiness_timeout_seconds": "5",
                "readiness_failure_threshold": "3",
            },
        ),
        (
            "Minimal config with only storage_uri",
            {
                "storage_uri": "cache://minimal_schema/minimal_table",
                "train_job_name": "minimal-job",
                "cache_image": "minimal-image:latest",
                "iam_role": "arn:aws:iam::123456789012:role/minimal-role",
                "metadata_loc": "s3://minimal-bucket/metadata",
            },
            {
                "storage_uri": "cache://minimal_schema/minimal_table",
                "train_job_name": "minimal-job",
                "cache_image": "minimal-image:latest",
                "cluster_size": "3",
                "metadata_loc": "s3://minimal-bucket/metadata",
                "iam_role": "arn:aws:iam::123456789012:role/minimal-role",
                "head_cpu": "1",
                "head_mem": "1Gi",
                "worker_cpu": "2",
                "worker_mem": "2Gi",
                "readiness_initial_delay_seconds": "5",
                "readiness_period_seconds": "10",
                "readiness_timeout_seconds": "5",
                "readiness_failure_threshold": "3",
            },
        ),
        (
            "Partial config with some values",
            {
                "storage_uri": "cache://partial_schema/partial_table",
                "train_job_name": "partial-job",
                "cache_image": "partial-image:latest",
                "iam_role": "arn:aws:iam::123456789012:role/partial-role",
                "head_cpu": "2",
                "worker_cpu": "4",
                "metadata_loc": "s3://partial-bucket/metadata",
            },
            {
                "storage_uri": "cache://partial_schema/partial_table",
                "train_job_name": "partial-job",
                "cache_image": "partial-image:latest",
                "cluster_size": "3",
                "metadata_loc": "s3://partial-bucket/metadata",
                "iam_role": "arn:aws:iam::123456789012:role/partial-role",
                "head_cpu": "2",
                "head_mem": "1Gi",
                "worker_cpu": "4",
                "worker_mem": "2Gi",
                "readiness_initial_delay_seconds": "5",
                "readiness_period_seconds": "10",
                "readiness_timeout_seconds": "5",
                "readiness_failure_threshold": "3",
            },
        ),
    ],
)
def test_load_config(test_name, test_config, expected):
    """Test config loading with different configurations"""
    print(f"Running test: {test_name}")

    cache_initializer_instance = CacheInitializer()

    with patch.object(utils, "get_config_from_env", return_value=test_config):
        cache_initializer_instance.load_config()
        assert cache_initializer_instance.config.__dict__ == expected

    print("Test execution completed")


@pytest.mark.parametrize(
    "test_case",
    [
        TestCase(
            name="Full configuration with all substitutions",
            expected_status=SUCCESS,
            config={
                "env": {
                    "storage_uri": "cache://test_schema/test_table",
                    "train_job_name": "full-job",
                    "cache_image": "custom-cache:v1.0",
                    "cluster_size": "5",
                    "metadata_loc": "s3://test-bucket/metadata",
                    "iam_role": "arn:aws:iam::123456789012:role/test-role",
                    "head_cpu": "4",
                    "head_mem": "8Gi",
                    "worker_cpu": "8",
                    "worker_mem": "16Gi",
                },
            },
            expected_output={
                "train_job_name": "full-job",
                "get_count": 2,
                "patch_called": False,
            },
        ),
        TestCase(
            name="Default values with minimal configuration",
            expected_status=SUCCESS,
            config={
                "env": {
                    "storage_uri": "cache://minimal_test_schema/minimal_test_table",
                    "train_job_name": "minimal-job",
                    "cache_image": "test-image:latest",
                    "iam_role": "arn:aws:iam::123456789012:role/test-role",
                    "metadata_loc": "s3://minimal-test-bucket/metadata",
                },
            },
            expected_output={
                "train_job_name": "minimal-job",
                "get_count": 2,
                "patch_called": False,
            },
        ),
        TestCase(
            name="Mixed configuration with some defaults",
            expected_status=SUCCESS,
            config={
                "env": {
                    "storage_uri": "cache://mixed_schema/mixed_table",
                    "train_job_name": "mixed-job",
                    "cache_image": "mixed-image:v2.0",
                    "iam_role": "arn:aws:iam::987654321098:role/mixed-role",
                    "head_cpu": "6",
                    "worker_mem": "32Gi",
                    "metadata_loc": "s3://mixed-bucket/data",
                },
            },
            expected_output={
                "train_job_name": "mixed-job",
                "get_count": 2,
                "patch_called": False,
            },
        ),
        TestCase(
            name="Minimal config uses defaults for optional fields",
            expected_status=SUCCESS,
            config={
                "env": {
                    "storage_uri": "cache://required_schema/required_table",
                    "train_job_name": "required-job",
                    "cache_image": "test-image:required",
                    "iam_role": "arn:aws:iam::123456789012:role/required",
                    "metadata_loc": "s3://required-bucket/metadata",
                },
            },
            expected_output={
                "train_job_name": "required-job",
                "get_count": 2,
                "patch_called": False,
            },
        ),
        TestCase(
            name="409 LeaderWorkerSet with matching owner and dry-run SSA spec succeeds",
            expected_status=SUCCESS,
            config={
                "env": {
                    "storage_uri": "cache://test_schema/test_table",
                    "train_job_name": "idempotent-job",
                    "cache_image": "test-image:latest",
                    "iam_role": "arn:aws:iam::123456789012:role/test-role",
                    "metadata_loc": "s3://test-bucket/metadata",
                    "head_cpu": "0.5",
                    "head_mem": "1024Mi",
                },
                "lws_create_error": ApiException(status=409, reason="AlreadyExists"),
                "get_responses": [
                    {
                        "apiVersion": "trainer.kubeflow.org/v1alpha1",
                        "kind": "TrainJob",
                        "metadata": {"name": "idempotent-job", "uid": "test-uid"},
                    },
                    {
                        "metadata": {
                            "name": "idempotent-job-cache",
                            "ownerReferences": [{"uid": "test-uid"}],
                        },
                        "spec": {
                            "replicas": 1,
                            "rolloutStrategy": {"type": "RollingUpdate"},
                            "leaderWorkerTemplate": {
                                "size": 3,
                                "leaderTemplate": {
                                    "spec": {
                                        "containers": [
                                            {
                                                "name": "head",
                                                "resources": {
                                                    "requests": {
                                                        "cpu": "500m",
                                                        "memory": "1Gi",
                                                    }
                                                },
                                            }
                                        ]
                                    }
                                },
                            },
                        },
                    },
                    {
                        "status": {
                            "conditions": [{"type": "Available", "status": "True"}]
                        }
                    },
                ],
                "patch_response": {
                    "metadata": {
                        "name": "idempotent-job-cache",
                        "ownerReferences": [{"uid": "test-uid"}],
                    },
                    "spec": {
                        "replicas": 1,
                        "rolloutStrategy": {"type": "RollingUpdate"},
                        "leaderWorkerTemplate": {
                            "size": 3,
                            "leaderTemplate": {
                                "spec": {
                                    "containers": [
                                        {
                                            "name": "head",
                                            "resources": {
                                                "requests": {
                                                    "cpu": "500m",
                                                    "memory": "1Gi",
                                                }
                                            },
                                        }
                                    ]
                                }
                            },
                        },
                    },
                },
            },
            expected_output={
                "train_job_name": "idempotent-job",
                "get_count": 3,
                "patch_called": True,
            },
        ),
        TestCase(
            name="409 LeaderWorkerSet with different owner UID fails and cleans up",
            expected_status=FAILED,
            config={
                "env": {
                    "storage_uri": "cache://test_schema/test_table",
                    "train_job_name": "recreated-job",
                    "cache_image": "test-image:latest",
                    "iam_role": "arn:aws:iam::123456789012:role/test-role",
                    "metadata_loc": "s3://test-bucket/metadata",
                },
                "lws_create_error": ApiException(status=409, reason="AlreadyExists"),
                "get_responses": [
                    {
                        "apiVersion": "trainer.kubeflow.org/v1alpha1",
                        "kind": "TrainJob",
                        "metadata": {"name": "recreated-job", "uid": "new-uid"},
                    },
                    {
                        "metadata": {
                            "name": "recreated-job-cache",
                            "ownerReferences": [{"uid": "old-uid"}],
                        },
                        "spec": {"replicas": 1},
                    },
                ],
            },
            expected_output={
                "train_job_name": "recreated-job",
                "get_count": 2,
                "patch_called": False,
            },
        ),
        TestCase(
            name="409 LeaderWorkerSet with mismatched dry-run SSA spec fails and cleans up",
            expected_status=FAILED,
            config={
                "env": {
                    "storage_uri": "cache://test_schema/test_table",
                    "train_job_name": "changed-spec-job",
                    "cache_image": "test-image:latest",
                    "iam_role": "arn:aws:iam::123456789012:role/test-role",
                    "metadata_loc": "s3://test-bucket/metadata",
                },
                "lws_create_error": ApiException(status=409, reason="AlreadyExists"),
                "get_responses": [
                    {
                        "apiVersion": "trainer.kubeflow.org/v1alpha1",
                        "kind": "TrainJob",
                        "metadata": {"name": "changed-spec-job", "uid": "same-uid"},
                    },
                    {
                        "metadata": {
                            "name": "changed-spec-job-cache",
                            "ownerReferences": [{"uid": "same-uid"}],
                        },
                        "spec": {"replicas": 1, "leaderWorkerTemplate": {"size": 2}},
                    },
                ],
                "patch_response": {
                    "metadata": {
                        "name": "changed-spec-job-cache",
                        "ownerReferences": [{"uid": "same-uid"}],
                    },
                    "spec": {"replicas": 1, "leaderWorkerTemplate": {"size": 3}},
                },
            },
            expected_output={
                "train_job_name": "changed-spec-job",
                "get_count": 2,
                "patch_called": True,
            },
        ),
        TestCase(
            name="409 LeaderWorkerSet when dry-run SSA fails cleans up",
            expected_status=FAILED,
            config={
                "env": {
                    "storage_uri": "cache://test_schema/test_table",
                    "train_job_name": "ssa-error-job",
                    "cache_image": "test-image:latest",
                    "iam_role": "arn:aws:iam::123456789012:role/test-role",
                    "metadata_loc": "s3://test-bucket/metadata",
                },
                "lws_create_error": ApiException(status=409, reason="AlreadyExists"),
                "get_responses": [
                    {
                        "apiVersion": "trainer.kubeflow.org/v1alpha1",
                        "kind": "TrainJob",
                        "metadata": {"name": "ssa-error-job", "uid": "same-uid"},
                    },
                    {
                        "metadata": {
                            "name": "ssa-error-job-cache",
                            "ownerReferences": [{"uid": "same-uid"}],
                        },
                        "spec": {"replicas": 1},
                    },
                ],
                "patch_error": ApiException(status=422, reason="Invalid"),
            },
            expected_output={
                "train_job_name": "ssa-error-job",
                "get_count": 2,
                "patch_called": True,
            },
        ),
        TestCase(
            name="non-409 LeaderWorkerSet creation error fails and cleans up",
            expected_status=FAILED,
            config={
                "env": {
                    "storage_uri": "cache://test_schema/test_table",
                    "train_job_name": "failing-job",
                    "cache_image": "test-image:latest",
                    "iam_role": "arn:aws:iam::123456789012:role/test-role",
                    "metadata_loc": "s3://test-bucket/metadata",
                },
                "lws_create_error": ApiException(status=500, reason="InternalError"),
                "get_responses": [
                    {
                        "apiVersion": "trainer.kubeflow.org/v1alpha1",
                        "kind": "TrainJob",
                        "metadata": {"name": "failing-job", "uid": "test-uid"},
                    },
                ],
            },
            expected_output={
                "train_job_name": "failing-job",
                "get_count": 1,
                "patch_called": False,
            },
        ),
    ],
    ids=lambda tc: tc.name,
)
def test_download_dataset(test_case):
    """Test cache cluster creation and LeaderWorkerSet conflict handling."""
    cache_initializer_instance = CacheInitializer()

    with patch.object(
        utils, "get_config_from_env", return_value=test_case.config["env"]
    ):
        cache_initializer_instance.load_config()

    train_job_name = test_case.expected_output["train_job_name"]

    with patch(
        "pkg.initializers.dataset.cache.get_namespace", return_value="test-namespace"
    ), patch("pkg.initializers.dataset.cache.config") as mock_config, patch(
        "pkg.initializers.dataset.cache.client"
    ) as mock_client:
        mock_api_client = MagicMock()
        mock_core_v1 = MagicMock()
        mock_custom_api = MagicMock()

        mock_client.ApiClient.return_value = mock_api_client
        mock_client.CoreV1Api.return_value = mock_core_v1
        mock_client.CustomObjectsApi.return_value = mock_custom_api

        if "lws_create_error" in test_case.config:
            mock_custom_api.create_namespaced_custom_object.side_effect = (
                test_case.config["lws_create_error"]
            )

        if "patch_error" in test_case.config:
            mock_custom_api.patch_namespaced_custom_object.side_effect = (
                test_case.config["patch_error"]
            )
        elif "patch_response" in test_case.config:
            mock_custom_api.patch_namespaced_custom_object.return_value = (
                test_case.config["patch_response"]
            )

        get_responses = test_case.config.get(
            "get_responses",
            [
                {
                    "apiVersion": "trainer.kubeflow.org/v1alpha1",
                    "kind": "TrainJob",
                    "metadata": {"name": train_job_name, "uid": "test-uid"},
                },
                {"status": {"conditions": [{"type": "Available", "status": "True"}]}},
            ],
        )
        mock_custom_api.get_namespaced_custom_object.side_effect = get_responses

        cache_initializer_instance.download_dataset()

        mock_config.load_incluster_config.assert_called_once()
        mock_client.ApiClient.assert_called_once()
        mock_client.CoreV1Api.assert_called_once_with(mock_api_client)
        mock_client.CustomObjectsApi.assert_called_once_with(mock_api_client)
        mock_core_v1.create_namespaced_service_account.assert_called_once()
        mock_custom_api.create_namespaced_custom_object.assert_called_once()
        assert (
            mock_custom_api.get_namespaced_custom_object.call_count
            == test_case.expected_output["get_count"]
        )

        if test_case.expected_output["patch_called"]:
            mock_custom_api.patch_namespaced_custom_object.assert_called_once()
            patch_kwargs = (
                mock_custom_api.patch_namespaced_custom_object.call_args.kwargs
            )
            assert patch_kwargs["group"] == "leaderworkerset.x-k8s.io"
            assert patch_kwargs["version"] == "v1"
            assert patch_kwargs["namespace"] == "test-namespace"
            assert patch_kwargs["plural"] == "leaderworkersets"
            assert patch_kwargs["name"] == f"{train_job_name}-cache"
            assert patch_kwargs["dry_run"] == "All"
            assert patch_kwargs["field_manager"] == "cache-initializer"
            assert patch_kwargs["force"] is True
            assert patch_kwargs["_content_type"] == "application/apply-patch+yaml"
            assert (
                patch_kwargs["body"]["spec"]["leaderWorkerTemplate"]["leaderTemplate"][
                    "spec"
                ]["serviceAccountName"]
                == f"{train_job_name}-cache"
            )
        else:
            mock_custom_api.patch_namespaced_custom_object.assert_not_called()

        if test_case.expected_status == SUCCESS:
            mock_core_v1.create_namespaced_service.assert_called_once()
            mock_core_v1.delete_namespaced_service_account.assert_not_called()
        else:
            mock_core_v1.create_namespaced_service.assert_not_called()
            mock_core_v1.delete_namespaced_service_account.assert_called_once_with(
                name=f"{train_job_name}-cache", namespace="test-namespace"
            )


def test_download_dataset_service_already_exists():
    """Service creation should be idempotent — a 409 AlreadyExists response
    must be treated as a no-op, not as a creation failure that triggers
    ServiceAccount cleanup."""

    cache_initializer_instance = CacheInitializer()

    config = {
        "storage_uri": "cache://test_schema/test_table",
        "train_job_name": "idempotent-job",
        "cache_image": "test-image:latest",
        "iam_role": "arn:aws:iam::123456789012:role/test-role",
        "metadata_loc": "s3://test-bucket/metadata",
    }

    with patch.object(utils, "get_config_from_env", return_value=config):
        cache_initializer_instance.load_config()

    with patch(
        "pkg.initializers.dataset.cache.get_namespace", return_value="test-namespace"
    ), patch("pkg.initializers.dataset.cache.config"), patch(
        "pkg.initializers.dataset.cache.client"
    ) as mock_client:

        mock_api_client = MagicMock()
        mock_core_v1 = MagicMock()
        mock_custom_api = MagicMock()

        mock_client.ApiClient.return_value = mock_api_client
        mock_client.CoreV1Api.return_value = mock_core_v1
        mock_client.CustomObjectsApi.return_value = mock_custom_api

        # Simulate Service already existing in the cluster (e.g., from a previous
        # reconcile that crashed after creating the Service).
        mock_core_v1.create_namespaced_service.side_effect = ApiException(
            status=409, reason="AlreadyExists"
        )

        mock_training_job = {
            "apiVersion": "trainer.kubeflow.org/v1alpha1",
            "kind": "TrainJob",
            "metadata": {"name": "idempotent-job", "uid": "test-uid"},
        }
        mock_lws_ready = {
            "status": {"conditions": [{"type": "Available", "status": "True"}]}
        }
        mock_custom_api.get_namespaced_custom_object.side_effect = [
            mock_training_job,
            mock_lws_ready,
        ]

        # Must not raise.
        cache_initializer_instance.download_dataset()

        # Must not trigger cleanup of the ServiceAccount.
        mock_core_v1.delete_namespaced_service_account.assert_not_called()


def test_download_dataset_service_account_already_exists():
    """ServiceAccount creation should be idempotent when it already exists."""
    cache_initializer_instance = CacheInitializer()
    config = {
        "storage_uri": "cache://test_schema/test_table",
        "train_job_name": "idempotent-job",
        "cache_image": "test-image:latest",
        "iam_role": "arn:aws:iam::123456789012:role/test-role",
        "metadata_loc": "s3://test-bucket/metadata",
    }

    with patch.object(utils, "get_config_from_env", return_value=config):
        cache_initializer_instance.load_config()

    with patch(
        "pkg.initializers.dataset.cache.get_namespace", return_value="test-namespace"
    ), patch("pkg.initializers.dataset.cache.config"), patch(
        "pkg.initializers.dataset.cache.client"
    ) as mock_client:
        mock_api_client = MagicMock()
        mock_core_v1 = MagicMock()
        mock_custom_api = MagicMock()
        mock_client.ApiClient.return_value = mock_api_client
        mock_client.CoreV1Api.return_value = mock_core_v1
        mock_client.CustomObjectsApi.return_value = mock_custom_api
        mock_core_v1.create_namespaced_service_account.side_effect = ApiException(
            status=409, reason="AlreadyExists"
        )
        mock_custom_api.get_namespaced_custom_object.side_effect = [
            {
                "apiVersion": "trainer.kubeflow.org/v1alpha1",
                "kind": "TrainJob",
                "metadata": {"name": "idempotent-job", "uid": "test-uid"},
            },
            {"status": {"conditions": [{"type": "Available", "status": "True"}]}},
        ]

        cache_initializer_instance.download_dataset()

        mock_custom_api.create_namespaced_custom_object.assert_called_once()
        mock_core_v1.create_namespaced_service.assert_called_once()
        mock_core_v1.delete_namespaced_service_account.assert_not_called()


def test_download_dataset_stops_when_train_job_lookup_fails():
    """Cache resources are not created when the parent TrainJob cannot be read."""
    cache_initializer_instance = CacheInitializer()
    config = {
        "storage_uri": "cache://test_schema/test_table",
        "train_job_name": "missing-job",
        "cache_image": "test-image:latest",
        "iam_role": "arn:aws:iam::123456789012:role/test-role",
        "metadata_loc": "s3://test-bucket/metadata",
    }

    with patch.object(utils, "get_config_from_env", return_value=config):
        cache_initializer_instance.load_config()

    with patch(
        "pkg.initializers.dataset.cache.get_namespace", return_value="test-namespace"
    ), patch("pkg.initializers.dataset.cache.config"), patch(
        "pkg.initializers.dataset.cache.client"
    ) as mock_client:
        mock_core_v1 = MagicMock()
        mock_custom_api = MagicMock()
        mock_client.CoreV1Api.return_value = mock_core_v1
        mock_client.CustomObjectsApi.return_value = mock_custom_api
        mock_custom_api.get_namespaced_custom_object.side_effect = ApiException(
            status=404, reason="NotFound"
        )

        cache_initializer_instance.download_dataset()

        mock_core_v1.create_namespaced_service_account.assert_not_called()
        mock_custom_api.create_namespaced_custom_object.assert_not_called()
        mock_core_v1.create_namespaced_service.assert_not_called()


@pytest.mark.parametrize(
    "test_case",
    [
        TestCase(
            name="matching owner UID",
            expected_status=SUCCESS,
            config={
                "obj": {"metadata": {"ownerReferences": [{"uid": "uid-1"}]}},
                "train_job_uid": "uid-1",
            },
            expected_output=True,
        ),
        TestCase(
            name="different owner UID",
            expected_status=SUCCESS,
            config={
                "obj": {"metadata": {"ownerReferences": [{"uid": "uid-old"}]}},
                "train_job_uid": "uid-new",
            },
            expected_output=False,
        ),
        TestCase(
            name="missing ownerReferences",
            expected_status=SUCCESS,
            config={"obj": {"metadata": {}}, "train_job_uid": "uid-1"},
            expected_output=False,
        ),
        TestCase(
            name="null ownerReferences",
            expected_status=SUCCESS,
            config={
                "obj": {"metadata": {"ownerReferences": None}},
                "train_job_uid": "uid-1",
            },
            expected_output=False,
        ),
    ],
    ids=lambda tc: tc.name,
)
def test_is_owned_by_train_job(test_case):
    assert is_owned_by_train_job(**test_case.config) is test_case.expected_output
