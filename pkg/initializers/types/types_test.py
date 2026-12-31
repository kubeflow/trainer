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

import unittest

from pkg.initializers.types.types import (
    HuggingFaceDatasetInitializer,
    HuggingFaceModelInitializer,
    KaggleDatasetInitializer,
    KaggleModelInitializer,
    S3DatasetInitializer,
    S3ModelInitializer,
)


class TestInitializerCredentialRepr(unittest.TestCase):
    def test_credentials_hidden_in_repr_and_str(self) -> None:
        cases = [
            (
                HuggingFaceDatasetInitializer(
                    storage_uri="hf://org/dataset",
                    access_token="hf_secret_dataset_token",
                ),
                ["hf_secret_dataset_token"],
            ),
            (
                S3DatasetInitializer(
                    storage_uri="s3://bucket/dataset",
                    access_key_id="AKIA_DATASET_KEY",
                    secret_access_key="s3_secret_dataset_key",
                ),
                ["AKIA_DATASET_KEY", "s3_secret_dataset_key"],
            ),
            (
                HuggingFaceModelInitializer(
                    storage_uri="hf://org/model",
                    access_token="hf_secret_model_token",
                ),
                ["hf_secret_model_token"],
            ),
            (
                S3ModelInitializer(
                    storage_uri="s3://bucket/model",
                    access_key_id="AKIA_MODEL_KEY",
                    secret_access_key="s3_secret_model_key",
                ),
                ["AKIA_MODEL_KEY", "s3_secret_model_key"],
            ),
            (
                KaggleDatasetInitializer(
                    storage_uri="kaggle://datasets/org/data",
                    access_token="kaggle_secret_dataset_token",
                ),
                ["kaggle_secret_dataset_token"],
            ),
            (
                KaggleModelInitializer(
                    storage_uri="kaggle://models/org/model",
                    access_token="kaggle_secret_model_token",
                ),
                ["kaggle_secret_model_token"],
            ),
        ]

        for instance, secrets in cases:
            with self.subTest(cls=type(instance).__name__):
                rendered_repr = repr(instance)
                rendered_str = str(instance)
                for secret in secrets:
                    self.assertNotIn(secret, rendered_repr)
                    self.assertNotIn(secret, rendered_str)

    def test_credentials_still_accessible_as_attributes(self) -> None:
        s3 = S3DatasetInitializer(
            storage_uri="s3://bucket/dataset",
            access_key_id="AKIA_TEST",
            secret_access_key="SECRET_TEST",
        )
        self.assertEqual(s3.access_key_id, "AKIA_TEST")
        self.assertEqual(s3.secret_access_key, "SECRET_TEST")


if __name__ == "__main__":
    unittest.main()
