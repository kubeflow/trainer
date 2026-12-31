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

import pytest

from pkg.initializers.types.types import (
    HuggingFaceDatasetInitializer,
    HuggingFaceModelInitializer,
    KaggleDatasetInitializer,
    KaggleModelInitializer,
    S3DatasetInitializer,
    S3ModelInitializer,
)


@dataclass(frozen=True)
class TestCase:
    instance: Any
    secrets: tuple[str, ...]


CREDENTIAL_REPR_CASES = [
    pytest.param(
        TestCase(
            instance=HuggingFaceDatasetInitializer(
                storage_uri="hf://org/dataset",
                access_token="hf_secret_dataset_token",
            ),
            secrets=("hf_secret_dataset_token",),
        ),
        id="huggingface-dataset",
    ),
    pytest.param(
        TestCase(
            instance=S3DatasetInitializer(
                storage_uri="s3://bucket/dataset",
                access_key_id="AKIA_DATASET_KEY",
                secret_access_key="s3_secret_dataset_key",
            ),
            secrets=("AKIA_DATASET_KEY", "s3_secret_dataset_key"),
        ),
        id="s3-dataset",
    ),
    pytest.param(
        TestCase(
            instance=HuggingFaceModelInitializer(
                storage_uri="hf://org/model",
                access_token="hf_secret_model_token",
            ),
            secrets=("hf_secret_model_token",),
        ),
        id="huggingface-model",
    ),
    pytest.param(
        TestCase(
            instance=S3ModelInitializer(
                storage_uri="s3://bucket/model",
                access_key_id="AKIA_MODEL_KEY",
                secret_access_key="s3_secret_model_key",
            ),
            secrets=("AKIA_MODEL_KEY", "s3_secret_model_key"),
        ),
        id="s3-model",
    ),
    pytest.param(
        TestCase(
            instance=KaggleDatasetInitializer(
                storage_uri="kaggle://datasets/org/data",
                access_token="kaggle_secret_dataset_token",
            ),
            secrets=("kaggle_secret_dataset_token",),
        ),
        id="kaggle-dataset",
    ),
    pytest.param(
        TestCase(
            instance=KaggleModelInitializer(
                storage_uri="kaggle://models/org/model",
                access_token="kaggle_secret_model_token",
            ),
            secrets=("kaggle_secret_model_token",),
        ),
        id="kaggle-model",
    ),
]


@pytest.mark.parametrize("test_case", CREDENTIAL_REPR_CASES)
def test_credentials_hidden_in_repr_and_str(test_case: TestCase) -> None:
    rendered_repr = repr(test_case.instance)
    rendered_str = str(test_case.instance)
    for secret in test_case.secrets:
        assert secret not in rendered_repr
        assert secret not in rendered_str


def test_credentials_still_accessible_as_attributes() -> None:
    s3 = S3DatasetInitializer(
        storage_uri="s3://bucket/dataset",
        access_key_id="AKIA_TEST",
        secret_access_key="SECRET_TEST",
    )
    assert s3.access_key_id == "AKIA_TEST"
    assert s3.secret_access_key == "SECRET_TEST"
