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

from types import SimpleNamespace
from unittest.mock import MagicMock, patch

import pytest
from kubernetes import client
from kubernetes.client.rest import ApiException

import pkg.initializers.utils.utils as utils
from pkg.initializers.dataset.cache import (
    TRAIN_JOB_UID_LABEL,
    CacheInitializer,
    CacheOwnershipError,
    parse_cache_storage_uri,
)


def _owned_object(name, kind="TrainJob", uid="test-uid", with_uid_label=True):
    """Return an object shape owned by the TrainJob under test."""
    obj = {
        "metadata": {
            "name": name,
            "ownerReferences": [{"kind": kind, "uid": uid}],
        }
    }
    if with_uid_label:
        obj["spec"] = {
            "leaderWorkerTemplate": {
                "leaderTemplate": {"metadata": {"labels": {TRAIN_JOB_UID_LABEL: uid}}}
            }
        }
    return obj


def _get_side_effect(train_job, lws_status=None, existing_lws=None):
    """Dispatch get_namespaced_custom_object by plural.

    The LeaderWorkerSet ownership check runs before the Service and the wait
    loop reads the LeaderWorkerSet afterwards, so an existing object is returned
    for the check when given, and the ready status for the wait.
    """
    calls = {"lws": 0}

    def _get(**kwargs):
        if kwargs.get("plural") == "trainjobs":
            return train_job
        calls["lws"] += 1
        if existing_lws is not None and calls["lws"] <= 2:
            # First call is the ownership check before the Service, the second
            # is the adoption read after a conflicting create.
            return existing_lws
        if existing_lws is None and calls["lws"] == 1:
            raise ApiException(status=404, reason="Not Found")
        return lws_status

    return _get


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

        # Training job first, then the ownership check, then the ready status
        mock_custom_api.get_namespaced_custom_object.side_effect = _get_side_effect(
            mock_training_job, mock_lws_ready
        )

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
        mock_core_v1.read_namespaced_service.return_value = SimpleNamespace(
            metadata=SimpleNamespace(
                owner_references=[SimpleNamespace(kind="TrainJob", uid="test-uid")]
            )
        )

        mock_training_job = {
            "apiVersion": "trainer.kubeflow.org/v1alpha1",
            "kind": "TrainJob",
            "metadata": {"name": "idempotent-job", "uid": "test-uid"},
        }
        mock_lws_ready = {
            "status": {"conditions": [{"type": "Available", "status": "True"}]}
        }
        mock_custom_api.get_namespaced_custom_object.side_effect = _get_side_effect(
            mock_training_job, mock_lws_ready
        )

        # Must not raise.
        cache_initializer_instance.download_dataset()

        # Must not trigger cleanup of the ServiceAccount.
        mock_core_v1.delete_namespaced_service_account.assert_not_called()


def _run_download_with_mocks(config, mock_core_v1, mock_custom_api):
    """Run download_dataset with the Kubernetes clients mocked, returning the instance."""
    cache_initializer_instance = CacheInitializer()
    with patch.object(utils, "get_config_from_env", return_value=config):
        cache_initializer_instance.load_config()

    with patch(
        "pkg.initializers.dataset.cache.get_namespace", return_value="test-namespace"
    ), patch("pkg.initializers.dataset.cache.config"), patch(
        "pkg.initializers.dataset.cache.client.ApiClient"
    ), patch(
        "pkg.initializers.dataset.cache.client.CoreV1Api"
    ) as core_cls, patch(
        "pkg.initializers.dataset.cache.client.CustomObjectsApi"
    ) as custom_cls:
        core_cls.return_value = mock_core_v1
        custom_cls.return_value = mock_custom_api
        cache_initializer_instance.download_dataset()
    return cache_initializer_instance


def _train_job(name, uid="test-uid"):
    return {
        "apiVersion": "trainer.kubeflow.org/v1alpha1",
        "kind": "TrainJob",
        "metadata": {"name": name, "uid": uid},
    }


def test_download_dataset_service_failure_does_not_create_lws():
    """A Service that fails to create must fail the initializer, and the
    LeaderWorkerSet must never be created, because it is created last."""
    config = {
        "storage_uri": "cache://test_schema/test_table",
        "train_job_name": "service-failure-job",
        "cache_image": "test-image:latest",
        "iam_role": "arn:aws:iam::123456789012:role/test-role",
        "metadata_loc": "s3://test-bucket/metadata",
    }
    mock_core_v1 = MagicMock()
    mock_custom_api = MagicMock()
    mock_custom_api.get_namespaced_custom_object.side_effect = _get_side_effect(
        _train_job("service-failure-job")
    )
    mock_core_v1.create_namespaced_service_account.return_value = SimpleNamespace(
        metadata=SimpleNamespace(uid="sa-uid-123")
    )
    mock_core_v1.create_namespaced_service.side_effect = ApiException(
        status=500, reason="Internal Server Error"
    )

    with pytest.raises(ApiException):
        _run_download_with_mocks(config, mock_core_v1, mock_custom_api)

    mock_custom_api.create_namespaced_custom_object.assert_not_called()

    mock_core_v1.delete_namespaced_service_account.assert_called_once()
    delete_kwargs = mock_core_v1.delete_namespaced_service_account.call_args.kwargs
    assert delete_kwargs["name"] == "service-failure-job-cache"
    assert delete_kwargs["namespace"] == "test-namespace"
    assert isinstance(delete_kwargs["body"], client.V1DeleteOptions)
    assert delete_kwargs["body"].preconditions.uid == "sa-uid-123"


def test_download_dataset_retry_adopts_own_objects():
    """A retry where all three objects already exist and belong to this TrainJob
    converges without raising and deletes nothing."""
    config = {
        "storage_uri": "cache://test_schema/test_table",
        "train_job_name": "retry-job",
        "cache_image": "test-image:latest",
        "iam_role": "arn:aws:iam::123456789012:role/test-role",
        "metadata_loc": "s3://test-bucket/metadata",
    }
    mock_core_v1 = MagicMock()
    mock_custom_api = MagicMock()
    conflict = ApiException(status=409, reason="AlreadyExists")
    mock_core_v1.create_namespaced_service_account.side_effect = conflict
    mock_core_v1.create_namespaced_service.side_effect = conflict
    mock_custom_api.create_namespaced_custom_object.side_effect = conflict
    mock_core_v1.read_namespaced_service_account.return_value = SimpleNamespace(
        metadata=SimpleNamespace(
            owner_references=[SimpleNamespace(kind="TrainJob", uid="test-uid")]
        )
    )
    mock_core_v1.read_namespaced_service.return_value = SimpleNamespace(
        metadata=SimpleNamespace(
            owner_references=[SimpleNamespace(kind="TrainJob", uid="test-uid")]
        )
    )
    mock_custom_api.get_namespaced_custom_object.side_effect = _get_side_effect(
        _train_job("retry-job"),
        {"status": {"conditions": [{"type": "Available", "status": "True"}]}},
        existing_lws=_owned_object("retry-job-cache"),
    )

    _run_download_with_mocks(config, mock_core_v1, mock_custom_api)

    mock_core_v1.delete_namespaced_service_account.assert_not_called()
    mock_core_v1.delete_namespaced_service.assert_not_called()
    mock_custom_api.delete_namespaced_custom_object.assert_not_called()


def test_download_dataset_foreign_lws_blocks_service():
    """A LeaderWorkerSet owned by a different TrainJob is reported before any
    Service is created for it."""
    config = {
        "storage_uri": "cache://test_schema/test_table",
        "train_job_name": "foreign-job",
        "cache_image": "test-image:latest",
        "iam_role": "arn:aws:iam::123456789012:role/test-role",
        "metadata_loc": "s3://test-bucket/metadata",
    }
    mock_core_v1 = MagicMock()
    mock_custom_api = MagicMock()
    mock_core_v1.create_namespaced_service_account.return_value = SimpleNamespace(
        metadata=SimpleNamespace(uid="sa-uid-123")
    )
    mock_custom_api.get_namespaced_custom_object.side_effect = _get_side_effect(
        _train_job("foreign-job"),
        existing_lws=_owned_object("foreign-job-cache", uid="another-train-job-uid"),
    )

    with pytest.raises(CacheOwnershipError) as excinfo:
        _run_download_with_mocks(config, mock_core_v1, mock_custom_api)

    message = str(excinfo.value)
    assert "LeaderWorkerSet foreign-job-cache" in message
    assert "another-train-job-uid" in message
    mock_core_v1.create_namespaced_service.assert_not_called()
    mock_custom_api.create_namespaced_custom_object.assert_not_called()
    # The ServiceAccount this attempt created is still rolled back.
    mock_core_v1.delete_namespaced_service_account.assert_called_once()


def test_download_dataset_conflicting_object_with_foreign_owner_raises():
    """A conflict on an object owned by someone else raises, and nothing is
    deleted, because this attempt created nothing."""
    config = {
        "storage_uri": "cache://test_schema/test_table",
        "train_job_name": "conflict-job",
        "cache_image": "test-image:latest",
        "iam_role": "arn:aws:iam::123456789012:role/test-role",
        "metadata_loc": "s3://test-bucket/metadata",
    }
    mock_core_v1 = MagicMock()
    mock_custom_api = MagicMock()
    mock_core_v1.create_namespaced_service_account.side_effect = ApiException(
        status=409, reason="AlreadyExists"
    )
    mock_core_v1.read_namespaced_service_account.return_value = SimpleNamespace(
        metadata=SimpleNamespace(
            owner_references=[
                SimpleNamespace(kind="TrainJob", uid="another-train-job-uid")
            ]
        )
    )
    mock_custom_api.get_namespaced_custom_object.side_effect = _get_side_effect(
        _train_job("conflict-job")
    )

    with pytest.raises(CacheOwnershipError) as excinfo:
        _run_download_with_mocks(config, mock_core_v1, mock_custom_api)

    assert "ServiceAccount conflict-job-cache" in str(excinfo.value)
    mock_core_v1.delete_namespaced_service_account.assert_not_called()
    mock_core_v1.delete_namespaced_service.assert_not_called()
    mock_custom_api.delete_namespaced_custom_object.assert_not_called()


def test_download_dataset_labels_pods_and_service_with_the_train_job_uid():
    """The Service selects on this TrainJob's UID, and the head pods carry the
    same label, so a leftover Service can only match pods this TrainJob made."""
    config = {
        "storage_uri": "cache://test_schema/test_table",
        "train_job_name": "uid-label-job",
        "cache_image": "test-image:latest",
        "iam_role": "arn:aws:iam::123456789012:role/test-role",
        "metadata_loc": "s3://test-bucket/metadata",
    }
    mock_core_v1 = MagicMock()
    mock_custom_api = MagicMock()
    mock_core_v1.create_namespaced_service_account.return_value = SimpleNamespace(
        metadata=SimpleNamespace(uid="sa-uid-123")
    )
    mock_custom_api.get_namespaced_custom_object.side_effect = _get_side_effect(
        _train_job("uid-label-job"),
        {"status": {"conditions": [{"type": "Available", "status": "True"}]}},
    )

    _run_download_with_mocks(config, mock_core_v1, mock_custom_api)

    service_body = mock_core_v1.create_namespaced_service.call_args.kwargs["body"]
    assert service_body.spec.selector == {
        "app": "uid-label-job-cache-head",
        TRAIN_JOB_UID_LABEL: "test-uid",
    }

    lws_body = mock_custom_api.create_namespaced_custom_object.call_args.kwargs["body"]
    leader_labels = lws_body["spec"]["leaderWorkerTemplate"]["leaderTemplate"][
        "metadata"
    ]["labels"]
    assert leader_labels == {
        "app": "uid-label-job-cache-head",
        TRAIN_JOB_UID_LABEL: "test-uid",
    }


def test_download_dataset_existing_object_without_owner_references_raises():
    """An existing object with no owner reference at all is not ours."""
    config = {
        "storage_uri": "cache://test_schema/test_table",
        "train_job_name": "no-owner-job",
        "cache_image": "test-image:latest",
        "iam_role": "arn:aws:iam::123456789012:role/test-role",
        "metadata_loc": "s3://test-bucket/metadata",
    }
    mock_core_v1 = MagicMock()
    mock_custom_api = MagicMock()
    mock_core_v1.create_namespaced_service_account.return_value = SimpleNamespace(
        metadata=SimpleNamespace(uid="sa-uid-123")
    )
    mock_core_v1.create_namespaced_service_account.side_effect = ApiException(
        status=409, reason="AlreadyExists"
    )
    mock_core_v1.read_namespaced_service_account.return_value = SimpleNamespace(
        metadata=SimpleNamespace()
    )
    mock_custom_api.get_namespaced_custom_object.side_effect = _get_side_effect(
        _train_job("no-owner-job")
    )

    with pytest.raises(CacheOwnershipError) as excinfo:
        _run_download_with_mocks(config, mock_core_v1, mock_custom_api)

    assert "owned by TrainJob none" in str(excinfo.value)
    mock_core_v1.create_namespaced_service.assert_not_called()
    mock_custom_api.create_namespaced_custom_object.assert_not_called()


def test_download_dataset_owner_reference_of_another_kind_raises():
    """An owner reference to something that is not this TrainJob is not ours,
    even when the UID matches."""
    config = {
        "storage_uri": "cache://test_schema/test_table",
        "train_job_name": "wrong-kind-job",
        "cache_image": "test-image:latest",
        "iam_role": "arn:aws:iam::123456789012:role/test-role",
        "metadata_loc": "s3://test-bucket/metadata",
    }
    mock_core_v1 = MagicMock()
    mock_custom_api = MagicMock()
    mock_core_v1.create_namespaced_service_account.return_value = SimpleNamespace(
        metadata=SimpleNamespace(uid="sa-uid-123")
    )
    mock_core_v1.create_namespaced_service_account.side_effect = ApiException(
        status=409, reason="AlreadyExists"
    )
    mock_core_v1.read_namespaced_service_account.return_value = SimpleNamespace(
        metadata=SimpleNamespace(
            owner_references=[SimpleNamespace(kind="JobSet", uid="test-uid")]
        )
    )
    mock_custom_api.get_namespaced_custom_object.side_effect = _get_side_effect(
        _train_job("wrong-kind-job")
    )

    with pytest.raises(CacheOwnershipError) as excinfo:
        _run_download_with_mocks(config, mock_core_v1, mock_custom_api)

    assert "owned by TrainJob none" in str(excinfo.value)
    mock_core_v1.create_namespaced_service.assert_not_called()
    mock_custom_api.create_namespaced_custom_object.assert_not_called()


def test_download_dataset_stale_lws_without_uid_label_is_refused():
    """A leftover LeaderWorkerSet of ours whose pods lack the UID label is stale:
    its pods cannot serve the cache, so the run must say so instead of adopting."""
    config = {
        "storage_uri": "cache://test_schema/test_table",
        "train_job_name": "stale-job",
        "cache_image": "test-image:latest",
        "iam_role": "arn:aws:iam::123456789012:role/test-role",
        "metadata_loc": "s3://test-bucket/metadata",
    }
    mock_core_v1 = MagicMock()
    mock_custom_api = MagicMock()
    mock_core_v1.create_namespaced_service_account.return_value = SimpleNamespace(
        metadata=SimpleNamespace(uid="sa-uid-123")
    )
    mock_custom_api.get_namespaced_custom_object.side_effect = _get_side_effect(
        _train_job("stale-job"),
        existing_lws=_owned_object("stale-job-cache", with_uid_label=False),
    )

    with pytest.raises(CacheOwnershipError) as excinfo:
        _run_download_with_mocks(config, mock_core_v1, mock_custom_api)

    message = str(excinfo.value)
    assert "LeaderWorkerSet stale-job-cache" in message
    assert TRAIN_JOB_UID_LABEL in message
    assert "delete it" in message
    mock_core_v1.create_namespaced_service.assert_not_called()


def test_download_dataset_403_on_ownership_read_continues():
    """A 403 reading an existing object during the ownership check must not fail
    the run, because that read is ours and publishing does not need it."""
    config = {
        "storage_uri": "cache://test_schema/test_table",
        "train_job_name": "narrow-grant-job",
        "cache_image": "test-image:latest",
        "iam_role": "arn:aws:iam::123456789012:role/test-role",
        "metadata_loc": "s3://test-bucket/metadata",
    }
    mock_core_v1 = MagicMock()
    mock_custom_api = MagicMock()
    mock_core_v1.create_namespaced_service_account.side_effect = ApiException(
        status=409, reason="AlreadyExists"
    )
    mock_core_v1.read_namespaced_service_account.side_effect = ApiException(
        status=403, reason="Forbidden"
    )
    mock_custom_api.get_namespaced_custom_object.side_effect = _get_side_effect(
        _train_job("narrow-grant-job"),
        {"status": {"conditions": [{"type": "Available", "status": "True"}]}},
    )

    _run_download_with_mocks(config, mock_core_v1, mock_custom_api)

    mock_core_v1.create_namespaced_service.assert_called_once()
    mock_custom_api.create_namespaced_custom_object.assert_called_once()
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
        mock_core_v1.read_namespaced_service_account.return_value = SimpleNamespace(
            metadata=SimpleNamespace(
                owner_references=[SimpleNamespace(kind="TrainJob", uid="test-uid")]
            )
        )
        mock_custom_api.get_namespaced_custom_object.side_effect = _get_side_effect(
            {
                "apiVersion": "trainer.kubeflow.org/v1alpha1",
                "kind": "TrainJob",
                "metadata": {"name": "idempotent-job", "uid": "test-uid"},
            },
            {"status": {"conditions": [{"type": "Available", "status": "True"}]}},
        )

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
