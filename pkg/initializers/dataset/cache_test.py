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

from dataclasses import dataclass, field
from typing import Any
from unittest.mock import MagicMock, patch

import pytest
from kubernetes.client.rest import ApiException

import pkg.initializers.utils.utils as utils
from pkg.initializers.dataset.cache import (
    CacheInitializer,
    _is_owned_by_train_job,
    _quantities_match,
    _specs_match,
    parse_cache_storage_uri,
)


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
    "test_name, test_case",
    [
        (
            "Full configuration with all substitutions",
            {
                "config": {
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
                "expected_train_job_name": "full-job",
            },
        ),
        (
            "Default values with minimal configuration",
            {
                "config": {
                    "storage_uri": "cache://minimal_test_schema/minimal_test_table",
                    "train_job_name": "minimal-job",
                    "cache_image": "test-image:latest",
                    "iam_role": "arn:aws:iam::123456789012:role/test-role",
                    "metadata_loc": "s3://minimal-test-bucket/metadata",
                },
                "expected_train_job_name": "minimal-job",
            },
        ),
        (
            "Mixed configuration with some defaults",
            {
                "config": {
                    "storage_uri": "cache://mixed_schema/mixed_table",
                    "train_job_name": "mixed-job",
                    "cache_image": "mixed-image:v2.0",
                    "iam_role": "arn:aws:iam::987654321098:role/mixed-role",
                    "head_cpu": "6",
                    "worker_mem": "32Gi",
                    "metadata_loc": "s3://mixed-bucket/data",
                },
                "expected_train_job_name": "mixed-job",
            },
        ),
        (
            "Minimal config uses defaults for optional fields",
            {
                "config": {
                    "storage_uri": "cache://required_schema/required_table",
                    "train_job_name": "required-job",
                    "cache_image": "test-image:required",
                    "iam_role": "arn:aws:iam::123456789012:role/required",
                    "metadata_loc": "s3://required-bucket/metadata",
                },
                "expected_train_job_name": "required-job",
            },
        ),
    ],
)
def test_download_dataset(test_name, test_case):
    """Test cache cluster creation with different configurations"""

    print(f"Running test: {test_name}")

    cache_initializer_instance = CacheInitializer()

    # Use proper load_config instead of mocking config directly
    with patch.object(utils, "get_config_from_env", return_value=test_case["config"]):
        cache_initializer_instance.load_config()

    with patch(
        "pkg.initializers.dataset.cache.get_namespace", return_value="test-namespace"
    ), patch("pkg.initializers.dataset.cache.config") as mock_config, patch(
        "pkg.initializers.dataset.cache.client"
    ) as mock_client:

        # Setup mocks for Kubernetes client
        mock_api_client = MagicMock()
        mock_core_v1 = MagicMock()
        mock_custom_api = MagicMock()

        mock_client.ApiClient.return_value = mock_api_client
        mock_client.CoreV1Api.return_value = mock_core_v1
        mock_client.CustomObjectsApi.return_value = mock_custom_api

        # Mock training job response
        mock_training_job = {
            "apiVersion": "trainer.kubeflow.org/v1alpha1",
            "kind": "TrainJob",
            "metadata": {
                "name": test_case["expected_train_job_name"],
                "uid": "test-uid",
            },
        }

        # Mock LeaderWorkerSet status response (ready state)
        mock_lws_ready = {
            "status": {"conditions": [{"type": "Available", "status": "True"}]}
        }

        # Set side_effect to return training job first, then ready LWS status
        mock_custom_api.get_namespaced_custom_object.side_effect = [
            mock_training_job,  # First call for training job
            mock_lws_ready,  # Second call for LWS status check
        ]

        # Execute cache cluster creation
        cache_initializer_instance.download_dataset()

        # Verify Kubernetes client calls were made
        mock_config.load_incluster_config.assert_called_once()
        mock_client.ApiClient.assert_called_once()
        mock_client.CoreV1Api.assert_called_once_with(mock_api_client)
        mock_client.CustomObjectsApi.assert_called_once_with(mock_api_client)

    print("Test execution completed")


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


def _build_lws_spec(
    train_job_name: str,
    schema_name: str = "test_schema",
    table_name: str = "test_table",
    cluster_size: int = 3,
    head_cpu: str = "1",
    head_mem: str = "1Gi",
    extra_defaults: bool = False,
) -> dict:
    """Build a LeaderWorkerSet spec matching CacheInitializer defaults."""
    env = [
        {"name": "METADATA_LOC", "value": "s3://test-bucket/metadata"},
        {"name": "TABLE_NAME", "value": table_name},
        {"name": "SCHEMA_NAME", "value": schema_name},
    ]
    ports = [
        {"containerPort": 50051, "name": "grpc"},
        {"containerPort": 8080, "name": "health"},
    ]
    probe = {
        "httpGet": {"path": "/ready", "port": 8080},
        "initialDelaySeconds": 5,
        "periodSeconds": 10,
        "timeoutSeconds": 5,
        "failureThreshold": 3,
    }
    head_container = {
        "name": "head",
        "image": "test-image:latest",
        "command": ["head"],
        "args": ["0.0.0.0", "50051"],
        "resources": {
            "limits": {"cpu": head_cpu, "memory": head_mem},
            "requests": {"cpu": head_cpu, "memory": head_mem},
        },
        "env": env,
        "ports": ports,
        "readinessProbe": probe,
    }
    worker_container = {
        "name": "worker",
        "image": "test-image:latest",
        "command": ["worker"],
        "args": ["0.0.0.0", "50051"],
        "resources": {
            "limits": {"cpu": "2", "memory": "2Gi"},
            "requests": {"cpu": "2", "memory": "2Gi"},
        },
        "env": env,
        "ports": ports,
        "readinessProbe": probe,
    }
    if extra_defaults:
        head_container["imagePullPolicy"] = "IfNotPresent"
        worker_container["imagePullPolicy"] = "IfNotPresent"

    spec = {
        "replicas": 1,
        "leaderWorkerTemplate": {
            "size": cluster_size,
            "leaderTemplate": {
                "metadata": {"labels": {"app": f"{train_job_name}-cache-head"}},
                "spec": {
                    "serviceAccountName": f"{train_job_name}-cache",
                    "containers": [head_container],
                },
            },
            "workerTemplate": {
                "spec": {
                    "serviceAccountName": f"{train_job_name}-cache",
                    "containers": [worker_container],
                },
            },
        },
    }
    if extra_defaults:
        spec["rolloutStrategy"] = {"type": "RollingUpdate"}
    return spec


def _run_download_with_lws_create_exception(
    train_job_name: str,
    create_exception: ApiException,
    get_responses: list | dict,
    config_overrides: dict | None = None,
):
    """Run CacheInitializer.download_dataset with mocked K8s clients."""
    cache_initializer_instance = CacheInitializer()
    config = {
        "storage_uri": "cache://test_schema/test_table",
        "train_job_name": train_job_name,
        "cache_image": "test-image:latest",
        "iam_role": "arn:aws:iam::123456789012:role/test-role",
        "metadata_loc": "s3://test-bucket/metadata",
    }
    if config_overrides:
        config.update(config_overrides)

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
        mock_custom_api.create_namespaced_custom_object.side_effect = create_exception
        if isinstance(get_responses, list):
            mock_custom_api.get_namespaced_custom_object.side_effect = get_responses
        else:
            mock_custom_api.get_namespaced_custom_object.return_value = get_responses

        cache_initializer_instance.download_dataset()
        return mock_core_v1, mock_custom_api


@dataclass
class OwnerTestCase:
    name: str
    obj: dict[str, Any]
    train_job_uid: str
    expected: bool


@pytest.mark.parametrize(
    "test_case",
    [
        OwnerTestCase(
            name="matching owner UID",
            obj={"metadata": {"ownerReferences": [{"uid": "uid-1"}]}},
            train_job_uid="uid-1",
            expected=True,
        ),
        OwnerTestCase(
            name="different owner UID",
            obj={"metadata": {"ownerReferences": [{"uid": "uid-old"}]}},
            train_job_uid="uid-new",
            expected=False,
        ),
        OwnerTestCase(
            name="missing ownerReferences",
            obj={"metadata": {}},
            train_job_uid="uid-1",
            expected=False,
        ),
        OwnerTestCase(
            name="null ownerReferences",
            obj={"metadata": {"ownerReferences": None}},
            train_job_uid="uid-1",
            expected=False,
        ),
    ],
    ids=lambda tc: tc.name,
)
def test_is_owned_by_train_job(test_case):
    assert (
        _is_owned_by_train_job(test_case.obj, test_case.train_job_uid)
        is test_case.expected
    )


@dataclass
class QuantityTestCase:
    name: str
    expected_val: Any
    actual_val: Any
    expected: bool


@pytest.mark.parametrize(
    "test_case",
    [
        QuantityTestCase(
            name="equivalent fractional CPU and millicores",
            expected_val="0.5",
            actual_val="500m",
            expected=True,
        ),
        QuantityTestCase(
            name="equivalent Mi and Gi memory",
            expected_val="1024Mi",
            actual_val="1Gi",
            expected=True,
        ),
        QuantityTestCase(
            name="different CPU quantities",
            expected_val="0.5",
            actual_val="1",
            expected=False,
        ),
        QuantityTestCase(
            name="bool does not match int",
            expected_val=True,
            actual_val=1,
            expected=False,
        ),
        QuantityTestCase(
            name="invalid quantity falls back to string equality",
            expected_val="invalid",
            actual_val="1Gi",
            expected=False,
        ),
    ],
    ids=lambda tc: tc.name,
)
def test_quantities_match(test_case):
    assert (
        _quantities_match(test_case.expected_val, test_case.actual_val)
        is test_case.expected
    )


@dataclass
class SpecsTestCase:
    name: str
    expected_spec: Any
    actual_spec: Any
    expected: bool


@pytest.mark.parametrize(
    "test_case",
    [
        SpecsTestCase(
            name="allows extra server-defaulted dict keys",
            expected_spec={"replicas": 1},
            actual_spec={"replicas": 1, "rolloutStrategy": {"type": "RollingUpdate"}},
            expected=True,
        ),
        SpecsTestCase(
            name="rejects mismatched list length",
            expected_spec={"args": ["a"]},
            actual_spec={"args": ["a", "b"]},
            expected=False,
        ),
        SpecsTestCase(
            name="rejects bool matching int",
            expected_spec={"replicas": 1},
            actual_spec={"replicas": True},
            expected=False,
        ),
        SpecsTestCase(
            name="matches canonicalized quantities under resources",
            expected_spec={
                "resources": {"requests": {"cpu": "0.5", "memory": "1024Mi"}}
            },
            actual_spec={"resources": {"requests": {"cpu": "500m", "memory": "1Gi"}}},
            expected=True,
        ),
        SpecsTestCase(
            name="keeps strict string matching outside resources",
            expected_spec={"env": [{"name": "TABLE_NAME", "value": "0.5"}]},
            actual_spec={"env": [{"name": "TABLE_NAME", "value": "500m"}]},
            expected=False,
        ),
    ],
    ids=lambda tc: tc.name,
)
def test_specs_match(test_case):
    assert (
        _specs_match(test_case.expected_spec, test_case.actual_spec)
        is test_case.expected
    )


@dataclass
class TestCase:
    __test__ = False
    name: str
    train_job_name: str
    create_exception: ApiException
    get_responses: list[dict[str, Any]] | dict[str, Any]
    expected_get_count: int
    expect_service_created: bool
    expect_sa_deleted: bool
    config_overrides: dict[str, str] = field(default_factory=dict)


@pytest.mark.parametrize(
    "test_case",
    [
        TestCase(
            name="409 with matching owner and spec succeeds",
            train_job_name="idempotent-job",
            create_exception=ApiException(status=409, reason="AlreadyExists"),
            get_responses=[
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
                    "spec": _build_lws_spec("idempotent-job", extra_defaults=True),
                },
                {"status": {"conditions": [{"type": "Available", "status": "True"}]}},
            ],
            expected_get_count=3,
            expect_service_created=True,
            expect_sa_deleted=False,
        ),
        TestCase(
            name="409 with different owner UID fails and cleans up",
            train_job_name="recreated-job",
            create_exception=ApiException(status=409, reason="AlreadyExists"),
            get_responses=[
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
                    "spec": _build_lws_spec("recreated-job"),
                },
            ],
            expected_get_count=2,
            expect_service_created=False,
            expect_sa_deleted=True,
        ),
        TestCase(
            name="409 with mismatched spec fails and cleans up",
            train_job_name="changed-spec-job",
            create_exception=ApiException(status=409, reason="AlreadyExists"),
            get_responses=[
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
                    "spec": _build_lws_spec("changed-spec-job", table_name="old_table"),
                },
            ],
            expected_get_count=2,
            expect_service_created=False,
            expect_sa_deleted=True,
        ),
        TestCase(
            name="non-409 creation error fails and cleans up",
            train_job_name="failing-job",
            create_exception=ApiException(status=500, reason="InternalError"),
            get_responses={
                "apiVersion": "trainer.kubeflow.org/v1alpha1",
                "kind": "TrainJob",
                "metadata": {"name": "failing-job", "uid": "test-uid"},
            },
            expected_get_count=1,
            expect_service_created=False,
            expect_sa_deleted=True,
        ),
        TestCase(
            name="409 with canonicalized resource quantities succeeds",
            train_job_name="canonical-job",
            create_exception=ApiException(status=409, reason="AlreadyExists"),
            config_overrides={"head_cpu": "0.5", "head_mem": "1024Mi"},
            get_responses=[
                {
                    "apiVersion": "trainer.kubeflow.org/v1alpha1",
                    "kind": "TrainJob",
                    "metadata": {"name": "canonical-job", "uid": "test-uid"},
                },
                {
                    "metadata": {
                        "name": "canonical-job-cache",
                        "ownerReferences": [{"uid": "test-uid"}],
                    },
                    "spec": _build_lws_spec(
                        "canonical-job", head_cpu="500m", head_mem="1Gi"
                    ),
                },
                {"status": {"conditions": [{"type": "Available", "status": "True"}]}},
            ],
            expected_get_count=3,
            expect_service_created=True,
            expect_sa_deleted=False,
        ),
        TestCase(
            name="409 with different resource quantities fails and cleans up",
            train_job_name="diff-res-job",
            create_exception=ApiException(status=409, reason="AlreadyExists"),
            config_overrides={"head_cpu": "0.5"},
            get_responses=[
                {
                    "apiVersion": "trainer.kubeflow.org/v1alpha1",
                    "kind": "TrainJob",
                    "metadata": {"name": "diff-res-job", "uid": "test-uid"},
                },
                {
                    "metadata": {
                        "name": "diff-res-job-cache",
                        "ownerReferences": [{"uid": "test-uid"}],
                    },
                    "spec": _build_lws_spec("diff-res-job", head_cpu="1"),
                },
            ],
            expected_get_count=2,
            expect_service_created=False,
            expect_sa_deleted=True,
        ),
        TestCase(
            name="409 with non-resource quantity-like string stays strict and fails",
            train_job_name="strict-str-job",
            create_exception=ApiException(status=409, reason="AlreadyExists"),
            config_overrides={"storage_uri": "cache://test_schema/0.5"},
            get_responses=[
                {
                    "apiVersion": "trainer.kubeflow.org/v1alpha1",
                    "kind": "TrainJob",
                    "metadata": {"name": "strict-str-job", "uid": "test-uid"},
                },
                {
                    "metadata": {
                        "name": "strict-str-job-cache",
                        "ownerReferences": [{"uid": "test-uid"}],
                    },
                    "spec": _build_lws_spec("strict-str-job", table_name="500m"),
                },
            ],
            expected_get_count=2,
            expect_service_created=False,
            expect_sa_deleted=True,
        ),
    ],
    ids=lambda tc: tc.name,
)
def test_download_dataset_leaderworkerset_conflict(test_case):
    """Test LeaderWorkerSet creation error handling and 409 idempotency."""
    mock_core_v1, mock_custom_api = _run_download_with_lws_create_exception(
        train_job_name=test_case.train_job_name,
        create_exception=test_case.create_exception,
        get_responses=test_case.get_responses,
        config_overrides=test_case.config_overrides,
    )

    mock_core_v1.create_namespaced_service_account.assert_called_once()
    mock_custom_api.create_namespaced_custom_object.assert_called_once()
    assert (
        mock_custom_api.get_namespaced_custom_object.call_count
        == test_case.expected_get_count
    )

    if test_case.expect_service_created:
        mock_core_v1.create_namespaced_service.assert_called_once()
    else:
        mock_core_v1.create_namespaced_service.assert_not_called()

    if test_case.expect_sa_deleted:
        mock_core_v1.delete_namespaced_service_account.assert_called_once_with(
            name=f"{test_case.train_job_name}-cache", namespace="test-namespace"
        )
    else:
        mock_core_v1.delete_namespaced_service_account.assert_not_called()
