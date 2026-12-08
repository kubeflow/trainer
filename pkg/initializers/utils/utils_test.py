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

import pytest

import pkg.initializers.types.types as types
import pkg.initializers.utils.utils as utils


@dataclass
class IgnorePatternsWithDefault:
    ignore_patterns: tuple[str, ...] = ("*.ckpt",)


@pytest.mark.parametrize(
    "config_class,env_vars,expected",
    [
        (
            types.HuggingFaceModelInitializer,
            {
                "STORAGE_URI": "hf://test",
                "IGNORE_PATTERNS": "*.msgpack,*.h5",
                "ACCESS_TOKEN": "token",
            },
            {
                "storage_uri": "hf://test",
                "ignore_patterns": ["*.msgpack", "*.h5"],
                "access_token": "token",
            },
        ),
        (
            types.HuggingFaceModelInitializer,
            {"STORAGE_URI": "hf://test"},
            {
                "storage_uri": "hf://test",
                "access_token": None,
            },
        ),
        (
            types.HuggingFaceDatasetInitializer,
            {
                "STORAGE_URI": "hf://test",
                "IGNORE_PATTERNS": "*.log,*.txt",
                "ACCESS_TOKEN": "token",
            },
            {
                "storage_uri": "hf://test",
                "ignore_patterns": ["*.log", "*.txt"],
                "access_token": "token",
            },
        ),
        (
            types.HuggingFaceDatasetInitializer,
            {"STORAGE_URI": "hf://test"},
            {"storage_uri": "hf://test", "ignore_patterns": None, "access_token": None},
        ),
        (
            types.S3DatasetInitializer,
            {
                "STORAGE_URI": "s3://bucket/path",
                "ENDPOINT": "https://s3.amazonaws.com",
                "ACCESS_KEY_ID": "test_key",
                "SECRET_ACCESS_KEY": "test_secret",
                "REGION": "us-east-1",
                "ROLE_ARN": "arn:aws:iam::123456789012:role/TestRole",
            },
            {
                "storage_uri": "s3://bucket/path",
                "ignore_patterns": None,
                "endpoint": "https://s3.amazonaws.com",
                "access_key_id": "test_key",
                "secret_access_key": "test_secret",
                "region": "us-east-1",
                "role_arn": "arn:aws:iam::123456789012:role/TestRole",
            },
        ),
        (
            types.S3DatasetInitializer,
            {"STORAGE_URI": "s3://bucket/path"},
            {
                "storage_uri": "s3://bucket/path",
                "ignore_patterns": None,
                "endpoint": None,
                "access_key_id": None,
                "secret_access_key": None,
                "region": None,
                "role_arn": None,
            },
        ),
        (
            types.S3DatasetInitializer,
            {
                "STORAGE_URI": "s3://bucket/path",
                "ACCESS_KEY_ID": "test_key",
                "SECRET_ACCESS_KEY": "test_secret",
            },
            {
                "storage_uri": "s3://bucket/path",
                "ignore_patterns": None,
                "endpoint": None,
                "access_key_id": "test_key",
                "secret_access_key": "test_secret",
                "region": None,
                "role_arn": None,
            },
        ),
        (
            types.S3ModelInitializer,
            {
                "STORAGE_URI": "s3://bucket/path",
                "IGNORE_PATTERNS": "*.log,*.txt",
                "ENDPOINT": "https://s3.amazonaws.com",
                "ACCESS_KEY_ID": "test_key",
                "SECRET_ACCESS_KEY": "test_secret",
                "REGION": "us-east-1",
                "ROLE_ARN": "arn:aws:iam::123456789012:role/TestRole",
            },
            {
                "storage_uri": "s3://bucket/path",
                "ignore_patterns": ["*.log", "*.txt"],
                "endpoint": "https://s3.amazonaws.com",
                "access_key_id": "test_key",
                "secret_access_key": "test_secret",
                "region": "us-east-1",
                "role_arn": "arn:aws:iam::123456789012:role/TestRole",
            },
        ),
        (
            types.S3ModelInitializer,
            {"STORAGE_URI": "s3://bucket/path"},
            {
                "storage_uri": "s3://bucket/path",
                "endpoint": None,
                "access_key_id": None,
                "secret_access_key": None,
                "region": None,
                "role_arn": None,
            },
        ),
        (
            IgnorePatternsWithDefault,
            {},
            {},
        ),
        (
            types.S3ModelInitializer,
            {"STORAGE_URI": "s3://bucket/path", "IGNORE_PATTERNS": ""},
            {
                "storage_uri": "s3://bucket/path",
                "ignore_patterns": None,
                "endpoint": None,
                "access_key_id": None,
                "secret_access_key": None,
                "region": None,
                "role_arn": None,
            },
        ),
        (
            types.CacheDatasetInitializer,
            {
                "STORAGE_URI": "cache://schema/table",
                "TRAIN_JOB_NAME": "job",
                "CACHE_IMAGE": "image",
                "IAM_ROLE": "role",
                "METADATA_LOC": "s3://bucket/meta",
                "CLUSTER_SIZE": None,
                "HEAD_CPU": None,
                "HEAD_MEM": None,
                "WORKER_CPU": None,
                "WORKER_MEM": None,
                "READINESS_INITIAL_DELAY_SECONDS": None,
                "READINESS_PERIOD_SECONDS": None,
                "READINESS_TIMEOUT_SECONDS": None,
                "READINESS_FAILURE_THRESHOLD": None,
            },
            {
                "storage_uri": "cache://schema/table",
                "train_job_name": "job",
                "cache_image": "image",
                "iam_role": "role",
                "metadata_loc": "s3://bucket/meta",
            },
        ),
        (
            types.CacheDatasetInitializer,
            {
                "STORAGE_URI": "cache://schema/table",
                "TRAIN_JOB_NAME": "job",
                "CACHE_IMAGE": "image",
                "IAM_ROLE": "role",
                "METADATA_LOC": "s3://bucket/meta",
                "CLUSTER_SIZE": "8",
                "HEAD_CPU": None,
                "HEAD_MEM": None,
                "WORKER_CPU": None,
                "WORKER_MEM": None,
                "READINESS_INITIAL_DELAY_SECONDS": None,
                "READINESS_PERIOD_SECONDS": None,
                "READINESS_TIMEOUT_SECONDS": None,
                "READINESS_FAILURE_THRESHOLD": None,
            },
            {
                "storage_uri": "cache://schema/table",
                "train_job_name": "job",
                "cache_image": "image",
                "iam_role": "role",
                "metadata_loc": "s3://bucket/meta",
                "cluster_size": "8",
            },
        ),
    ],
)
def test_get_config_from_env(mock_env_vars, config_class, env_vars, expected):
    mock_env_vars(**env_vars)
    result = utils.get_config_from_env(config_class)
    assert result == expected


def test_cache_dataset_defaults_when_env_unset(mock_env_vars):
    mock_env_vars(
        STORAGE_URI="cache://schema/table",
        TRAIN_JOB_NAME="job",
        CACHE_IMAGE="image",
        IAM_ROLE="role",
        METADATA_LOC="s3://bucket/meta",
        CLUSTER_SIZE=None,
        HEAD_CPU=None,
        HEAD_MEM=None,
        WORKER_CPU=None,
        WORKER_MEM=None,
        READINESS_INITIAL_DELAY_SECONDS=None,
        READINESS_PERIOD_SECONDS=None,
        READINESS_TIMEOUT_SECONDS=None,
        READINESS_FAILURE_THRESHOLD=None,
    )
    config = types.CacheDatasetInitializer(
        **utils.get_config_from_env(types.CacheDatasetInitializer)
    )
    assert config.cluster_size == "3"
    assert config.head_cpu == "1"
    assert config.head_mem == "1Gi"
    assert config.worker_cpu == "2"
    assert config.worker_mem == "2Gi"
    assert config.readiness_initial_delay_seconds == "5"
    assert config.readiness_period_seconds == "10"
    assert config.readiness_timeout_seconds == "5"
    assert config.readiness_failure_threshold == "3"
